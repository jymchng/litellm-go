package providers

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/jymchng/litellm-go/pkg/errors"
	"github.com/jymchng/litellm-go/pkg/types"
)

const anthropicVersion = "2023-06-01"

// anthropicProvider adapts Anthropic's /v1/messages protocol.
type anthropicProvider struct{}

func NewAnthropicProvider() Provider { return &anthropicProvider{} }

func (p *anthropicProvider) Name() string { return "anthropic" }

func (p *anthropicProvider) Supports(op Operation) bool {
	return op == OpChat || op == OpEmbedding
}

func (p *anthropicProvider) headers(cfg *ProviderConfig) map[string]string {
	h := map[string]string{
		"x-api-key":         cfg.APIKey,
		"anthropic-version": anthropicVersion,
	}
	for k, v := range cfg.CustomHeaders {
		h[k] = v
	}
	return h
}

// anthropicRequest is the native /v1/messages request body.
type anthropicRequest struct {
	Model       string          `json:"model"`
	Messages    []anthropicMsg  `json:"messages"`
	System      string          `json:"system,omitempty"`
	MaxTokens   int             `json:"max_tokens"`
	Temperature *float64        `json:"temperature,omitempty"`
	TopP        *float64        `json:"top_p,omitempty"`
	TopK        *int            `json:"top_k,omitempty"`
	Stop        []string        `json:"stop_sequences,omitempty"`
	Stream      bool            `json:"stream,omitempty"`
	Tools       []anthropicTool `json:"tools,omitempty"`
	ToolChoice  any             `json:"tool_choice,omitempty"`
	Metadata    any             `json:"metadata,omitempty"`
}

type anthropicMsg struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type anthropicTool struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	InputSchema any    `json:"input_schema,omitempty"`
}

// transformChat converts an OpenAI-style request into the Anthropic format.
func (p *anthropicProvider) transform(req *types.ChatCompletionRequest) (*anthropicRequest, error) {
	out := &anthropicRequest{Model: req.Model}
	if mt := req.EffectiveMaxTokens(); mt != nil {
		out.MaxTokens = *mt
	} else {
		out.MaxTokens = 2048 // LiteLLM's default max_tokens for Anthropic
	}
	var systemParts []string
	for _, m := range req.Messages {
		switch m.Role {
		case "system", "developer":
			systemParts = append(systemParts, types.FirstStringContent(m.Content))
			continue
		}
		am := anthropicMsg{Role: m.Role}
		if m.Role == "tool" {
			am.Role = "user"
			toolResult := map[string]any{
				"type":        "tool_result",
				"tool_use_id": m.ToolCallID,
				"content":     m.Content,
			}
			b, _ := json.Marshal([]any{toolResult})
			am.Content = b
			out.Messages = append(out.Messages, am)
			continue
		}
		content := m.Content
		if len(m.ToolCalls) > 0 {
			blocks := []any{}
			if s, ok := content.(string); ok && s != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": s})
			}
			for _, tc := range m.ToolCalls {
				var args any
				if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err != nil {
					args = map[string]any{}
				}
				blocks = append(blocks, map[string]any{
					"type": "tool_use", "id": tc.ID, "name": tc.Function.Name, "input": args,
				})
			}
			b, _ := json.Marshal(blocks)
			am.Content = b
		} else {
			b, err := json.Marshal(content)
			if err != nil {
				return nil, errors.BadRequest("invalid message content: %v", err)
			}
			am.Content = b
		}
		out.Messages = append(out.Messages, am)
	}
	out.System = strings.Join(systemParts, "\n")
	out.Temperature = req.Temperature
	out.TopP = req.TopP
	switch stop := req.Stop.(type) {
	case string:
		if stop != "" {
			out.Stop = []string{stop}
		}
	case []any:
		for _, s := range stop {
			if str, ok := s.(string); ok && str != "" {
				out.Stop = append(out.Stop, str)
			}
		}
	}
	for _, t := range req.Tools {
		out.Tools = append(out.Tools, anthropicTool{
			Name: t.Function.Name, Description: t.Function.Description, InputSchema: t.Function.Parameters,
		})
	}
	switch tc := req.ToolChoice.(type) {
	case string:
		switch tc {
		case "auto":
			out.ToolChoice = map[string]string{"type": "auto"}
		case "required", "any":
			out.ToolChoice = map[string]string{"type": "any"}
		}
	case map[string]any:
		if f, ok := tc["function"].(map[string]any); ok {
			if name, _ := f["name"].(string); name != "" {
				out.ToolChoice = map[string]any{"type": "tool", "name": name}
			}
		}
	}
	// Forward unrecognized extra params that Anthropic understands natively.
	for k, v := range req.ExtraParams {
		switch k {
		case "top_k", "metadata":
			b, _ := json.Marshal(v)
			var target any
			if k == "top_k" {
				out.TopK = new(int)
				target = out.TopK
			} else {
				target = &out.Metadata
			}
			_ = json.Unmarshal(b, target)
		}
	}
	return out, nil
}

