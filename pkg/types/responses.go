package types

import "encoding/json"

// Usage mirrors the OpenAI usage object including the token-detail extensions
// LiteLLM reports (cached tokens, reasoning tokens).
type Usage struct {
	PromptTokens            int                      `json:"prompt_tokens"`
	CompletionTokens        int                      `json:"completion_tokens"`
	TotalTokens             int                      `json:"total_tokens"`
	PromptTokensDetails     *PromptTokensDetails     `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *CompletionTokensDetails `json:"completion_tokens_details,omitempty"`
}

type PromptTokensDetails struct {
	CachedTokens int `json:"cached_tokens"`
	AudioTokens  int `json:"audio_tokens,omitempty"`
}

type CompletionTokensDetails struct {
	ReasoningTokens int `json:"reasoning_tokens,omitempty"`
}

func (u Usage) Total() int { return u.PromptTokens + u.CompletionTokens }

// ChatCompletionResponse is the OpenAI chat.completion response shape.
type ChatCompletionResponse struct {
	ID                string   `json:"id"`
	Object            string   `json:"object"` // "chat.completion"
	Created           int64    `json:"created"`
	Model             string   `json:"model"`
	Choices           []Choice `json:"choices"`
	Usage             Usage    `json:"usage"`
	SystemFingerprint string   `json:"system_fingerprint,omitempty"`
}

type Choice struct {
	Index        int      `json:"index"`
	Message      *Message `json:"message,omitempty"`
	FinishReason string   `json:"finish_reason,omitempty"` // "stop"|"length"|"tool_calls"|"content_filter"|"function_call"
	Logprobs     any      `json:"logprobs,omitempty"`
}

// ChatCompletionChunk is one SSE stream chunk (object=chat.completion.chunk).
type ChatCompletionChunk struct {
	ID                string        `json:"id"`
	Object            string        `json:"object"`
	Created           int64         `json:"created"`
	Model             string        `json:"model"`
	Choices           []ChunkChoice `json:"choices"`
	Usage             *Usage        `json:"usage,omitempty"`
	SystemFingerprint string        `json:"system_fingerprint,omitempty"`
}

type ChunkChoice struct {
	Index        int     `json:"index"`
	Delta        Message `json:"delta"`
	FinishReason *string `json:"finish_reason"`
}

// StreamEvent is a normalized event emitted by provider stream adapters.
type StreamEvent struct {
	Chunk *ChatCompletionChunk
	Err   error
}

// CompletionResponse is the legacy text_completion response shape.
type CompletionResponse struct {
	ID      string             `json:"id"`
	Object  string             `json:"object"` // "text_completion"
	Created int64              `json:"created"`
	Model   string             `json:"model"`
	Choices []CompletionChoice `json:"choices"`
	Usage   Usage              `json:"usage"`
}

type CompletionChoice struct {
	Text         string `json:"text"`
	Index        int    `json:"index"`
	FinishReason string `json:"finish_reason,omitempty"`
	Logprobs     any    `json:"logprobs,omitempty"`
}

// EmbeddingResponse is the OpenAI /v1/embeddings response shape.
type EmbeddingResponse struct {
	Object string           `json:"object"` // "list"
	Model  string           `json:"model"`
	Data   []EmbeddingEntry `json:"data"`
	Usage  Usage            `json:"usage"`
}

type EmbeddingEntry struct {
	Object    string    `json:"object"` // "embedding"
	Index     int       `json:"index"`
	Embedding []float64 `json:"embedding"`
}

// ImageGenerationResponse mirrors /v1/images/generations.
type ImageGenerationResponse struct {
	Created int64       `json:"created"`
	Data    []ImageData `json:"data"`
}

type ImageData struct {
	URL           string `json:"url,omitempty"`
	B64JSON       string `json:"b64_json,omitempty"`
	RevisedPrompt string `json:"revised_prompt,omitempty"`
}

// RerankResponse is the Cohere-compatible rerank response LiteLLM returns.
type RerankResponse struct {
	ID      string         `json:"id,omitempty"`
	Results []RerankResult `json:"results"`
	Meta    any            `json:"meta,omitempty"`
}

type RerankResult struct {
	Index          int     `json:"index"`
	RelevanceScore float64 `json:"relevance_score"`
	Document       any     `json:"document,omitempty"`
}

// AudioTranscriptionResponse mirrors /v1/audio/transcriptions (json format).
type AudioTranscriptionResponse struct {
	Text     string          `json:"text"`
	Task     string          `json:"task,omitempty"`
	Language string          `json:"language,omitempty"`
	Duration float64         `json:"duration,omitempty"`
	Segments json.RawMessage `json:"segments,omitempty"`
	Words    json.RawMessage `json:"words,omitempty"`
}

// ModelRef is an entry of GET /v1/models.
type ModelRef struct {
	ID      string `json:"id"`
	Object  string `json:"object"` // "model"
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

type ModelListResponse struct {
	Object string     `json:"object"` // "list"
	Data   []ModelRef `json:"data"`
}
