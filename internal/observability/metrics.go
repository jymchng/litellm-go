// Package observability provides Prometheus metrics, structured logging, and
// request middleware (request-id, recovery, metrics, timeout).
package observability

import (
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics holds the Prometheus collectors for the proxy.
type Metrics struct {
	RequestsTotal   *prometheus.CounterVec
	RequestDuration *prometheus.HistogramVec
	TokensTotal     *prometheus.CounterVec
	SpendTotal      *prometheus.CounterVec
	DeploysCooldown prometheus.Gauge
	InFlight        prometheus.Gauge
	registry        *prometheus.Registry
}

func NewMetrics() *Metrics {
	reg := prometheus.NewRegistry()
	m := &Metrics{registry: reg}
	m.RequestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "litellm_proxy_requests_total",
		Help: "Total model requests by route/status/model/provider.",
	}, []string{"route", "status", "model", "provider"})
	m.RequestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "litellm_proxy_request_duration_seconds",
		Help:    "Model call latency.",
		Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60},
	}, []string{"route", "model", "provider"})
	m.TokensTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "litellm_proxy_tokens_total",
		Help: "Total tokens processed by type and model.",
	}, []string{"type", "model"})
	m.SpendTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "litellm_proxy_spend_total",
		Help: "Total computed spend in USD by model.",
	}, []string{"model"})
	m.DeploysCooldown = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "litellm_proxy_deployments_in_cooldown",
		Help: "Deployments currently in cooldown.",
	})
	m.InFlight = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "litellm_proxy_inflight_requests",
		Help: "Requests currently in flight.",
	})
	reg.MustRegister(m.RequestsTotal, m.RequestDuration, m.TokensTotal, m.SpendTotal, m.DeploysCooldown, m.InFlight)
	return m
}

// Handler returns the /metrics HTTP handler.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// ---- logging ----

// NewLogger builds the structured logger. LOG_LEVEL=debug|info|warn|error,
// LOG_FORMAT=text|json (default json in production style).
func NewLogger() *slog.Logger {
	level := slog.LevelInfo
	switch strings.ToLower(os.Getenv("LOG_LEVEL")) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	var handler slog.Handler
	if strings.EqualFold(os.Getenv("LOG_FORMAT"), "text") {
		handler = slog.NewTextHandler(os.Stdout, opts)
	} else {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	}
	return slog.New(handler)
}

// RedactHeaders strips credentials from header maps before logging.
func RedactHeaders(h map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range h {
		lk := strings.ToLower(k)
		if lk == "authorization" || lk == "api-key" || lk == "x-api-key" || lk == "cookie" {
			out[k] = "[REDACTED]"
		} else {
			out[k] = v
		}
	}
	return out
}

// ---- tracing (minimal OTLP-HTTP JSON spans) ----

// Tracer exports span records to an OTLP/HTTP endpoint when configured.
// Full OpenTelemetry SDK integration is tracked in docs/FEATURE_MATRIX.md.
type Tracer struct {
	Endpoint string
	mu       sync.Mutex
	client   *http.Client
}

func NewTracer() *Tracer {
	return &Tracer{Endpoint: os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"), client: &http.Client{Timeout: 5 * time.Second}}
}

type spanRecord struct {
	Name       string            `json:"name"`
	TraceID    string            `json:"trace_id"`
	StartedAt  time.Time         `json:"started_at"`
	DurationMs float64           `json:"duration_ms"`
	Attributes map[string]string `json:"attributes,omitempty"`
	Status     string            `json:"status"`
}

// RecordSpan posts a span record asynchronously; failures never affect
// inference (observability must not break the request path).
func (t *Tracer) RecordSpan(name, traceID string, started time.Time, attrs map[string]string, status string) {
	if t == nil || t.Endpoint == "" {
		return
	}
	rec := spanRecord{Name: name, TraceID: traceID, StartedAt: started,
		DurationMs: float64(time.Since(started).Milliseconds()), Attributes: attrs, Status: status}
	go func() {
		defer func() { _ = recover() }()
		b, _ := jsonMarshal(rec)
		req, err := http.NewRequest(http.MethodPost, strings.TrimRight(t.Endpoint, "/")+"/v1/traces", strings.NewReader(string(b)))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := t.client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
}