// mapStopReason maps Anthropic stop_reason to OpenAI finish_reason.
func mapStopReason(r string) string {
	switch r {
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "refusal", "content_filter":
		return "content_filter"
	default:
		return "stop"
	}
}

func (p *anthropicProvider) ChatCompletion(ctx context.Context, cfg *ProviderConfig, req *types.ChatCompletionRequest) (*types.ChatCompletionResponse, error) {
	body, err := p.transform(req)
	if err != nil {
		return nil, err
	}
	respBody, _, err := DoJSON(ctx, "POST", strings.TrimRight(cfg.APIBase, "/")+"/v1/messages", p.headers(cfg), body, cfg.Timeout)
	if err != nil {
		return nil, err
	}
	var am struct {
		ID      string `json:"id"`
		Role    string `json:"role"`
		Content []struct {
			Type  string `json:"type"`
			Text  string `json:"text"`
			ID    string `json:"id"`
			Name  string `json:"name"`
			Input any    `json:"input"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(respBody, &am); err != nil {
		return nil, errors.InternalError("failed to parse Anthropic response: %v", err)
	}
	msg := &types.Message{Role: "assistant"}
	var text strings.Builder
	for _, block := range am.Content {
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case "tool_use":
			args, _ := json.Marshal(block.Input)
			msg.ToolCalls = append(msg.ToolCalls, types.ToolCall{
				ID: block.ID, Type: "function",
				Function: types.ToolCallFunction{Name: block.Name, Arguments: string(args)},
			})
		}
	}
	msg.Content = text.String()
	resp := &types.ChatCompletionResponse{
		ID:     am.ID,
		Object: "chat.completion",
		Model:  req.Model,
		Choices: []types.Choice{{
			Index: 0, Message: msg, FinishReason: mapStopReason(am.StopReason),
		}},
		Usage: types.Usage{
			PromptTokens:     am.Usage.InputTokens,
			CompletionTokens: am.Usage.OutputTokens,
			TotalTokens:      am.Usage.InputTokens + am.Usage.OutputTokens,
		},
	}
	return resp, nil
}

func (p *anthropicProvider) ChatCompletionStream(ctx context.Context, cfg *ProviderConfig, req *types.ChatCompletionRequest) (<-chan types.StreamEvent, error) {
	body, err := p.transform(req)
	if err != nil {
		return nil, err
	}
	body.Stream = true
	respBody, err := OpenStream(ctx, "POST", strings.TrimRight(cfg.APIBase, "/")+"/v1/messages", p.headers(cfg), body)
	if err != nil {
		return nil, err
	}
	ch := make(chan types.StreamEvent, 64)
	go func() {
		defer close(ch)
		id := ""
		model := req.Model
		currentBlockType := ""
		toolIdx := 0
		err := ReadSSE(ctx, respBody, func(event string, data []byte) error {
			line := strings.TrimSpace(string(data))
			if line == "[DONE]" {
				return io.EOF
			}
			var ev struct {
				Type  string `json:"type"`
				Index int    `json:"index"`
				Delta struct {
					Type       string `json:"type"`
					Text       string `json:"text"`
					StopReason string `json:"stop_reason"`
				} `json:"delta"`
				Message struct {
					ID    string `json:"id"`
					Usage struct {
						InputTokens int `json:"input_tokens"`
					} `json:"usage"`
				} `json:"message"`
				ContentBlock struct {
					Type string `json:"type"`
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"content_block"`
				Usage struct {
					OutputTokens int `json:"output_tokens"`
				} `json:"usage"`
			}
			if json.Unmarshal(data, &ev) != nil {
				return nil
			}
			now := time.Now().Unix()
			switch ev.Type {
			case "message_start":
				id = ev.Message.ID
				chunk := &types.ChatCompletionChunk{ID: id, Object: "chat.completion.chunk", Created: now, Model: model}
				chunk.Choices = []types.ChunkChoice{{Index: 0, Delta: types.Message{Role: "assistant"}}}
				ch <- types.StreamEvent{Chunk: chunk}
			case "content_block_start":
				currentBlockType = ev.ContentBlock.Type
				if ev.ContentBlock.Type == "tool_use" {
					chunk := &types.ChatCompletionChunk{ID: id, Object: "chat.completion.chunk", Created: now, Model: model}
					chunk.Choices = []types.ChunkChoice{{Index: 0, Delta: types.Message{
						ToolCalls: []types.ToolCall{{
							Index: toolIdx, ID: ev.ContentBlock.ID, Type: "function",
							Function: types.ToolCallFunction{Name: ev.ContentBlock.Name, Arguments: ""},
						}},
					}}}
					ch <- types.StreamEvent{Chunk: chunk}
				}
			case "content_block_delta":
				chunk := &types.ChatCompletionChunk{ID: id, Object: "chat.completion.chunk", Created: now, Model: model}
				switch ev.Delta.Type {
				case "text_delta":
					chunk.Choices = []types.ChunkChoice{{Index: 0, Delta: types.Message{Content: ev.Delta.Text}}}
				case "input_json_delta":
					chunk.Choices = []types.ChunkChoice{{Index: 0, Delta: types.Message{
						ToolCalls: []types.ToolCall{{Index: toolIdx, Function: types.ToolCallFunction{Arguments: ev.Delta.Text}}},
					}}}
				default:
					return nil
				}
				ch <- types.StreamEvent{Chunk: chunk}
			case "content_block_stop":
				if currentBlockType == "tool_use" {
					toolIdx++
				}
				currentBlockType = ""
			case "message_delta":
				chunk := &types.ChatCompletionChunk{ID: id, Object: "chat.completion.chunk", Created: now, Model: model}
				fr := mapStopReason(ev.Delta.StopReason)
				chunk.Choices = []types.ChunkChoice{{Index: 0, FinishReason: &fr}}
				chunk.Usage = &types.Usage{CompletionTokens: ev.Usage.OutputTokens}
				ch <- types.StreamEvent{Chunk: chunk}
			case "message_stop":
				return io.EOF
			}
			return nil
		})
		if err != nil && err != io.EOF && ctx.Err() == nil {
			ch <- types.StreamEvent{Err: errors.InternalError("anthropic stream error: %v", err)}
		}
	}()
	return ch, nil
}

