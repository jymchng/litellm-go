package providers

import (
	"strings"
	"testing"

	"github.com/jymchng/litellm-go/pkg/types"
)

// TestParseModelString covers LiteLLM's model-string parsing semantics.
func TestParseModelString(t *testing.T) {
	cases := []struct{ in, provider, model string }{
		{"openai/gpt-4o", "openai", "gpt-4o"},
		{"azure/my-deployment", "azure", "my-deployment"},
		{"anthropic/claude-3-5-sonnet-latest", "anthropic", "claude-3-5-sonnet-latest"},
		{"gemini/gemini-1.5-pro", "gemini", "gemini-1.5-pro"},
		{"cohere/command-r", "cohere", "command-r"},
		{"groq/llama3.1-8b-instant", "groq", "llama3.1-8b-instant"},
		{"ollama/llama3.1-8b", "ollama", "llama3.1-8b"},
		{"mistral/mistral-large-latest", "mistral", "mistral-large-latest"},
		{"together_ai/meta-llama/Llama-3-8b", "openai-compatible", "meta-llama/Llama-3-8b"},
	}
	for _, c := range cases {
		p, m := ParseModelString(c.in)
		if p != c.provider || m != c.model {
			t.Errorf("ParseModelString(%q) = (%q,%q), want (%q,%q)", c.in, p, m, c.provider, c.model)
		}
	}
	// Inference on un-prefixed names
	if p, _ := ParseModelString("gpt-4o"); p != "openai" {
		t.Errorf("gpt-4o should infer openai, got %q", p)
	}
	if p, _ := ParseModelString("claude-3-haiku-20240307"); p != "anthropic" {
		t.Errorf("claude-* should infer anthropic, got %q", p)
	}
	if p, _ := ParseModelString("gemini-1.5-flash"); p != "gemini" {
		t.Errorf("gemini-* should infer gemini, got %q", p)
	}
}

// TestAnthropicTransform validates the OpenAI -> Anthropic request mapping,
// including system extraction and tool conversion.
func TestAnthropicTransform(t *testing.T) {
	p := NewAnthropicProvider().(*anthropicProvider)
	req := &types.ChatCompletionRequest{
		Model: "claude-3-5-sonnet-latest",
		Messages: []types.Message{
			{Role: "system", Content: "You are a helpful assistant."},
			{Role: "user", Content: "Hello"},
			{Role: "assistant", Content: "Hi", ToolCalls: []types.ToolCall{{
				ID: "toolu_1", Type: "function",
				Function: types.ToolCallFunction{Name: "get_weather", Arguments: `{"city":"SF"}`},
			}}},
			{Role: "tool", ToolCallID: "toolu_1", Content: "sunny"},
		},
		Tools: []types.Tool{{Type: "function", Function: types.ToolFunction{
			Name: "get_weather", Description: "Get weather",
			Parameters: map[string]any{"type": "object"},
		}}},
	}
	out, err := p.transform(req)
	if err != nil {
		t.Fatal(err)
	}
	if out.System != "You are a helpful assistant." {
		t.Errorf("system = %q", out.System)
	}
	if len(out.Messages) != 3 {
		t.Fatalf("messages = %d, want 3 (system excluded)", len(out.Messages))
	}
	if out.MaxTokens != 2048 {
		t.Errorf("default max_tokens = %d, want 2048", out.MaxTokens)
	}
	// Tool call content must be tool_use blocks
	var blocks []map[string]any
	if err := jsonUnmarshalCheck(out.Messages[1].Content, &blocks); err != nil {
		t.Fatal(err)
	}
	foundTool := false
	for _, b := range blocks {
		if b["type"] == "tool_use" && b["name"] == "get_weather" {
			foundTool = true
		}
	}
	if !foundTool {
		t.Errorf("tool_use block missing: %v", blocks)
	}
	if len(out.Tools) != 1 || out.Tools[0].Name != "get_weather" {
		t.Errorf("tools not converted: %+v", out.Tools)
	}
}

func jsonUnmarshalCheck(b []byte, v any) error {
	return jsonUnmarshalHelper(b, v)
}

// TestMapStopReason covers Anthropic -> OpenAI finish_reason mapping.
func TestMapStopReason(t *testing.T) {
	cases := map[string]string{
		"end_turn": "stop", "max_tokens": "length", "tool_use": "tool_calls", "stop_sequence": "stop",
	}
	for in, want := range cases {
		if got := mapStopReason(in); got != want {
			t.Errorf("mapStopReason(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestReadSSE validates the SSE parser with named events and [DONE].
func TestReadSSE(t *testing.T) {
	body := strings.NewReader("event: message_start\ndata: {\"a\":1}\n\ndata: {\"b\":2}\n\ndata: [DONE]\n\n")
	var events []string
	err := ReadSSE(nil2ctx(), nopCloser(body), func(event string, data []byte) error {
		events = append(events, string(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[0] != `{"a":1}` || events[2] != "[DONE]" {
		t.Errorf("events = %v", events)
	}
}

// TestGeminiFinishReason mapping.
func TestGeminiFinishReason(t *testing.T) {
	if geminiFinishReason("MAX_TOKENS") != "length" {
		t.Error("MAX_TOKENS should map to length")
	}
	if geminiFinishReason("STOP") != "stop" {
		t.Error("STOP should map to stop")
	}
}

// TestBuildChatPayload checks arbitrary extra params pass through and
// proxy-only fields are stripped.
func TestBuildChatPayload(t *testing.T) {
	req := &types.ChatCompletionRequest{
		Model:       "gpt-4o",
		Messages:    []types.Message{{Role: "user", Content: "hi"}},
		ExtraParams: map[string]any{"num_ctx": float64(4096), "anthropic_beta": "x"},
		Metadata:    map[string]any{"team_id": "t"},
	}
	payload, err := buildChatPayload(req)
	if err != nil {
		t.Fatal(err)
	}
	if payload["num_ctx"] != float64(4096) {
		t.Errorf("extra param num_ctx missing: %v", payload)
	}
	if _, ok := payload["metadata"]; ok {
		t.Error("metadata must not leak to provider payload")
	}
}
