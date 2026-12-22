// Package core implements the request pipeline shared by all endpoints:
// rate limiting, budget checks, guardrails, caching, routing with retries and
// fallbacks, provider dispatch, spend recording, and callbacks.
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand"
	"strings"
	"time"

	"github.com/jymchng/litellm-go/internal/auth"
	bgt "github.com/jymchng/litellm-go/internal/budget"
	"github.com/jymchng/litellm-go/internal/cache"
	"github.com/jymchng/litellm-go/internal/callbacks"
	"github.com/jymchng/litellm-go/internal/config"
	"github.com/jymchng/litellm-go/internal/database"
	"github.com/jymchng/litellm-go/internal/guardrails"
	"github.com/jymchng/litellm-go/internal/observability"
	"github.com/jymchng/litellm-go/internal/providers"
	"github.com/jymchng/litellm-go/internal/ratelimit"
	"github.com/jymchng/litellm-go/internal/router"
	"github.com/jymchng/litellm-go/internal/spend"
	"github.com/jymchng/litellm-go/pkg/errors"
	"github.com/jymchng/litellm-go/pkg/types"
	"github.com/jymchng/litellm-go/pkg/utils"
)

// Service is the central pipeline.
type Service struct {
	Cfg          *config.Config
	Router       *router.Router
	Auth         *auth.Authenticator
	Store        database.Store
	Limiter      ratelimit.Limiter
	Cache        cache.Cache
	Semantic     *cache.SemanticCache
	Guardrails   *guardrails.Engine
	Callbacks    *callbacks.Registry
	Metrics      *observability.Metrics
	Tracer       *observability.Tracer
	Spend        *spend.Recorder
	Log          *slog.Logger
	CacheEnabled bool
}

// RequestContext carries resolved identity and per-request metadata.
type RequestContext struct {
	Auth         *auth.AuthContext
	RequestID    string
	TeamID       string
	OrgID        string
	EndUser      string
	Tags         []string
	Metadata     map[string]any
	CacheNoStore bool
}

// StreamResult is a streaming response.
type StreamResult struct {
	Chunks       <-chan types.StreamEvent
	Model        string
	DeploymentID string
	Provider     string
}

// execute runs the routing loop: select -> call -> retry (with exponential
// backoff + jitter) -> next deployment -> fallback model groups. It works for
// any operation through the generic call function.
func execute[T any](
	ctx context.Context,
	s *Service,
	modelName string,
	op providers.Operation,
	call func(d *router.Deployment) (T, error),
) (result T, dep *router.Deployment, err error) {
	groups := []string{modelName}
	var lastErr error
	var lastProviderErr error
	maxAttempts := s.Router.NumRetries() + 1
	for gi := 0; gi < len(groups); gi++ {
		group := groups[gi]
		for attempt := 0; attempt < maxAttempts; attempt++ {
			d, serr := s.Router.Select(ctx, group, op)
			if serr != nil {
				lastErr = serr
				// All deployments cooling down: wait briefly and retry the
				// selection within the attempt budget.
				if attempt < maxAttempts-1 {
					select {
					case <-ctx.Done():
						return result, nil, ctx.Err()
					case <-time.After(100 * time.Millisecond):
					}
				}
				continue
			}
			s.Router.TrackInFlight(d)
			result, err = call(d)
			if err == nil {
				d.RecordSuccess(0) // latency recorded by callers via RecordSuccess below
				return result, d, nil
			}
			d.RecordFailure(err, s.Router.AllowedFails(), s.Router.CooldownTime())
			lastErr = err
			lastProviderErr = err
			if gi == 0 {
				if e, ok := err.(*errors.LiteLLMError); ok {
					switch e.Type {
					case errors.TypeContentFilter:
						groups = append(groups, s.Router.FallbacksFor(modelName, "content_policy")...)
					case errors.TypeContextWindow:
						groups = append(groups, s.Router.FallbacksFor(modelName, "context_window")...)
					}
				}
			}
			if !errors.IsRetryable(err) && !isNetworkErr(err) {
				return result, d, err
			}
			if attempt < maxAttempts-1 {
				backoffMS := 500 * (1 << attempt)
				backoffMS += rand.Intn(250)
				select {
				case <-ctx.Done():
					return result, d, ctx.Err()
				case <-time.After(time.Duration(backoffMS) * time.Millisecond):
				}
			}
		}
		if gi == 0 && lastErr != nil {
			groups = append(groups, s.Router.FallbacksFor(modelName, "standard")...)
		}
	}
	// Prefer the last real provider error over router-level 503s so clients
	// see the actionable status (e.g. 429) that exhausted the deployments.
	if lastProviderErr != nil {
		return result, nil, lastProviderErr
	}
	return result, nil, lastErr
}

