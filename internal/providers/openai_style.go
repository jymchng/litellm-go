package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/jymchng/litellm-go/pkg/errors"
	"github.com/jymchng/litellm-go/pkg/types"
)

// OpenAIStyle parameterizes the OpenAI-protocol adapter. Most providers speak
// this protocol (openai, azure, groq, mistral, ollama, together, ...); only
// the endpoint layout, auth header and exception prefix differ.
type OpenAIStyle struct {
	Name              string
	DefaultBase       string
	EndpointStyle     string // "openai": {base}/{op}; "azure": {base}/openai/deployments/{model}/{op}?api-version=
	AuthStyle         string // "bearer" | "api-key" | "optional"
	ExceptionPrefix   string
	APIVersionDefault string
}

// openAIProvider implements Provider over the OpenAI protocol.
type openAIProvider struct{ style OpenAIStyle }

// NewOpenAIStyle builds an adapter for an OpenAI-protocol provider.
func NewOpenAIStyle(style OpenAIStyle) Provider {
	if style.APIVersionDefault == "" {
		style.APIVersionDefault = "2024-10-21"
	}
	return &openAIProvider{style: style}
}

func (p *openAIProvider) Name() string { return p.style.Name }

func (p *openAIProvider) Supports(op Operation) bool {
	switch op {
	case OpChat, OpCompletion, OpEmbedding, OpImageGeneration, OpAudioSpeech, OpAudioTranscription:
		return true
	case OpRerank:
		return false
	}
	return false
}

func (p *openAIProvider) endpoint(cfg *ProviderConfig, op string) string {
	base := strings.TrimRight(cfg.APIBase, "/")
	if p.style.EndpointStyle == "azure" {
		return fmt.Sprintf("%s/openai/deployments/%s/%s?api-version=%s", base, cfg.Model, op, cfg.APIVersion)
	}
	return base + "/" + op
}

func (p *openAIProvider) headers(cfg *ProviderConfig, stream bool) map[string]string {
	h := map[string]string{}
	switch p.style.AuthStyle {
	case "bearer", "optional":
		if cfg.APIKey != "" {
			h["Authorization"] = "Bearer " + cfg.APIKey
		}
	case "api-key":
		if cfg.APIKey != "" {
			h["api-key"] = cfg.APIKey
		}
	}
	if stream {
		h["Accept"] = "text/event-stream"
	}
	for k, v := range cfg.CustomHeaders {
		h[k] = v
	}
	return h
}

func (p *openAIProvider) wrap(err error) error {
	if e, ok := err.(*errors.LiteLLMError); ok {
		e.Message = p.style.ExceptionPrefix + " - " + e.Message
		return e
	}
	return err
}

func (p *openAIProvider) ChatCompletion(ctx context.Context, cfg *ProviderConfig, req *types.ChatCompletionRequest) (*types.ChatCompletionResponse, error) {
	payload, err := buildChatPayload(req)
	if err != nil {
		return nil, err
	}
	body, _, err := DoJSON(ctx, "POST", p.endpoint(cfg, "chat/completions"), p.headers(cfg, false), payload, cfg.Timeout)
	if err != nil {
		return nil, p.wrap(err)
	}
	var resp types.ChatCompletionResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, p.wrap(errors.InternalError("failed to parse provider chat response: %v", err))
	}
	return &resp, nil
}

