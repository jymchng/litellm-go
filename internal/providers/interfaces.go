// Package providers implements the provider abstraction: each LLM provider is
// adapted to a normalized interface so provider-specific formats never leak
// into the public API.
package providers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jymchng/litellm-go/pkg/types"
)

// Operation identifies a model API operation.
type Operation string

const (
	OpChat               Operation = "chat"
	OpCompletion         Operation = "completion"
	OpEmbedding          Operation = "embedding"
	OpImageGeneration    Operation = "image_generation"
	OpAudioSpeech        Operation = "audio_speech"
	OpAudioTranscription Operation = "audio_transcription"
	OpRerank             Operation = "rerank"
)

// ProviderConfig is the resolved per-deployment configuration passed to every
// provider call.
type ProviderConfig struct {
	Provider      string
	Model         string // provider-native model identifier (prefix stripped)
	APIKey        string
	APIBase       string
	APIVersion    string
	Timeout       time.Duration
	NumRetries    int
	RPM           *int
	TPM           *int
	Weight        float64
	CustomHeaders map[string]string
	LitellmModel  string // original litellm_params.model value (for pricing lookup)
}

// Provider is the normalized provider interface.
type Provider interface {
	Name() string
	Supports(op Operation) bool
	ChatCompletion(ctx context.Context, cfg *ProviderConfig, req *types.ChatCompletionRequest) (*types.ChatCompletionResponse, error)
	ChatCompletionStream(ctx context.Context, cfg *ProviderConfig, req *types.ChatCompletionRequest) (<-chan types.StreamEvent, error)
	Completion(ctx context.Context, cfg *ProviderConfig, req *types.CompletionRequest) (*types.CompletionResponse, error)
	Embedding(ctx context.Context, cfg *ProviderConfig, req *types.EmbeddingRequest) (*types.EmbeddingResponse, error)
	ImageGeneration(ctx context.Context, cfg *ProviderConfig, req *types.ImageGenerationRequest) (*types.ImageGenerationResponse, error)
	AudioSpeech(ctx context.Context, cfg *ProviderConfig, req *types.AudioSpeechRequest) (contentType string, body []byte, err error)
	AudioTranscription(ctx context.Context, cfg *ProviderConfig, contentType string, body []byte) (*types.AudioTranscriptionResponse, error)
	Rerank(ctx context.Context, cfg *ProviderConfig, req *types.RerankRequest) (*types.RerankResponse, error)
	ListModels(ctx context.Context, cfg *ProviderConfig) ([]string, error)
}

// UnsupportedError is returned for operations a provider does not implement.
type UnsupportedError struct {
	Provider  string
	Operation Operation
}

func (e *UnsupportedError) Error() string {
	return fmt.Sprintf("UnsupportedError: operation %q is not supported by provider %q", e.Operation, e.Provider)
}

// KnownPrefixToProvider maps LiteLLM model-string prefixes to providers.
var KnownPrefixToProvider = map[string]string{
	"openai": "openai", "text-completion-openai": "openai", "custom_openai": "openai",
	"azure": "azure", "azure_ai": "azure",
	"anthropic": "anthropic",
	"gemini":    "gemini", "google": "gemini",
	"cohere": "cohere", "cohere_chat": "cohere",
	"groq":    "groq",
	"mistral": "mistral", "codestral": "mistral",
	"ollama": "ollama", "ollama_chat": "ollama",
	"together_ai": "openai-compatible", "openrouter": "openai-compatible",
	"deepseek": "openai-compatible", "anyscale": "openai-compatible",
	"fireworks_ai": "openai-compatible", "aiml": "openai-compatible",
	"perplexity": "openai-compatible", "sambanova": "openai-compatible",
	"cerebras": "openai-compatible", "github_copilot": "openai-compatible",
	"xai": "openai-compatible", "glm": "openai-compatible", "moonshot": "openai-compatible",
}

// Providers with native adapters in this implementation.
var NativeProviders = map[string]bool{
	"openai": true, "azure": true, "anthropic": true, "gemini": true,
	"cohere": true, "groq": true, "mistral": true, "ollama": true,
	"openai-compatible": true,
}

// Providers explicitly NOT_STARTED in this implementation (upstream supports
// them; see docs/FEATURE_MATRIX.md).
var UnsupportedProviders = map[string]bool{
	"bedrock": true, "vertex_ai": true, "vertex_ai_beta": true,
	"sagemaker": true, "databricks": true, "huggingface": true,
	"palm": true, "ai21": true, "aleph_alpha": true, "amazon_nova": true,
}