func isNetworkErr(err error) bool {
	e, ok := err.(*errors.LiteLLMError)
	return ok && (e.HTTPStatus == 503 || e.HTTPStatus == 504)
}

func (s *Service) estimatePromptTokens(req *types.ChatCompletionRequest) int {
	total := 0
	for _, m := range req.Messages {
		total += utils.EstimateTokens(types.FirstStringContent(m.Content)) + 4
	}
	if mt := req.EffectiveMaxTokens(); mt != nil {
		total += *mt
	}
	return total
}

// ---- guardrails ----

func (s *Service) applyPreCallGuardrails(ctx context.Context, req *types.ChatCompletionRequest) error {
	if !s.Guardrails.Enabled() {
		return nil
	}
	for i := range req.Messages {
		if c, ok := req.Messages[i].Content.(string); ok && c != "" {
			m, err := s.Guardrails.ApplyPreCall(ctx, c)
			if err != nil {
				return err
			}
			req.Messages[i].Content = m
		}
	}
	return nil
}

func (s *Service) applyPostCallGuardrails(ctx context.Context, resp *types.ChatCompletionResponse) error {
	if !s.Guardrails.Enabled() || resp == nil {
		return nil
	}
	for i := range resp.Choices {
		if resp.Choices[i].Message == nil {
			continue
		}
		if c, ok := resp.Choices[i].Message.Content.(string); ok && c != "" {
			m, err := s.Guardrails.ApplyPostCall(ctx, c)
			if err != nil {
				return err
			}
			resp.Choices[i].Message.Content = m
		}
	}
	return nil
}

// ---- rate limits ----

func (s *Service) rateLimitCheck(ctx context.Context, rc *RequestContext, req *types.ChatCompletionRequest) error {
	if s.Limiter == nil {
		return nil
	}
	if rc.Auth != nil && rc.Auth.Key != nil && rc.Auth.Key.RpmLimit != nil {
		_, allowed, err := s.Limiter.Hit(ctx, "key:rpm:"+rc.Auth.Key.Token, *rc.Auth.Key.RpmLimit, time.Minute)
		if err != nil {
			return nil // limiter failure must not break inference
		}
		if !allowed {
			return errors.RateLimitError("RateLimitError: rpm limit %d exceeded for this API key.", *rc.Auth.Key.RpmLimit)
		}
	}
	if rc.TeamID != "" && s.Store != nil {
		if team, err := s.Store.GetTeam(ctx, rc.TeamID); err == nil && team.RpmLimit != nil {
			_, allowed, err := s.Limiter.Hit(ctx, "team:rpm:"+rc.TeamID, *team.RpmLimit, time.Minute)
			if err == nil && !allowed {
				return errors.RateLimitError("RateLimitError: rpm limit %d exceeded for this team.", *team.RpmLimit)
			}
		}
	}
	if rc.Auth != nil && rc.Auth.Key != nil && rc.Auth.Key.TpmLimit != nil {
		est := int64(s.estimatePromptTokens(req))
		_, allowed, err := s.Limiter.IncrBy(ctx, "key:tpm:"+rc.Auth.Key.Token, est, *rc.Auth.Key.TpmLimit, time.Minute)
		if err == nil && !allowed {
			return errors.RateLimitError("RateLimitError: tpm limit %d exceeded for this API key.", *rc.Auth.Key.TpmLimit)
		}
	}
	return nil
}

