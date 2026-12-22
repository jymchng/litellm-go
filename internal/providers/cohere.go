package providers

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jymchng/litellm-go/pkg/errors"
	"github.com/jymchng/litellm-go/pkg/types"
)

// cohereProvider adapts Cohere's v2 chat, embeddings and rerank APIs.
type cohereProvider struct{}

func NewCohereProvider() Provider { return &cohereProvider{} }

func (p *cohereProvider) Name() string { return "cohere" }

func (p *cohereProvider) Supports(op Operation) bool {
	return op == OpChat || op == OpEmbedding || op == OpRerank
}

func (p *cohereProvider) headers(cfg *ProviderConfig) map[string]string {
	h := map[string]string{}
	if cfg.APIKey != "" {
		h["Authorization"] = "Bearer " + cfg.APIKey
	}
	for k, v := range cfg.CustomHeaders {
		h[k] = v
	}
	return h
}

func (p *cohereProvider) mapFinish(r string) string {
	switch r {
	case "MAX_TOKENS", "MAX_TOKENS_TIME":
		return "length"
	case "TOOL_CALL":
		return "tool_calls"
	case "SAFETY":
		return "content_filter"
	default:
		return "stop"
	}
}

type cohereChatRequest struct {
	Model         string          `json:"model"`
	Messages      []cohereMessage `json:"messages"`
	Temperature   *float64        `json:"temperature,omitempty"`
	MaxTokens     *int            `json:"max_tokens,omitempty"`
	StopSequences []string        `json:"stop_sequences,omitempty"`
	Tools         []cohereTool    `json:"tools,omitempty"`
	Extra         map[string]any  `json:"-"`
}

type cohereMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content,omitempty"`
}

type cohereTool struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
}

func (p *cohereProvider) transform(req *types.ChatCompletionRequest) (*cohereChatRequest, error) {
	out := &cohereChatRequest{Model: req.Model, Temperature: req.Temperature}
	if mt := req.EffectiveMaxTokens(); mt != nil {
		out.MaxTokens = mt
	}
	switch stop := req.Stop.(type) {
	case string:
		if stop != "" {
			out.StopSequences = []string{stop}
		}
	case []any:
		for _, s := range stop {
			if str, ok := s.(string); ok && str != "" {
				out.StopSequences = append(out.StopSequences, str)
			}
		}
	}
	for _, m := range req.Messages {
		cm := cohereMessage{Role: m.Role}
		if m.ToolCallID != "" {
			// tool result message
			body := map[string]any{
				"role":         "tool",
				"tool_call_id": m.ToolCallID,
				"content":      m.Content,
			}
			b, _ := json.Marshal(body)
			cm = cohereMessage{Role: "tool", Content: b}
			out.Messages = append(out.Messages, cm)
			continue
		}
		if len(m.ToolCalls) > 0 {
			blocks := []any{}
			if s, ok := m.Content.(string); ok && s != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": s})
			}
			for _, tc := range m.ToolCalls {
				blocks = append(blocks, map[string]any{
					"type": "tool_call", "id": tc.ID,
					"function": map[string]any{"name": tc.Function.Name, "arguments": tc.Function.Arguments},
				})
			}
			b, _ := json.Marshal(blocks)
			cm.Content = b
			out.Messages = append(out.Messages, cm)
			continue
		}
		b, err := json.Marshal(m.Content)
		if err != nil {
			return nil, errors.BadRequest("invalid message content: %v", err)
		}
		cm.Content = b
		out.Messages = append(out.Messages, cm)
	}
	for _, t := range req.Tools {
		out.Tools = append(out.Tools, cohereTool{
			Name: t.Function.Name, Description: t.Function.Description, Parameters: t.Function.Parameters,
		})
	}
	return out, nil
}

