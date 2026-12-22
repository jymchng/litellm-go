// Package callbacks implements LiteLLM-compatible logging callbacks:
// success/failure hooks invoked after each call. Supported integrations are
// validated at startup; unsupported upstream integration names are rejected
// with a clear error instead of being silently ignored.
package callbacks

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/jymchng/litellm-go/internal/config"
	"github.com/jymchng/litellm-go/internal/observability"
	"github.com/jymchng/litellm-go/pkg/types"
)

// CallEvent is the payload delivered to callbacks (mirrors LiteLLM's
// StandardLoggingPayload essentials without message contents unless enabled).
type CallEvent struct {
	RequestID    string         `json:"request_id"`
	CallType     string         `json:"call_type"`
	Model        string         `json:"model"`
	Provider     string         `json:"provider"`
	ModelID      string         `json:"model_id"`
	APIKeyHash   string         `json:"api_key"`
	TeamID       string         `json:"team_id"`
	UserID       string         `json:"end_user"`
	Status       string         `json:"status"` // success | failure
	Usage        types.Usage    `json:"usage"`
	Cost         float64        `json:"spend"`
	StartTime    time.Time      `json:"startTime"`
	EndTime      time.Time      `json:"endTime"`
	LatencyMs    float64        `json:"latency_ms"`
	Tags         []string       `json:"tags,omitempty"`
	Metadata     map[string]any `json:"metadata,omitempty"`
	ErrorSummary string         `json:"error_summary,omitempty"`
}

// Hook receives call events. Implementations must be safe for concurrent use.
type Hook interface {
	Name() string
	OnSuccess(ctx context.Context, e *CallEvent)
	OnFailure(ctx context.Context, e *CallEvent)
}

// Registry dispatches events to registered hooks asynchronously.
type Registry struct {
	mu    sync.RWMutex
	hooks []Hook
	log   *slog.Logger
}

func NewRegistry(log *slog.Logger) *Registry {
	if log == nil {
		log = slog.Default()
	}
	return &Registry{log: log}
}

// Build constructs the registry from config; unknown callback names fail
// startup validation (never silently dropped).
func Build(cfg *config.Config, log *slog.Logger, metrics *observability.Metrics) (*Registry, error) {
	r := NewRegistry(log)
	names := map[string]bool{}
	for _, n := range cfg.LiteLLMSettings.SuccessCallbacks {
		names[n] = true
	}
	for _, n := range cfg.LiteLLMSettings.FailureCallbacks {
		names[n] = true
	}
	for n := range names {
		switch n {
		case "prometheus":
			if metrics != nil {
				r.Add(NewPrometheusHook(metrics))
			}
		case "logging":
			r.Add(NewLoggingHook(log))
		case "custom_webhook":
			url := os.Getenv("CUSTOM_WEBHOOK_URL")
			if url == "" {
				return nil, &UnsupportedCallbackError{Name: n,
					Reason: "custom_webhook requires CUSTOM_WEBHOOK_URL environment variable"}
			}
			r.Add(NewWebhookHook(url))
		case "spend_logs", "opentelemetry":
			// handled directly by the core pipeline; registered as no-op hook
			r.Add(&noopHook{name: n})
		default:
			return nil, &UnsupportedCallbackError{Name: n,
				Reason: "not implemented in the Go proxy (see docs/FEATURE_MATRIX.md); supported: prometheus, logging, custom_webhook, spend_logs, opentelemetry"}
		}
	}
	return r, nil
}

// UnsupportedCallbackError fails fast on unimplemented integrations.
type UnsupportedCallbackError struct {
	Name   string
	Reason string
}

func (e *UnsupportedCallbackError) Error() string {
	return "callbacks: " + e.Name + ": " + e.Reason
}

func (r *Registry) Add(h Hook) {
	r.mu.Lock()
	r.hooks = append(r.hooks, h)
	r.mu.Unlock()
}