func (s *Service) deploymentRateLimit(ctx context.Context, d *router.Deployment) error {
	if s.Limiter == nil || d.RPM == nil {
		return nil
	}
	_, allowed, err := s.Limiter.Hit(ctx, "deployment:rpm:"+d.ID, *d.RPM, time.Minute)
	if err != nil || allowed {
		return nil
	}
	return errors.RateLimitError("RateLimitError: deployment %s reached its rpm limit of %d.", d.ID, *d.RPM)
}

// ---- budget ----

func (s *Service) budgetCheck(ctx context.Context, rc *RequestContext) error {
	if s.Store == nil {
		return nil
	}
	var key *database.Key
	if rc.Auth != nil {
		key = rc.Auth.Key
	}
	return bgt.Check(ctx, s.Store, key, rc.TeamID, rc.EndUser, rc.OrgID)
}

// ---- access control ----

func (s *Service) checkModelAccess(rc *RequestContext, model string) error {
	if rc.Auth == nil {
		return nil
	}
	return auth.CheckModelAccess(rc.Auth, model)
}

// ---- cache ----

func (s *Service) cacheKeyFor(req *types.ChatCompletionRequest, rc *RequestContext) string {
	return cache.BuildCacheKey(req.Model, req, strings.Join(rc.Tags, ","))
}

func cacheTTL(s *Service) time.Duration {
	return time.Duration(*s.Cfg.LiteLLMSettings.CacheParams.TTL) * time.Second
}

func joinMessages(req *types.ChatCompletionRequest) string {
	var parts []string
	for _, m := range req.Messages {
		parts = append(parts, types.FirstStringContent(m.Content))
	}
	return strings.Join(parts, "\n")
}

// ---- identity helpers ----

func apiKeyHash(rc *RequestContext) string {
	if rc.Auth != nil {
		return rc.Auth.Hash
	}
	return ""
}

func keyAlias(rc *RequestContext) string {
	if rc.Auth != nil && rc.Auth.Key != nil {
		return rc.Auth.Key.KeyAlias
	}
	return ""
}

func teamOf(rc *RequestContext) string {
	if rc.Auth != nil && rc.Auth.Key != nil {
		return rc.Auth.Key.TeamID
	}
	return rc.TeamID
}

func orgOf(rc *RequestContext) string {
	if rc.OrgID != "" {
		return rc.OrgID
	}
	return ""
}

func depID(d *router.Deployment) string {
	if d == nil {
		return ""
	}
	return d.ID
}

func providerOf(d *router.Deployment) string {
	if d == nil {
		return ""
	}
	return d.ProviderName
}

// ---- chat completions (non-streaming) ----