func (p *anthropicProvider) Completion(ctx context.Context, cfg *ProviderConfig, req *types.CompletionRequest) (*types.CompletionResponse, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: OpCompletion}
}

func (p *anthropicProvider) Embedding(ctx context.Context, cfg *ProviderConfig, req *types.EmbeddingRequest) (*types.EmbeddingResponse, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: OpEmbedding}
}

func (p *anthropicProvider) ImageGeneration(ctx context.Context, cfg *ProviderConfig, req *types.ImageGenerationRequest) (*types.ImageGenerationResponse, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: OpImageGeneration}
}

func (p *anthropicProvider) AudioSpeech(ctx context.Context, cfg *ProviderConfig, req *types.AudioSpeechRequest) (string, []byte, error) {
	return "", nil, &UnsupportedError{Provider: p.Name(), Operation: OpAudioSpeech}
}

func (p *anthropicProvider) AudioTranscription(ctx context.Context, cfg *ProviderConfig, contentType string, body []byte) (*types.AudioTranscriptionResponse, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: OpAudioTranscription}
}

func (p *anthropicProvider) Rerank(ctx context.Context, cfg *ProviderConfig, req *types.RerankRequest) (*types.RerankResponse, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: OpRerank}
}

func (p *anthropicProvider) ListModels(ctx context.Context, cfg *ProviderConfig) ([]string, error) {
	return nil, &UnsupportedError{Provider: p.Name(), Operation: "list_models"}
}