// DefaultAPIBase returns the provider's default API base URL.
func DefaultAPIBase(provider string) string {
	switch provider {
	case "openai":
		return "https://api.openai.com/v1"
	case "azure":
		return "" // azure requires the resource-specific api_base
	case "anthropic":
		return "https://api.anthropic.com"
	case "gemini":
		return "https://generativelanguage.googleapis.com"
	case "cohere":
		return "https://api.cohere.com"
	case "groq":
		return "https://api.groq.com/openai/v1"
	case "mistral":
		return "https://api.mistral.ai/v1"
	case "ollama":
		return "http://localhost:11434/v1"
	case "together_ai":
		return "https://api.together.xyz/v1"
	case "openrouter":
		return "https://openrouter.ai/api/v1"
	case "deepseek":
		return "https://api.deepseek.com/v1"
	case "perplexity":
		return "https://api.perplexity.ai"
	case "fireworks_ai":
		return "https://api.fireworks.ai/inference/v1"
	case "cerebras":
		return "https://api.cerebras.ai/v1"
	case "sambanova":
		return "https://api.sambanova.ai/v1"
	default:
		return ""
	}
}

// ParseModelString splits a litellm_params.model value into (provider, model).
// Un-prefixed well-known model names are inferred like upstream does.
func ParseModelString(model string) (string, string) {
	i := strings.Index(model, "/")
	if i > 0 {
		prefix := model[:i]
		if p, ok := KnownPrefixToProvider[prefix]; ok {
			return p, model[i+1:]
		}
	}
	return InferProvider(model), model
}

// InferProvider guesses the provider from an un-prefixed model name.
func InferProvider(model string) string {
	switch {
	case strings.HasPrefix(model, "claude"):
		return "anthropic"
	case strings.HasPrefix(model, "gemini"), strings.HasPrefix(model, "text-embedding-004"),
		strings.HasPrefix(model, "imagen"), strings.HasPrefix(model, "gemma"):
		return "gemini"
	case strings.HasPrefix(model, "command"), strings.HasPrefix(model, "rerank-"):
		return "cohere"
	case strings.HasPrefix(model, "mistral"), strings.HasPrefix(model, "codestral"),
		strings.HasPrefix(model, "open-mistral"), strings.HasPrefix(model, "open-mixtral"),
		strings.HasPrefix(model, "magistral"):
		return "mistral"
	default:
		// openai, azure deployments, groq llama ids, ollama ids... default to
		// the OpenAI-compatible protocol, matching upstream's behavior of
		// routing unknown providers through the OpenAI adapter.
		return "openai"
	}
}

// New returns the provider adapter for the given provider name.
func New(provider string) (Provider, error) {
	switch provider {
	case "openai":
		return NewOpenAIStyle(OpenAIStyle{Name: "openai", DefaultBase: DefaultAPIBase("openai"),
			EndpointStyle: "openai", AuthStyle: "bearer", ExceptionPrefix: "OpenAIException"}), nil
	case "groq":
		return NewOpenAIStyle(OpenAIStyle{Name: "groq", DefaultBase: DefaultAPIBase("groq"),
			EndpointStyle: "openai", AuthStyle: "bearer", ExceptionPrefix: "GroqException"}), nil
	case "mistral":
		return NewOpenAIStyle(OpenAIStyle{Name: "mistral", DefaultBase: DefaultAPIBase("mistral"),
			EndpointStyle: "openai", AuthStyle: "bearer", ExceptionPrefix: "MistralException"}), nil
	case "ollama", "ollama_chat":
		return NewOpenAIStyle(OpenAIStyle{Name: "ollama", DefaultBase: DefaultAPIBase("ollama"),
			EndpointStyle: "openai", AuthStyle: "optional", ExceptionPrefix: "OllamaException"}), nil
	case "azure":
		return NewOpenAIStyle(OpenAIStyle{Name: "azure", DefaultBase: "",
			EndpointStyle: "azure", AuthStyle: "api-key", ExceptionPrefix: "AzureException",
			APIVersionDefault: "2024-10-21"}), nil
	case "openai-compatible", "together_ai", "openrouter", "deepseek", "perplexity",
		"fireworks_ai", "cerebras", "sambanova", "custom_openai":
		return NewOpenAIStyle(OpenAIStyle{Name: provider, DefaultBase: DefaultAPIBase(provider),
			EndpointStyle: "openai", AuthStyle: "bearer", ExceptionPrefix: "OpenAIException"}), nil
	case "anthropic":
		return NewAnthropicProvider(), nil
	case "gemini":
		return NewGeminiProvider(), nil
	case "cohere":
		return NewCohereProvider(), nil
	default:
		return nil, fmt.Errorf("UnsupportedProviderError: provider %q has no adapter in this implementation (see docs/FEATURE_MATRIX.md)", provider)
	}
}