func (s *Service) ChatCompletion(ctx context.Context, req *types.ChatCompletionRequest, rc *RequestContext) (*types.ChatCompletionResponse, *router.Deployment, error) {
	if err := s.checkModelAccess(rc, req.Model); err != nil {
		return nil, nil, err
	}
	if err := s.applyPreCallGuardrails(ctx, req); err != nil {
		return nil, nil, err
	}
	if err := s.budgetCheck(ctx, rc); err != nil {
		return nil, nil, err
	}
	if err := s.rateLimitCheck(ctx, rc, req); err != nil {
		return nil, nil, err
	}
	start := time.Now()
	if s.CacheEnabled && !rc.CacheNoStore {
		ck := s.cacheKeyFor(req, rc)
		if b, ok := s.Cache.Get(ctx, ck); ok {
			var resp types.ChatCompletionResponse
			if err := json.Unmarshal(b, &resp); err == nil && len(resp.Choices) > 0 {
				resp.ID = "chatcmpl-cache" + fmt.Sprintf("%d", time.Now().UnixNano())
				s.recordUsage(ctx, rc, req.Model, nil, "chat/completions", resp.Usage, resp.ID, time.Since(start), true, req)
				return &resp, nil, nil
			}
		}
		if s.Semantic != nil {
			if resp, ok := s.Semantic.LookupChat(ctx, joinMessages(req)); ok {
				resp.ID = "chatcmpl-cache" + fmt.Sprintf("%d", time.Now().UnixNano())
				s.recordUsage(ctx, rc, req.Model, nil, "chat/completions", resp.Usage, resp.ID, time.Since(start), true, req)
				return resp, nil, nil
			}
		}
	}
	resp, dep, err := execute(ctx, s, req.Model, providers.OpChat, func(d *router.Deployment) (*types.ChatCompletionResponse, error) {
		if derr := s.deploymentRateLimit(ctx, d); derr != nil {
			return nil, derr
		}
		t0 := time.Now()
		r, err := d.Provider.ChatCompletion(ctx, &d.Config, req)
		if err == nil {
			d.RecordSuccess(time.Since(t0))
		}
		return r, err
	})
	if err != nil {
		s.emitFailure(ctx, rc, req.Model, dep, "chat/completions", start, err)
		return nil, dep, err
	}
	finalizeChatResponse(resp, req)
	if gerr := s.applyPostCallGuardrails(ctx, resp); gerr != nil {
		return nil, dep, gerr
	}
	s.recordUsage(ctx, rc, req.Model, dep, "chat/completions", resp.Usage, resp.ID, time.Since(start), false, req)
	if s.CacheEnabled && !rc.CacheNoStore && resp != nil {
		if b, jerr := json.Marshal(resp); jerr == nil {
			s.Cache.Set(ctx, s.cacheKeyFor(req, rc), b, cacheTTL(s))
		}
		if s.Semantic != nil {
			s.Semantic.StoreChat(ctx, joinMessages(req), resp, cacheTTL(s))
		}
	}
	return resp, dep, nil
}

// ---- chat completions (streaming) ----

func (s *Service) ChatCompletionStream(ctx context.Context, req *types.ChatCompletionRequest, rc *RequestContext) (*StreamResult, *router.Deployment, error) {
	if err := s.checkModelAccess(rc, req.Model); err != nil {
		return nil, nil, err
	}
	if err := s.applyPreCallGuardrails(ctx, req); err != nil {
		return nil, nil, err
	}
	if err := s.budgetCheck(ctx, rc); err != nil {
		return nil, nil, err
	}
	if err := s.rateLimitCheck(ctx, rc, req); err != nil {
		return nil, nil, err
	}
	includeUsage := req.StreamOptions != nil && req.StreamOptions.IncludeUsage
	start := time.Now()
	res, dep, err := execute(ctx, s, req.Model, providers.OpChat, func(d *router.Deployment) (*StreamResult, error) {
		if derr := s.deploymentRateLimit(ctx, d); derr != nil {
			return nil, derr
		}
		t0 := time.Now()
		ch, err := d.Provider.ChatCompletionStream(ctx, &d.Config, req)
		if err == nil {
			d.RecordSuccess(time.Since(t0)) // open latency
		}
		return &StreamResult{Chunks: ch, Model: req.Model, DeploymentID: d.ID, Provider: d.ProviderName}, err
	})
	if err != nil {
		s.emitFailure(ctx, rc, req.Model, dep, "chat/completions", start, err)
		return nil, dep, err
	}
	out := make(chan types.StreamEvent, 64)
	go func() {
		defer close(out)
		var usage types.Usage
		usageSeen := false
		var textLen int
		for ev := range res.Chunks {
			if ev.Err != nil {
				out <- types.StreamEvent{Err: ev.Err}
				s.emitFailure(ctx, rc, req.Model, dep, "chat/completions", start, ev.Err)
				return
			}
			c := ev.Chunk
			c.Model = req.Model
			for _, ch := range c.Choices {
				textLen += len(types.FirstStringContent(ch.Delta.Content))
			}
			if c.Usage != nil {
				usage = *c.Usage
				usageSeen = true
			}
			out <- types.StreamEvent{Chunk: c}
		}
		if !usageSeen {
			usage.PromptTokens = s.estimatePromptTokens(req)
			usage.CompletionTokens = textLen/4 + 1
			usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
		}
		if includeUsage {
			uc := &types.ChatCompletionChunk{
				ID:      "chatcmpl-" + fmt.Sprintf("%d", time.Now().UnixNano()),
				Object:  "chat.completion.chunk",
				Created: time.Now().Unix(),
				Model:   req.Model,
				Choices: []types.ChunkChoice{},
				Usage:   &usage,
			}
			out <- types.StreamEvent{Chunk: uc}
		}
		latency := time.Since(start)
		info := s.newCallInfo(rc, req.Model, dep, "chat/completions", usage, latency, false)
		s.Spend.RecordCall(ctx, info)
		if s.Callbacks != nil {
			s.Callbacks.EmitSuccess(ctx, &callbacks.CallEvent{
				RequestID: rc.RequestID, CallType: "chat/completions", Model: req.Model,
				Provider: providerOf(dep), ModelID: depID(dep), APIKeyHash: apiKeyHash(rc),
				TeamID: teamOf(rc), UserID: rc.EndUser, Status: "success", Usage: usage,
				StartTime: start, EndTime: time.Now(), LatencyMs: float64(latency.Milliseconds()),
				Tags: rc.Tags, Metadata: rc.Metadata,
			})
		}
	}()
	// Return the relayed channel (not the raw provider channel) so usage
	// estimation and the final usage chunk are included in the SSE output.
	return &StreamResult{Chunks: out, Model: req.Model, DeploymentID: depID(dep), Provider: providerOf(dep)}, dep, nil
}