// EmitSuccess delivers a success event to all hooks.
func (r *Registry) EmitSuccess(ctx context.Context, e *CallEvent) {
	r.mu.RLock()
	hooks := append([]Hook(nil), r.hooks...)
	r.mu.RUnlock()
	for _, h := range hooks {
		go safeHook(h.Name(), func() { h.OnSuccess(ctx, e) }, r.log)
	}
}

// EmitFailure delivers a failure event to all hooks.
func (r *Registry) EmitFailure(ctx context.Context, e *CallEvent) {
	r.mu.RLock()
	hooks := append([]Hook(nil), r.hooks...)
	r.mu.RUnlock()
	for _, h := range hooks {
		go safeHook(h.Name(), func() { h.OnFailure(ctx, e) }, r.log)
	}
}

func safeHook(name string, fn func(), log *slog.Logger) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Error("callback panic", "hook", name, "panic", rec)
		}
	}()
	fn()
}

// ---- built-in hooks ----

type noopHook struct{ name string }

func (n *noopHook) Name() string                          { return n.name }
func (n *noopHook) OnSuccess(context.Context, *CallEvent) {}
func (n *noopHook) OnFailure(context.Context, *CallEvent) {}

// PrometheusHook increments the proxy metric series.
type PrometheusHook struct{ m *observability.Metrics }

func NewPrometheusHook(m *observability.Metrics) *PrometheusHook { return &PrometheusHook{m: m} }

func (h *PrometheusHook) Name() string { return "prometheus" }

func (h *PrometheusHook) OnSuccess(_ context.Context, e *CallEvent) {
	if h.m == nil {
		return
	}
	h.m.RequestsTotal.WithLabelValues(e.CallType, "200", e.Model, e.Provider).Inc()
	h.m.RequestDuration.WithLabelValues(e.CallType, e.Model, e.Provider).Observe(e.LatencyMs / 1000)
	h.m.TokensTotal.WithLabelValues("prompt", e.Model).Add(float64(e.Usage.PromptTokens))
	h.m.TokensTotal.WithLabelValues("completion", e.Model).Add(float64(e.Usage.CompletionTokens))
	h.m.SpendTotal.WithLabelValues(e.Model).Add(e.Cost)
}

func (h *PrometheusHook) OnFailure(_ context.Context, e *CallEvent) {
	if h.m == nil {
		return
	}
	h.m.RequestsTotal.WithLabelValues(e.CallType, "500", e.Model, e.Provider).Inc()
}

// LoggingHook writes structured log records.
type LoggingHook struct{ log *slog.Logger }

func NewLoggingHook(log *slog.Logger) *LoggingHook { return &LoggingHook{log: log} }

func (h *LoggingHook) Name() string { return "logging" }

func (h *LoggingHook) OnSuccess(_ context.Context, e *CallEvent) {
	h.log.Info("llm call", "request_id", e.RequestID, "call_type", e.CallType,
		"model", e.Model, "provider", e.Provider, "status", "success",
		"prompt_tokens", e.Usage.PromptTokens, "completion_tokens", e.Usage.CompletionTokens,
		"spend", e.Cost, "latency_ms", e.LatencyMs, "tags", e.Tags)
}

func (h *LoggingHook) OnFailure(_ context.Context, e *CallEvent) {
	h.log.Error("llm call failed", "request_id", e.RequestID, "call_type", e.CallType,
		"model", e.Model, "provider", e.Provider, "error", e.ErrorSummary, "latency_ms", e.LatencyMs)
}

// WebhookHook POSTs event JSON to a custom endpoint.
type WebhookHook struct {
	url    string
	client *http.Client
}

func NewWebhookHook(url string) *WebhookHook {
	return &WebhookHook{url: url, client: &http.Client{Timeout: 5 * time.Second}}
}

func (h *WebhookHook) Name() string { return "custom_webhook" }

func (h *WebhookHook) OnSuccess(ctx context.Context, e *CallEvent) { h.post(ctx, e) }
func (h *WebhookHook) OnFailure(ctx context.Context, e *CallEvent) { h.post(ctx, e) }

func (h *WebhookHook) post(ctx context.Context, e *CallEvent) {
	b, _ := json.Marshal(e)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url, bytes.NewReader(b))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}
