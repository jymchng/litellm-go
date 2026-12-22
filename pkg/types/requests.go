// Package types defines the wire-level request/response contracts that the
// proxy exposes. They mirror the OpenAI API schema and the LiteLLM proxy
// extensions so the server is externally compatible with both.
package types

import "encoding/json"

// Message is a chat message. Content is `any` because the OpenAI schema allows
// either a string or an array of typed content parts (text / image_url / etc).
type Message struct {
	Role             string     `json:"role"`
	Content          any        `json:"content,omitempty"`
	Name             string     `json:"name,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
}

// ContentPart is one element of a multimodal content array.
type ContentPart struct {
	Type     string    `json:"type"` // "text" | "image_url" | "input_audio" ...
	Text     string    `json:"text,omitempty"`
	ImageURL *ImageURL `json:"image_url,omitempty"`
}

type ImageURL struct {
	URL    string `json:"url"`
	Detail string `json:"detail,omitempty"`
}

type ToolCall struct {
	Index    int              `json:"index,omitempty"`
	ID       string           `json:"id,omitempty"`
	Type     string           `json:"type,omitempty"`
	Function ToolCallFunction `json:"function,omitempty"`
}

type ToolCallFunction struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type Tool struct {
	Type     string       `json:"type"` // "function"
	Function ToolFunction `json:"function,omitempty"`
}

type ToolFunction struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
}

type ResponseFormat struct {
	Type       string `json:"type"` // "text" | "json_object" | "json_schema"
	JSONSchema any    `json:"json_schema,omitempty"`
}

type StreamOptions struct {
	IncludeUsage bool `json:"include_usage,omitempty"`
}

// ChatCompletionRequest is the OpenAI-compatible chat request plus the
// LiteLLM proxy extensions. Any field not declared here is preserved in
// ExtraParams and forwarded to the provider verbatim (LiteLLM passes through
// arbitrary provider-specific parameters).
type ChatCompletionRequest struct {
	Model               string          `json:"model"`
	Messages            []Message       `json:"messages"`
	FrequencyPenalty    *float64        `json:"frequency_penalty,omitempty"`
	LogitBias           map[string]int  `json:"logit_bias,omitempty"`
	Logprobs            *bool           `json:"logprobs,omitempty"`
	TopLogprobs         *int            `json:"top_logprobs,omitempty"`
	MaxTokens           *int            `json:"max_tokens,omitempty"`
	MaxCompletionTokens *int            `json:"max_completion_tokens,omitempty"`
	N                   *int            `json:"n,omitempty"`
	PresencePenalty     *float64        `json:"presence_penalty,omitempty"`
	ResponseFormat      *ResponseFormat `json:"response_format,omitempty"`
	Seed                *int            `json:"seed,omitempty"`
	Stop                any             `json:"stop,omitempty"`
	Stream              bool            `json:"stream,omitempty"`
	StreamOptions       *StreamOptions  `json:"stream_options,omitempty"`
	Temperature         *float64        `json:"temperature,omitempty"`
	TopP                *float64        `json:"top_p,omitempty"`
	Tools               []Tool          `json:"tools,omitempty"`
	ToolChoice          any             `json:"tool_choice,omitempty"`
	ParallelToolCalls   *bool           `json:"parallel_tool_calls,omitempty"`
	User                string          `json:"user,omitempty"`
	Metadata            map[string]any  `json:"metadata,omitempty"`

	// ExtraParams holds every unrecognized top-level JSON field. These are
	// forwarded to the provider (e.g. anthropic "thinking", ollama "num_ctx").
	ExtraParams map[string]any `json:"-"`
}

var chatKnownFields = map[string]struct{}{
	"model": {}, "messages": {}, "frequency_penalty": {}, "logit_bias": {},
	"logprobs": {}, "top_logprobs": {}, "max_tokens": {}, "max_completion_tokens": {},
	"n": {}, "presence_penalty": {}, "response_format": {}, "seed": {}, "stop": {},
	"stream": {}, "stream_options": {}, "temperature": {}, "top_p": {},
	"tools": {}, "tool_choice": {}, "parallel_tool_calls": {}, "user": {},
	"metadata": {}, "functions": {}, "function_call": {},
}

func (r *ChatCompletionRequest) UnmarshalJSON(data []byte) error {
	type alias ChatCompletionRequest
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*r = ChatCompletionRequest(a)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	r.ExtraParams = map[string]any{}
	for k, v := range raw {
		if _, ok := chatKnownFields[k]; ok {
			continue
		}
		var val any
		if err := json.Unmarshal(v, &val); err == nil {
			r.ExtraParams[k] = val
		}
	}
	return nil
}

// EffectiveMaxTokens returns max_completion_tokens if set, else max_tokens.
func (r *ChatCompletionRequest) EffectiveMaxTokens() *int {
	if r.MaxCompletionTokens != nil {
		return r.MaxCompletionTokens
	}
	return r.MaxTokens
}

// EmbeddingRequest mirrors /v1/embeddings. Input may be a string, a list of
// strings, or a list of token arrays.
type EmbeddingRequest struct {
	Model          string         `json:"model"`
	Input          any            `json:"input"`
	EncodingFormat string         `json:"encoding_format,omitempty"`
	Dimensions     *int           `json:"dimensions,omitempty"`
	User           string         `json:"user,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	ExtraParams    map[string]any `json:"-"`
}

var embeddingKnownFields = map[string]struct{}{
	"model": {}, "input": {}, "encoding_format": {}, "dimensions": {}, "user": {}, "metadata": {},
}