// ---- embeddings ----

func (s *Service) Embedding(ctx context.Context, req *types.EmbeddingRequest, rc *RequestContext) (*types.EmbeddingResponse, *router.Deployment, error) {
	if err := s.checkModelAccess(rc, req.Model); err != nil {
		return nil, nil, err
	}
	if err := s.budgetCheck(ctx, rc); err != nil {
		return nil, nil, err
	}
	start := time.Now()
	resp, dep, err := execute(ctx, s, req.Model, providers.OpEmbedding, func(d *router.Deployment) (*types.EmbeddingResponse, error) {
		if derr := s.deploymentRateLimit(ctx, d); derr != nil {
			return nil, derr
		}
		// Cache lookup for embeddings
		if s.CacheEnabled && !rc.CacheNoStore {
			key := "embedding:" + types.SHA256Hex(req.Model+fmt.Sprint(req.Input)+fmt.Sprint(req.ExtraParams))
			if b, ok := s.Cache.Get(ctx, key); ok {
				var r types.EmbeddingResponse
				if json.Unmarshal(b, &r) == nil && len(r.Data) > 0 {
					return &r, nil
				}
			}
			t0 := time.Now()
			r, err := d.Provider.Embedding(ctx, &d.Config, req)
			if err == nil {
				d.RecordSuccess(time.Since(t0))
				if b, jerr := json.Marshal(r); jerr == nil {
					s.Cache.Set(ctx, key, b, cacheTTL(s))
				}
			}
			return r, err
		}
		t0 := time.Now()
		r, err := d.Provider.Embedding(ctx, &d.Config, req)
		if err == nil {
			d.RecordSuccess(time.Since(t0))
		}
		return r, err
	})
	if err != nil {
		s.emitFailure(ctx, rc, req.Model, dep, "embeddings", start, err)
		return nil, dep, err
	}
	usage := resp.Usage
	if usage.TotalTokens == 0 {
		texts, _ := stringInputsSafe(req.Input)
		var n int
		for _, t := range texts {
			n += utils.EstimateTokens(t)
		}
		usage = types.Usage{PromptTokens: n, TotalTokens: n}
	}
	s.recordUsage(ctx, rc, req.Model, dep, "embeddings", usage, resp.Model, time.Since(start), false, nil)
	return resp, dep, nil
}

