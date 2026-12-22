package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/jymchng/litellm-go/pkg/errors"
	"github.com/jymchng/litellm-go/pkg/types"
)

// geminiProvider adapts Google's Generative Language API (Gemini).
type geminiProvider struct{}

func NewGeminiProvider() Provider { return &geminiProvider{} }

func (p *geminiProvider) Name() string { return "gemini" }

func (p *geminiProvider) Supports(op Operation) bool {
	return op == OpChat || op == OpEmbedding
}

func (p *geminiProvider) headers(cfg *ProviderConfig) map[string]string {
	h := map[string]string{}
	if cfg.APIKey != "" {
		h["x-goog-api-key"] = cfg.APIKey
	}
	for k, v := range cfg.CustomHeaders {
		h[k] = v
	}
	return h
}

type geminiPart struct {
	Text string `json:"text,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiRequest struct {
	Contents          []geminiContent `json:"contents"`
	SystemInstruction *geminiContent  `json:"systemInstruction,omitempty"`
	GenerationConfig  map[string]any  `json:"generationConfig,omitempty"`
}

func (p *geminiProvider) transform(req *types.ChatCompletionRequest) (*geminiRequest, error) {
	out := &geminiRequest{}
	var systemParts []string
	gc := map[string]any{}
	if req.Temperature != nil {
		gc["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		gc["topP"] = *req.TopP
	}
	if mt := req.EffectiveMaxTokens(); mt != nil {
		gc["maxOutputTokens"] = *mt
	}
	switch stop := req.Stop.(type) {
	case string:
		if stop != "" {
			gc["stopSequences"] = []string{stop}
		}
	case []any:
		var stops []string
		for _, s := range stop {
			if str, ok := s.(string); ok {
				stops = append(stops, str)
			}
		}
		if len(stops) > 0 {
			gc["stopSequences"] = stops
		}
	}
	for _, m := range req.Messages {
		text := types.FirstStringContent(m.Content)
		if m.Role == "system" || m.Role == "developer" {
			systemParts = append(systemParts, text)
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		out.Contents = append(out.Contents, geminiContent{Role: role, Parts: []geminiPart{{Text: text}}})
	}
	if len(systemParts) > 0 {
		out.SystemInstruction = &geminiContent{Parts: []geminiPart{{Text: strings.Join(systemParts, "\n")}}}
	}
	if len(gc) > 0 {
		out.GenerationConfig = gc
	}
	return out, nil
}

func geminiFinishReason(reason string) string {
	switch reason {
	case "MAX_TOKENS":
		return "length"
	case "SAFETY":
		return "content_filter"
	case "RECITATION":
		return "content_filter"
	default:
		return "stop"
	}
}

func (p *geminiProvider) ChatCompletion(ctx context.Context, cfg *ProviderConfig, req *types.ChatCompletionRequest) (*types.ChatCompletionResponse, error) {
	body, err := p.transform(req)
	if err != nil {
		return nil, err
	}
	u := fmt.Sprintf("%s/v1beta/models/%s:generateContent", strings.TrimRight(cfg.APIBase, "/"), url.PathEscape(cfg.Model))
	respBody, _, err := DoJSON(ctx, "POST", u, p.headers(cfg), body, cfg.Timeout)
	if err != nil {
		return nil, err
	}
	var g struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int `json:"promptTokenCount"`
			CandidatesTokenCount int `json:"candidatesTokenCount"`
			TotalTokenCount      int `json:"totalTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(respBody, &g); err != nil {
		return nil, errors.InternalError("failed to parse Gemini response: %v", err)
	}
	var text strings.Builder
	finish := "stop"
	if len(g.Candidates) > 0 {
		for _, part := range g.Candidates[0].Content.Parts {
			text.WriteString(part.Text)
		}
		finish = geminiFinishReason(g.Candidates[0].FinishReason)
	}
	resp := &types.ChatCompletionResponse{
		ID:     "gemini-" + fmt.Sprintf("%d", time.Now().UnixNano()),
		Object: "chat.completion",
		Model:  req.Model,
		Choices: []types.Choice{{
			Index: 0, Message: &types.Message{Role: "assistant", Content: text.String()}, FinishReason: finish,
		}},
		Usage: types.Usage{
			PromptTokens:     g.UsageMetadata.PromptTokenCount,
			CompletionTokens: g.UsageMetadata.CandidatesTokenCount,
			TotalTokens:      g.UsageMetadata.TotalTokenCount,
		},
	}
	return resp, nil
}

