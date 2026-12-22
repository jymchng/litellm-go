// Package integration provides the test server assembly (fake
// OpenAI-compatible provider + fully wired Fiber app). The exported TestEnv
// is also used by the compatibility harness in tests/compat.
package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/jymchng/litellm-go/internal/api"
	"github.com/jymchng/litellm-go/internal/auth"
	"github.com/jymchng/litellm-go/internal/cache"
	"github.com/jymchng/litellm-go/internal/callbacks"
	"github.com/jymchng/litellm-go/internal/config"
	"github.com/jymchng/litellm-go/internal/core"
	"github.com/jymchng/litellm-go/internal/database"
	"github.com/jymchng/litellm-go/internal/guardrails"
	"github.com/jymchng/litellm-go/internal/observability"
	"github.com/jymchng/litellm-go/internal/ratelimit"
	"github.com/jymchng/litellm-go/internal/router"
	"github.com/jymchng/litellm-go/internal/spend"
)

// MasterKey is the master key used by all test environments.
const MasterKey = "sk-test-master-key"

// fakeProviderServer simulates an OpenAI-compatible provider (equivalent of
// upstream tests/fake_openai_endpoint.py).
type fakeProviderServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests int
	failNext int // return 429 this many times before success
	lastBody map[string]any
}