func (r *EmbeddingRequest) UnmarshalJSON(data []byte) error {
	type alias EmbeddingRequest
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*r = EmbeddingRequest(a)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	r.ExtraParams = map[string]any{}
	for k, v := range raw {
		if _, ok := embeddingKnownFields[k]; ok {
			continue
		}
		var val any
		if err := json.Unmarshal(v, &val); err == nil {
			r.ExtraParams[k] = val
		}
	}
	return nil
}

// CompletionRequest is the legacy text-completion request (/v1/completions).
type CompletionRequest struct {
	Model       string         `json:"model"`
	Prompt      any            `json:"prompt"` // string | []string | token arrays
	MaxTokens   *int           `json:"max_tokens,omitempty"`
	Temperature *float64       `json:"temperature,omitempty"`
	TopP        *float64       `json:"top_p,omitempty"`
	Stop        any            `json:"stop,omitempty"`
	Stream      bool           `json:"stream,omitempty"`
	Echo        bool           `json:"echo,omitempty"`
	N           *int           `json:"n,omitempty"`
	Suffix      string         `json:"suffix,omitempty"`
	Logprobs    *int           `json:"logprobs,omitempty"`
	BestOf      *int           `json:"best_of,omitempty"`
	User        string         `json:"user,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
	ExtraParams map[string]any `json:"-"`
}

var completionKnownFields = map[string]struct{}{
	"model": {}, "prompt": {}, "max_tokens": {}, "temperature": {}, "top_p": {},
	"stop": {}, "stream": {}, "echo": {}, "n": {}, "suffix": {}, "logprobs": {},
	"best_of": {}, "user": {}, "metadata": {},
}

func (r *CompletionRequest) UnmarshalJSON(data []byte) error {
	type alias CompletionRequest
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*r = CompletionRequest(a)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	r.ExtraParams = map[string]any{}
	for k, v := range raw {
		if _, ok := completionKnownFields[k]; ok {
			continue
		}
		var val any
		if err := json.Unmarshal(v, &val); err == nil {
			r.ExtraParams[k] = val
		}
	}
	return nil
}

// ImageGenerationRequest mirrors /v1/images/generations.
type ImageGenerationRequest struct {
	Model          string         `json:"model,omitempty"`
	Prompt         string         `json:"prompt"`
	N              *int           `json:"n,omitempty"`
	Size           string         `json:"size,omitempty"`
	Quality        string         `json:"quality,omitempty"`
	ResponseFormat string         `json:"response_format,omitempty"`
	Style          string         `json:"style,omitempty"`
	User           string         `json:"user,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	ExtraParams    map[string]any `json:"-"`
}

func (r *ImageGenerationRequest) UnmarshalJSON(data []byte) error {
	type alias ImageGenerationRequest
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*r = ImageGenerationRequest(a)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	r.ExtraParams = map[string]any{}
	for k, v := range raw {
		switch k {
		case "model", "prompt", "n", "size", "quality", "response_format", "style", "user", "metadata":
			continue
		}
		var val any
		if err := json.Unmarshal(v, &val); err == nil {
			r.ExtraParams[k] = val
		}
	}
	return nil
}

// RerankRequest is the Cohere-style rerank request (used by /v1/rerank and
// LiteLLM's native rerank endpoint).
type RerankRequest struct {
	Model           string         `json:"model"`
	Query           string         `json:"query"`
	TopN            *int           `json:"top_n,omitempty"`
	Documents       []any          `json:"documents"`
	ReturnDocuments *bool          `json:"return_documents,omitempty"`
	RankFields      []string       `json:"rank_fields,omitempty"`
	Metadata        map[string]any `json:"metadata,omitempty"`
	ExtraParams     map[string]any `json:"-"`
}

func (r *RerankRequest) UnmarshalJSON(data []byte) error {
	type alias RerankRequest
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*r = RerankRequest(a)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	r.ExtraParams = map[string]any{}
	for k, v := range raw {
		switch k {
		case "model", "query", "top_n", "documents", "return_documents", "rank_fields", "metadata":
			continue
		}
		var val any
		if err := json.Unmarshal(v, &val); err == nil {
			r.ExtraParams[k] = val
		}
	}
	return nil
}

// AudioSpeechRequest mirrors /v1/audio/speech (returns binary audio).
type AudioSpeechRequest struct {
	Model          string         `json:"model"`
	Input          string         `json:"input"`
	Voice          string         `json:"voice"`
	ResponseFormat string         `json:"response_format,omitempty"`
	Speed          *float64       `json:"speed,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	ExtraParams    map[string]any `json:"-"`
}

func (r *AudioSpeechRequest) UnmarshalJSON(data []byte) error {
	type alias AudioSpeechRequest
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*r = AudioSpeechRequest(a)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	r.ExtraParams = map[string]any{}
	for k, v := range raw {
		switch k {
		case "model", "input", "voice", "response_format", "speed", "metadata":
			continue
		}
		var val any
		if err := json.Unmarshal(v, &val); err == nil {
			r.ExtraParams[k] = val
		}
	}
	return nil
}

// AudioTranscriptionRequest mirrors /v1/audio/transcriptions; the multipart
// body is forwarded to the provider as-is.
type AudioTranscriptionRequest struct {
	Model       string         `json:"model"`
	Language    string         `json:"language,omitempty"`
	Prompt      string         `json:"prompt,omitempty"`
	Format      string         `json:"response_format,omitempty"`
	Temperature *float64       `json:"temperature,omitempty"`
	ExtraParams map[string]any `json:"-"`
}