func (p *geminiProvider) ChatCompletionStream(ctx context.Context, cfg *ProviderConfig, req *types.ChatCompletionRequest) (<-chan types.StreamEvent, error) {
	body, err := p.transform(req)
	if err != nil {
		return nil, err
	}
	u := fmt.Sprintf("%s/v1beta/models/%s:streamGenerateContent?alt=sse", strings.TrimRight(cfg.APIBase, "/"), url.PathEscape(cfg.Model))
	respBody, err := OpenStream(ctx, "POST", u, p.headers(cfg), body)
	if err != nil {
		return nil, err
	}
	ch := make(chan types.StreamEvent, 64)
	go func() {
		defer close(ch)
		id := fmt.Sprintf("gemini-%d", time.Now().UnixNano())
		err := ReadSSE(ctx, respBody, func(_ string, data []byte) error {
			if strings.TrimSpace(string(data)) == "[DONE]" {
				return io.EOF
			}
			var g struct {
				Candidates []struct {
					Content struct {
						Parts []struct {
							Text string `json:"text"`
						} `json:"parts"`
					} `json:"content"`
					FinishReason string `json:"finishReason"`
				} `json:"candidates"`
				UsageMetadata struct {
					PromptTokenCount     int `json:"promptTokenCount"`
					CandidatesTokenCount int `json:"candidatesTokenCount"`
				} `json:"usageMetadata"`
			}
			if json.Unmarshal(data, &g) != nil {
				return nil
			}
			var text string
			finish := ""
			if len(g.Candidates) > 0 {
				for _, part := range g.Candidates[0].Content.Parts {
					text += part.Text
				}
				if g.Candidates[0].FinishReason != "" {
					finish = geminiFinishReason(g.Candidates[0].FinishReason)
				}
			}
			if text == "" && finish == "" {
				return nil
			}
			chunk := &types.ChatCompletionChunk{ID: id, Object: "chat.completion.chunk", Created: time.Now().Unix(), Model: req.Model}
			cc := types.ChunkChoice{Index: 0, Delta: types.Message{Content: text}}
			if finish != "" {
				cc.FinishReason = &finish
			}
			chunk.Choices = []types.ChunkChoice{cc}
			if g.UsageMetadata.PromptTokenCount > 0 || g.UsageMetadata.CandidatesTokenCount > 0 {
				chunk.Usage = &types.Usage{
					PromptTokens:     g.UsageMetadata.PromptTokenCount,
					CompletionTokens: g.UsageMetadata.CandidatesTokenCount,
					TotalTokens:      g.UsageMetadata.PromptTokenCount + g.UsageMetadata.CandidatesTokenCount,
				}
			}
			ch <- types.StreamEvent{Chunk: chunk}
			if finish != "" {
				return io.EOF
			}
			return nil
		})
		if err != nil && err != io.EOF && ctx.Err() == nil {
			ch <- types.StreamEvent{Err: errors.InternalError("gemini stream error: %v", err)}
		}
	}()
	return ch, nil
}

func (p *geminiProvider) Embedding(ctx context.Context, cfg *ProviderConfig, req *types.EmbeddingRequest) (*types.EmbeddingResponse, error) {
	inputs, err := stringInputs(req.Input)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(cfg.APIBase, "/")
	resp := &types.EmbeddingResponse{Object: "list", Model: req.Model, Data: []types.EmbeddingEntry{}}
	var totalTokens int
	for i, text := range inputs {
		body := map[string]any{"content": map[string]any{"parts": []map[string]any{{"text": text}}}}
		u := fmt.Sprintf("%s/v1beta/models/%s:embedContent", base, url.PathEscape(cfg.Model))
		respBody, _, err := DoJSON(ctx, "POST", u, p.headers(cfg), body, cfg.Timeout)
		if err != nil {
			return nil, err
		}
		var g struct {
			Embedding struct {
				Values []float64 `json:"values"`
			} `json:"embedding"`
		}
		if err := json.Unmarshal(respBody, &g); err != nil {
			return nil, errors.InternalError("failed to parse Gemini embedding response: %v", err)
		}
		resp.Data = append(resp.Data, types.EmbeddingEntry{Object: "embedding", Index: i, Embedding: g.Embedding.Values})
		totalTokens += len(text) / 4
	}
	resp.Usage = types.Usage{PromptTokens: totalTokens, TotalTokens: totalTokens}
	return resp, nil
}

// stringInputs normalizes the embedding `input` field (string | []string |
// token arrays) into a list of texts.
func stringInputs(input any) ([]string, error) {
	switch v := input.(type) {
	case string:
		return []string{v}, nil
	case []any:
		var out []string
		for _, item := range v {
			switch t := item.(type) {
			case string:
				out = append(out, t)
			case []any:
				out = append(out, fmt.Sprintf("%v", t)) // token arrays: degraded
			default:
				return nil, errors.BadRequest("invalid embedding input element")
			}
		}
		return out, nil
	default:
		return nil, errors.BadRequest("invalid embedding input")
	}
}

func (p *geminiProvider) Completion(ctx context.Context, cfg *ProviderConfig, req *types.CompletionRequest) (*types.CompletionResponse, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: OpCompletion}
}

func (p *geminiProvider) ImageGeneration(ctx context.Context, cfg *ProviderConfig, req *types.ImageGenerationRequest) (*types.ImageGenerationResponse, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: OpImageGeneration}
}

func (p *geminiProvider) AudioSpeech(ctx context.Context, cfg *ProviderConfig, req *types.AudioSpeechRequest) (string, []byte, error) {
	return "", nil, &UnsupportedError{Provider: p.Name(), Operation: OpAudioSpeech}
}

func (p *geminiProvider) AudioTranscription(ctx context.Context, cfg *ProviderConfig, contentType string, body []byte) (*types.AudioTranscriptionResponse, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: OpAudioTranscription}
}

func (p *geminiProvider) Rerank(ctx context.Context, cfg *ProviderConfig, req *types.RerankRequest) (*types.RerankResponse, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: OpRerank}
}

func (p *geminiProvider) ListModels(ctx context.Context, cfg *ProviderConfig) ([]string, error) {
	u := strings.TrimRight(cfg.APIBase, "/") + "/v1beta/models"
	respBody, _, err := DoJSON(ctx, "GET", u, p.headers(cfg), nil, cfg.Timeout)
	if err != nil {
		return nil, err
	}
	var g struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(respBody, &g); err != nil {
		return nil, errors.InternalError("failed to parse Gemini models list: %v", err)
	}
	out := make([]string, 0, len(g.Models))
	for _, m := range g.Models {
		out = append(out, strings.TrimPrefix(m.Name, "models/"))
	}
	return out, nil
}