func newFakeProvider() *fakeProviderServer {
	f := &fakeProviderServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.requests++
		f.lastBody = body
		fail := f.failNext > 0
		if fail {
			f.failNext--
		}
		f.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"Rate limit reached for fake","type":"requests","code":"rate_limit_exceeded"}}`))
			return
		}
		stream, _ := body["stream"].(bool)
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			id := "chatcmpl-fake-stream"
			created := 1700000000
			chunk := func(delta map[string]any, finish *string, usage *map[string]any) string {
				b := map[string]any{"id": id, "object": "chat.completion.chunk", "created": created,
					"model": body["model"], "choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}}}
				if usage != nil {
					b["usage"] = *usage
					b["choices"] = []map[string]any{}
				}
				out, _ := json.Marshal(b)
				return string(out)
			}
			fmt.Fprintf(w, "data: %s\n\n", chunk(map[string]any{"role": "assistant"}, nil, nil))
			fmt.Fprintf(w, "data: %s\n\n", chunk(map[string]any{"content": "Hello"}, nil, nil))
			fmt.Fprintf(w, "data: %s\n\n", chunk(map[string]any{"content": " from fake"}, nil, nil))
			fr := "stop"
			fmt.Fprintf(w, "data: %s\n\n", chunk(map[string]any{}, &fr, nil))
			if so, ok := body["stream_options"].(map[string]any); ok {
				if inc, _ := so["include_usage"].(bool); inc {
					u := map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}
					fmt.Fprintf(w, "data: %s\n\n", chunk(nil, nil, &u))
				}
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "chatcmpl-fake-123",
			"object": "chat.completion",
			"created": 1700000000,
			"model": "gpt-4o",
			"choices": [{"index": 0, "message": {"role": "assistant", "content": "Hello from fake provider!"}, "finish_reason": "stop"}],
			"usage": {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}
		}`))
	})
	mux.HandleFunc("/v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","model":"text-embedding-3-small","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2,0.3]}],"usage":{"prompt_tokens":3,"total_tokens":3}}`))
	})
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"gpt-4o"},{"id":"gpt-4o-mini"}]}`))
	})
	f.Server = httptest.NewServer(mux)
	return f
}

// TestEnv is a fully wired server for tests and the compat harness.
type TestEnv struct {
	App     *fiber.App
	Cfg     *config.Config
	Store   database.Store
	Router  *router.Router
	Service *core.Service
	Auth    *auth.Authenticator
	Fake    *fakeProviderServer
}

// EnvOptions controls the environment assembly.
type EnvOptions struct {
	CacheEnabled bool
}

// NewEnv builds the default test environment.
func NewEnv() *TestEnv { return NewEnvWithOptions(EnvOptions{}) }

// NewEnvWithOptions builds a test environment with options.
func NewEnvWithOptions(opts EnvOptions) *TestEnv {
	fake := newFakeProvider()
	cfg := &config.Config{}
	cfg.GeneralSettings.MasterKey = MasterKey
	cfg.ModelList = []config.ModelListEntry{
		{ModelName: "gpt-4o", LitellmParams: config.LitellmParams{Model: "openai/gpt-4o", APIKey: "fake-key", APIBase: fake.URL + "/v1"}},
		{ModelName: "gpt-4o", LitellmParams: config.LitellmParams{Model: "openai/gpt-4o-mini", APIKey: "fake-key", APIBase: fake.URL + "/v1"}},
		{ModelName: "text-embedding-3-small", LitellmParams: config.LitellmParams{Model: "openai/text-embedding-3-small", APIKey: "fake-key", APIBase: fake.URL + "/v1"}},
	}
	cfg.Defaults()
	if opts.CacheEnabled {
		on := true
		cfg.LiteLLMSettings.Cache = &on
	}
	return envFromConfig(cfg, fake)
}

// NewEnvWithStrategy builds an env with a specific routing strategy.
func NewEnvWithStrategy(strategy string) *TestEnv {
	env := NewEnv()
	env.Cfg.RouterSettings.RoutingStrategy = strategy
	r, err := router.New(env.Cfg, ratelimit.NewMemoryLimiter())
	if err != nil {
		panic(err)
	}
	env.Router = r
	env.Service.Router = r
	return env
}

func envFromConfig(cfg *config.Config, fake *fakeProviderServer) *TestEnv {
	log := slog.Default()
	metrics := observability.NewMetrics()
	store := database.NewMemoryStore()
	limiter := ratelimit.NewMemoryLimiter()
	r, err := router.New(cfg, limiter)
	if err != nil {
		panic(err)
	}
	memCache := cache.NewMemoryCache(1000)
	auther := auth.NewAuthenticator(cfg.GeneralSettings.MasterKey, store)
	gr, err := guardrails.NewEngine(nil)
	if err != nil {
		panic(err)
	}
	cbRegistry, err := callbacks.Build(cfg, log, metrics)
	if err != nil {
		panic(err)
	}
	svc := &core.Service{
		Cfg: cfg, Router: r, Auth: auther, Store: store, Limiter: limiter,
		Cache: memCache, Guardrails: gr, Callbacks: cbRegistry, Metrics: metrics,
		Spend: spend.NewRecorder(store, log), Log: log,
		CacheEnabled: cfg.LiteLLMSettings.Cache != nil && *cfg.LiteLLMSettings.Cache,
	}
	srv := api.New(cfg, svc, auther, store, r, metrics, log, "test")
	return &TestEnv{App: srv.App(), Cfg: cfg, Store: store, Router: r, Service: svc, Auth: auther, Fake: fake}
}

// Do performs an HTTP request against the test server.
func (e *TestEnv) Do(t testingT, method, path, bearer string, body any, headers map[string]string) (int, string) {
	var req *http.Request
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		req = httptest.NewRequest(method, path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := e.App.Test(req, 15000)
	if err != nil {
		t.Fatalf("request %s %s failed: %v", method, path, err)
	}
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, buf.String()
}

// testingT is the minimal *testing.T surface used here.
type testingT interface {
	Fatalf(format string, args ...any)
}

// RequestCount returns the number of provider requests seen by the fake.
func (e *TestEnv) RequestCount() int {
	e.Fake.mu.Lock()
	defer e.Fake.mu.Unlock()
	return e.Fake.requests
}

// SetFailNext makes the fake provider return 429 for the next n requests.
func (e *TestEnv) SetFailNext(n int) {
	e.Fake.mu.Lock()
	e.Fake.failNext = n
	e.Fake.mu.Unlock()
}

var _ = time.Now