func stringInputsSafe(input any) ([]string, error) {
	switch v := input.(type) {
	case string:
		return []string{v}, nil
	case []any:
		var out []string
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("invalid embedding input")
}

// ---- legacy text completions ----

func (s *Service) Completion(ctx context.Context, req *types.CompletionRequest, rc *RequestContext) (*types.CompletionResponse, *router.Deployment, error) {
	if err := s.checkModelAccess(rc, req.Model); err != nil {
		return nil, nil, err
	}
	if err := s.budgetCheck(ctx, rc); err != nil {
		return nil, nil, err
	}
	start := time.Now()
	resp, dep, err := execute(ctx, s, req.Model, providers.OpCompletion, func(d *router.Deployment) (*types.CompletionResponse, error) {
		if derr := s.deploymentRateLimit(ctx, d); derr != nil {
			return nil, derr
		}
		if d.Provider.Supports(providers.OpCompletion) {
			t0 := time.Now()
			r, err := d.Provider.Completion(ctx, &d.Config, req)
			if err == nil {
				d.RecordSuccess(time.Since(t0))
			}
			return r, err
		}
		// Convert text completion to chat for providers without a native
		// completions endpoint (same observable text_completion response).
		return completionViaChat(ctx, d, req)
	})
	if err != nil {
		s.emitFailure(ctx, rc, req.Model, dep, "completions", start, err)
		return nil, dep, err
	}
	usage := resp.Usage
	if usage.TotalTokens == 0 {
		promptTokens := promptTokensOf(req.Prompt)
		usage = types.Usage{
			PromptTokens:     promptTokens,
			CompletionTokens: totalChoiceChars(resp)/4 + 1,
			TotalTokens:      promptTokens + totalChoiceChars(resp)/4 + 1,
		}
	}
	resp.Model = req.Model
	s.recordUsage(ctx, rc, req.Model, dep, "completions", usage, resp.ID, time.Since(start), false, nil)
	return resp, dep, nil
}

func totalChoiceChars(r *types.CompletionResponse) int {
	n := 0
	for _, c := range r.Choices {
		n += len(c.Text)
	}
	return n
}

func promptTokensOf(prompt any) int {
	switch v := prompt.(type) {
	case string:
		return utils.EstimateTokens(v)
	case []any:
		n := 0
		for _, p := range v {
			if s, ok := p.(string); ok {
				n += utils.EstimateTokens(s)
			}
		}
		return n
	}
	return 0
}

func completionViaChat(ctx context.Context, d *router.Deployment, req *types.CompletionRequest) (*types.CompletionResponse, error) {
	prompt := ""
	if s, ok := req.Prompt.(string); ok {
		prompt = s
	}
	chatReq := &types.ChatCompletionRequest{
		Model:       d.Config.Model,
		Messages:    []types.Message{{Role: "user", Content: prompt}},
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		TopP:        req.TopP,
		Stop:        req.Stop,
		ExtraParams: req.ExtraParams,
	}
	chatResp, err := d.Provider.ChatCompletion(ctx, &d.Config, chatReq)
	if err != nil {
		return nil, err
	}
	out := &types.CompletionResponse{
		ID:      chatResp.ID,
		Object:  "text_completion",
		Created: chatResp.Created,
		Model:   req.Model,
		Usage:   chatResp.Usage,
	}
	for _, c := range chatResp.Choices {
		text := ""
		if c.Message != nil {
			text = types.FirstStringContent(c.Message.Content)
		}
		out.Choices = append(out.Choices, types.CompletionChoice{Text: text, Index: c.Index, FinishReason: c.FinishReason})
	}
	return out, nil
}

// ---- images ----

func (s *Service) ImageGeneration(ctx context.Context, req *types.ImageGenerationRequest, rc *RequestContext) (*types.ImageGenerationResponse, *router.Deployment, error) {
	model := req.Model
	if model == "" {
		model = firstGroupModel(s)
		if model == "" {
			return nil, nil, errors.BadRequest("model is required")
		}
		req.Model = model
	}
	if err := s.checkModelAccess(rc, model); err != nil {
		return nil, nil, err
	}
	if err := s.budgetCheck(ctx, rc); err != nil {
		return nil, nil, err
	}
	start := time.Now()
	resp, dep, err := execute(ctx, s, model, providers.OpImageGeneration, func(d *router.Deployment) (*types.ImageGenerationResponse, error) {
		t0 := time.Now()
		r, err := d.Provider.ImageGeneration(ctx, &d.Config, req)
		if err == nil {
			d.RecordSuccess(time.Since(t0))
		}
		return r, err
	})
	if err != nil {
		s.emitFailure(ctx, rc, model, dep, "images/generations", start, err)
		return nil, dep, err
	}
	s.recordUsage(ctx, rc, model, dep, "images/generations", types.Usage{}, resp.Data[0].URL, time.Since(start), false, nil)
	return resp, dep, nil
}

func firstGroupModel(s *Service) string {
	groups := s.Router.ModelGroups()
	if len(groups) == 0 {
		return ""
	}
	return groups[0]
}

// ---- rerank ----

func (s *Service) Rerank(ctx context.Context, req *types.RerankRequest, rc *RequestContext) (*types.RerankResponse, *router.Deployment, error) {
	if err := s.checkModelAccess(rc, req.Model); err != nil {
		return nil, nil, err
	}
	if err := s.budgetCheck(ctx, rc); err != nil {
		return nil, nil, err
	}
	start := time.Now()
	resp, dep, err := execute(ctx, s, req.Model, providers.OpRerank, func(d *router.Deployment) (*types.RerankResponse, error) {
		t0 := time.Now()
		r, err := d.Provider.Rerank(ctx, &d.Config, req)
		if err == nil {
			d.RecordSuccess(time.Since(t0))
		}
		return r, err
	})
	if err != nil {
		s.emitFailure(ctx, rc, req.Model, dep, "rerank", start, err)
		return nil, dep, err
	}
	s.recordUsage(ctx, rc, req.Model, dep, "rerank", types.Usage{}, "", time.Since(start), false, nil)
	return resp, dep, nil
}

// ---- audio ----

func (s *Service) AudioSpeech(ctx context.Context, req *types.AudioSpeechRequest, rc *RequestContext) (string, []byte, *router.Deployment, error) {
	if err := s.checkModelAccess(rc, req.Model); err != nil {
		return "", nil, nil, err
	}
	if err := s.budgetCheck(ctx, rc); err != nil {
		return "", nil, nil, err
	}
	start := time.Now()
	var ct string
	var body []byte
	_, dep, err := execute(ctx, s, req.Model, providers.OpAudioSpeech, func(d *router.Deployment) (struct{}, error) {
		t0 := time.Now()
		var e error
		ct, body, e = d.Provider.AudioSpeech(ctx, &d.Config, req)
		if e == nil {
			d.RecordSuccess(time.Since(t0))
		}
		return struct{}{}, e
	})
	if err != nil {
		s.emitFailure(ctx, rc, req.Model, dep, "audio/speech", start, err)
		return "", nil, dep, err
	}
	s.recordUsage(ctx, rc, req.Model, dep, "audio/speech", types.Usage{PromptTokens: utils.EstimateTokens(req.Input), TotalTokens: utils.EstimateTokens(req.Input)}, "", time.Since(start), false, nil)
	return ct, body, dep, nil
}

func (s *Service) AudioTranscription(ctx context.Context, model string, contentType string, body []byte, rc *RequestContext) (*types.AudioTranscriptionResponse, *router.Deployment, error) {
	if err := s.checkModelAccess(rc, model); err != nil {
		return nil, nil, err
	}
	if err := s.budgetCheck(ctx, rc); err != nil {
		return nil, nil, err
	}
	start := time.Now()
	resp, dep, err := execute(ctx, s, model, providers.OpAudioTranscription, func(d *router.Deployment) (*types.AudioTranscriptionResponse, error) {
		t0 := time.Now()
		r, err := d.Provider.AudioTranscription(ctx, &d.Config, contentType, body)
		if err == nil {
			d.RecordSuccess(time.Since(t0))
		}
		return r, err
	})
	if err != nil {
		s.emitFailure(ctx, rc, model, dep, "audio/transcriptions", start, err)
		return nil, dep, err
	}
	s.recordUsage(ctx, rc, model, dep, "audio/transcriptions", types.Usage{}, "", time.Since(start), false, nil)
	return resp, dep, nil
}

// ---- models ----

// ListModels returns the public model groups in OpenAI /v1/models shape.
func (s *Service) ListModels() []types.ModelRef {
	groups := s.Router.ModelGroups()
	out := make([]types.ModelRef, 0, len(groups))
	for _, g := range groups {
		ownedBy := "openai"
		if ds := s.Router.DeploymentsFor(g); len(ds) > 0 {
			ownedBy = ds[0].ProviderName
		}
		out = append(out, types.ModelRef{ID: g, Object: "model", Created: time.Now().Unix(), OwnedBy: ownedBy})
	}
	return out
}

// ---- shared recording ----

func (s *Service) newCallInfo(rc *RequestContext, model string, dep *router.Deployment, callType string, usage types.Usage, latency time.Duration, cached bool) *spend.CallInfo {
	return &spend.CallInfo{
		RequestID: rc.RequestID, CallType: callType, APIKeyHash: apiKeyHash(rc),
		KeyAlias: keyAlias(rc), TeamID: teamOf(rc), UserID: rc.EndUser, OrgID: orgOf(rc),
		Model: model, ModelID: depID(dep), Provider: providerOf(dep),
		Usage: usage, CacheHit: cached, StartTime: time.Now().Add(-latency), EndTime: time.Now(),
		Tags: rc.Tags, Metadata: rc.Metadata,
	}
}

func (s *Service) recordUsage(ctx context.Context, rc *RequestContext, model string, dep *router.Deployment, callType string, usage types.Usage, completionID string, latency time.Duration, cached bool, req *types.ChatCompletionRequest) {
	info := s.newCallInfo(rc, model, dep, callType, usage, latency, cached)
	info.CompletionID = completionID
	cost := s.Spend.RecordCall(ctx, info)
	if s.Callbacks != nil {
		s.Callbacks.EmitSuccess(ctx, &callbacks.CallEvent{
			RequestID: rc.RequestID, CallType: callType, Model: model,
			Provider: providerOf(dep), ModelID: depID(dep), APIKeyHash: apiKeyHash(rc),
			TeamID: teamOf(rc), UserID: rc.EndUser, Status: "success", Usage: usage, Cost: cost,
			StartTime: info.StartTime, EndTime: info.EndTime, LatencyMs: float64(latency.Milliseconds()),
			Tags: rc.Tags, Metadata: rc.Metadata,
		})
	}
}

func (s *Service) emitFailure(ctx context.Context, rc *RequestContext, model string, dep *router.Deployment, callType string, start time.Time, err error) {
	if s.Callbacks == nil {
		return
	}
	s.Callbacks.EmitFailure(ctx, &callbacks.CallEvent{
		RequestID: rc.RequestID, CallType: callType, Model: model,
		Provider: providerOf(dep), ModelID: depID(dep), APIKeyHash: apiKeyHash(rc),
		TeamID: teamOf(rc), UserID: rc.EndUser, Status: "failure",
		StartTime: start, EndTime: time.Now(), LatencyMs: float64(time.Since(start).Milliseconds()),
		ErrorSummary: err.Error(), Tags: rc.Tags, Metadata: rc.Metadata,
	})
}

func finalizeChatResponse(resp *types.ChatCompletionResponse, req *types.ChatCompletionRequest) {
	if resp == nil {
		return
	}
	resp.Model = req.Model
	if resp.Object == "" {
		resp.Object = "chat.completion"
	}
	if resp.Created == 0 {
		resp.Created = time.Now().Unix()
	}
	if len(resp.Choices) > 0 && resp.Choices[0].Message != nil && resp.Choices[0].Message.Role == "" {
		resp.Choices[0].Message.Role = "assistant"
	}
}