func (p *openAIProvider) ChatCompletionStream(ctx context.Context, cfg *ProviderConfig, req *types.ChatCompletionRequest) (<-chan types.StreamEvent, error) {
	payload, err := buildChatPayload(req)
	if err != nil {
		return nil, err
	}
	payload["stream"] = true
	body, err := OpenStream(ctx, "POST", p.endpoint(cfg, "chat/completions"), p.headers(cfg, true), payload)
	if err != nil {
		return nil, p.wrap(err)
	}
	ch := make(chan types.StreamEvent, 64)
	go func() {
		defer close(ch)
		err := ReadSSE(ctx, body, func(_ string, data []byte) error {
			line := strings.TrimSpace(string(data))
			if line == "[DONE]" {
				return io.EOF
			}
			var chunk types.ChatCompletionChunk
			if err := json.Unmarshal(data, &chunk); err != nil {
				return nil // skip malformed keep-alive frames
			}
			select {
			case ch <- types.StreamEvent{Chunk: &chunk}:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		if err != nil && err != io.EOF && ctx.Err() == nil {
			ch <- types.StreamEvent{Err: p.wrap(errors.InternalError("stream error: %v", err))}
		}
	}()
	return ch, nil
}

func (p *openAIProvider) Completion(ctx context.Context, cfg *ProviderConfig, req *types.CompletionRequest) (*types.CompletionResponse, error) {
	payload, err := types.ToProviderPayload(req, req.ExtraParams)
	if err != nil {
		return nil, err
	}
	delete(payload, "metadata")
	body, _, err := DoJSON(ctx, "POST", p.endpoint(cfg, "completions"), p.headers(cfg, false), payload, cfg.Timeout)
	if err != nil {
		return nil, p.wrap(err)
	}
	var resp types.CompletionResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, p.wrap(errors.InternalError("failed to parse provider completion response: %v", err))
	}
	return &resp, nil
}

func (p *openAIProvider) Embedding(ctx context.Context, cfg *ProviderConfig, req *types.EmbeddingRequest) (*types.EmbeddingResponse, error) {
	payload, err := types.ToProviderPayload(req, req.ExtraParams)
	if err != nil {
		return nil, err
	}
	delete(payload, "metadata")
	body, _, err := DoJSON(ctx, "POST", p.endpoint(cfg, "embeddings"), p.headers(cfg, false), payload, cfg.Timeout)
	if err != nil {
		return nil, p.wrap(err)
	}
	var resp types.EmbeddingResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, p.wrap(errors.InternalError("failed to parse provider embedding response: %v", err))
	}
	return &resp, nil
}

func (p *openAIProvider) ImageGeneration(ctx context.Context, cfg *ProviderConfig, req *types.ImageGenerationRequest) (*types.ImageGenerationResponse, error) {
	payload, err := types.ToProviderPayload(req, req.ExtraParams)
	if err != nil {
		return nil, err
	}
	delete(payload, "metadata")
	body, _, err := DoJSON(ctx, "POST", p.endpoint(cfg, "images/generations"), p.headers(cfg, false), payload, cfg.Timeout)
	if err != nil {
		return nil, p.wrap(err)
	}
	var resp types.ImageGenerationResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, p.wrap(errors.InternalError("failed to parse provider image response: %v", err))
	}
	return &resp, nil
}

func (p *openAIProvider) AudioSpeech(ctx context.Context, cfg *ProviderConfig, req *types.AudioSpeechRequest) (string, []byte, error) {
	payload, err := types.ToProviderPayload(req, req.ExtraParams)
	if err != nil {
		return "", nil, err
	}
	delete(payload, "metadata")
	body, hdr, err := DoRawJSON(ctx, "POST", p.endpoint(cfg, "audio/speech"), p.headers(cfg, false), payload, cfg.Timeout)
	if err != nil {
		return "", nil, p.wrap(err)
	}
	ct := "audio/mpeg"
	if hdr != nil {
		if v := hdr.Get("Content-Type"); v != "" {
			ct = v
		}
	}
	return ct, body, nil
}

func (p *openAIProvider) AudioTranscription(ctx context.Context, cfg *ProviderConfig, contentType string, body []byte) (*types.AudioTranscriptionResponse, error) {
	h := p.headers(cfg, false)
	h["Content-Type"] = contentType
	respBody, _, err := DoJSON(ctx, "POST", p.endpoint(cfg, "audio/transcriptions"), h, body, cfg.Timeout)
	if err != nil {
		return nil, p.wrap(err)
	}
	var resp types.AudioTranscriptionResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, p.wrap(errors.InternalError("failed to parse transcription response: %v", err))
	}
	return &resp, nil
}

func (p *openAIProvider) Rerank(ctx context.Context, cfg *ProviderConfig, req *types.RerankRequest) (*types.RerankResponse, error) {
	return nil, &UnsupportedError{Provider: p.style.Name, Operation: OpRerank}
}

func (p *openAIProvider) ListModels(ctx context.Context, cfg *ProviderConfig) ([]string, error) {
	body, _, err := DoJSON(ctx, "GET", p.endpoint(cfg, "models"), p.headers(cfg, false), nil, cfg.Timeout)
	if err != nil {
		return nil, p.wrap(err)
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, p.wrap(errors.InternalError("failed to parse models list: %v", err))
	}
	out := make([]string, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		out = append(out, m.ID)
	}
	return out, nil
}

// buildChatPayload merges typed fields + arbitrary extra params, stripping
// proxy-only keys that must never reach the provider.
func buildChatPayload(req *types.ChatCompletionRequest) (map[string]any, error) {
	payload, err := types.ToProviderPayload(req, req.ExtraParams)
	if err != nil {
		return nil, err
	}
	delete(payload, "metadata")
	delete(payload, "stream_options")
	if req.StreamOptions != nil && req.StreamOptions.IncludeUsage {
		payload["stream_options"] = map[string]any{"include_usage": true}
	}
	if len(req.Tools) == 0 {
		delete(payload, "tools")
	}
	return payload, nil
}