func (p *cohereProvider) ChatCompletion(ctx context.Context, cfg *ProviderConfig, req *types.ChatCompletionRequest) (*types.ChatCompletionResponse, error) {
	body, err := p.transform(req)
	if err != nil {
		return nil, err
	}
	u := strings.TrimRight(cfg.APIBase, "/") + "/v2/chat"
	respBody, _, err := DoJSON(ctx, "POST", u, p.headers(cfg), body, cfg.Timeout)
	if err != nil {
		return nil, err
	}
	var c struct {
		ID      string `json:"id"`
		Message struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			ToolPlans []any `json:"tool_plans"`
			ToolCalls []struct {
				ID       string `json:"id"`
				Function struct {
					Name      string          `json:"name"`
					Arguments json.RawMessage `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
		Usage        struct {
			Tokens struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(respBody, &c); err != nil {
		return nil, errors.InternalError("failed to parse Cohere response: %v", err)
	}
	var text strings.Builder
	for _, part := range c.Message.Content {
		text.WriteString(part.Text)
	}
	msg := &types.Message{Role: "assistant", Content: text.String()}
	for _, tc := range c.Message.ToolCalls {
		msg.ToolCalls = append(msg.ToolCalls, types.ToolCall{
			ID: tc.ID, Type: "function",
			Function: types.ToolCallFunction{Name: tc.Function.Name, Arguments: string(tc.Function.Arguments)},
		})
	}
	resp := &types.ChatCompletionResponse{
		ID:     c.ID,
		Object: "chat.completion",
		Model:  req.Model,
		Choices: []types.Choice{{
			Index: 0, Message: msg, FinishReason: p.mapFinish(c.FinishReason),
		}},
		Usage: types.Usage{
			PromptTokens:     c.Usage.Tokens.InputTokens,
			CompletionTokens: c.Usage.Tokens.OutputTokens,
			TotalTokens:      c.Usage.Tokens.InputTokens + c.Usage.Tokens.OutputTokens,
		},
	}
	return resp, nil
}

func (p *cohereProvider) ChatCompletionStream(ctx context.Context, cfg *ProviderConfig, req *types.ChatCompletionRequest) (<-chan types.StreamEvent, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: "streaming"}
}

func (p *cohereProvider) Embedding(ctx context.Context, cfg *ProviderConfig, req *types.EmbeddingRequest) (*types.EmbeddingResponse, error) {
	inputs, err := stringInputs(req.Input)
	if err != nil {
		return nil, err
	}
	inputType := "search_document"
	if v, ok := req.ExtraParams["input_type"].(string); ok {
		inputType = v
	}
	body := map[string]any{"model": req.Model, "texts": inputs, "input_type": inputType}
	if req.ExtraParams["embedding_types"] != nil {
		body["embedding_types"] = req.ExtraParams["embedding_types"]
	}
	u := strings.TrimRight(cfg.APIBase, "/") + "/v1/embed"
	respBody, _, err := DoJSON(ctx, "POST", u, p.headers(cfg), body, cfg.Timeout)
	if err != nil {
		return nil, err
	}
	var c struct {
		Embeddings struct {
			Float [][]float64 `json:"float"`
		} `json:"embeddings"`
		Meta struct {
			Tokens struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"tokens"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(respBody, &c); err != nil {
		// Legacy single-list format
		var legacy struct {
			Embeddings [][]float64 `json:"embeddings"`
		}
		if err2 := json.Unmarshal(respBody, &legacy); err2 != nil {
			return nil, errors.InternalError("failed to parse Cohere embedding response: %v", err)
		}
		c.Embeddings.Float = legacy.Embeddings
	}
	resp := &types.EmbeddingResponse{Object: "list", Model: req.Model, Data: []types.EmbeddingEntry{}}
	for i, emb := range c.Embeddings.Float {
		resp.Data = append(resp.Data, types.EmbeddingEntry{Object: "embedding", Index: i, Embedding: emb})
	}
	resp.Usage = types.Usage{PromptTokens: c.Meta.Tokens.InputTokens, TotalTokens: c.Meta.Tokens.InputTokens + c.Meta.Tokens.OutputTokens}
	return resp, nil
}

func (p *cohereProvider) Rerank(ctx context.Context, cfg *ProviderConfig, req *types.RerankRequest) (*types.RerankResponse, error) {
	docs := make([]any, 0, len(req.Documents))
	for _, d := range req.Documents {
		docs = append(docs, d)
	}
	body := map[string]any{"model": req.Model, "query": req.Query, "documents": docs}
	if req.TopN != nil {
		body["top_n"] = *req.TopN
	}
	if req.ReturnDocuments != nil {
		body["return_documents"] = *req.ReturnDocuments
	}
	u := strings.TrimRight(cfg.APIBase, "/") + "/v1/rerank"
	respBody, _, err := DoJSON(ctx, "POST", u, p.headers(cfg), body, cfg.Timeout)
	if err != nil {
		return nil, err
	}
	var c struct {
		ID      string `json:"id"`
		Results []struct {
			Index          int     `json:"index"`
			RelevanceScore float64 `json:"relevance_score"`
			Document       any     `json:"document"`
		} `json:"results"`
		Meta any `json:"meta"`
	}
	if err := json.Unmarshal(respBody, &c); err != nil {
		return nil, errors.InternalError("failed to parse Cohere rerank response: %v", err)
	}
	resp := &types.RerankResponse{ID: c.ID, Meta: c.Meta, Results: make([]types.RerankResult, 0, len(c.Results))}
	for _, r := range c.Results {
		resp.Results = append(resp.Results, types.RerankResult{
			Index: r.Index, RelevanceScore: r.RelevanceScore, Document: r.Document,
		})
	}
	return resp, nil
}

func (p *cohereProvider) Completion(ctx context.Context, cfg *ProviderConfig, req *types.CompletionRequest) (*types.CompletionResponse, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: OpCompletion}
}

func (p *cohereProvider) ImageGeneration(ctx context.Context, cfg *ProviderConfig, req *types.ImageGenerationRequest) (*types.ImageGenerationResponse, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: OpImageGeneration}
}

func (p *cohereProvider) AudioSpeech(ctx context.Context, cfg *ProviderConfig, req *types.AudioSpeechRequest) (string, []byte, error) {
	return "", nil, &UnsupportedError{Provider: p.Name(), Operation: OpAudioSpeech}
}

func (p *cohereProvider) AudioTranscription(ctx context.Context, cfg *ProviderConfig, contentType string, body []byte) (*types.AudioTranscriptionResponse, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: OpAudioTranscription}
}

func (p *cohereProvider) ListModels(ctx context.Context, cfg *ProviderConfig) ([]string, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: "list_models"}
}
