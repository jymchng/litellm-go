package integration

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jymchng/litellm-go/internal/config"
	"github.com/jymchng/litellm-go/internal/ratelimit"
	"github.com/jymchng/litellm-go/internal/router"
)

// ---- Core pipeline over HTTP (port of tests/local_testing/test_chat_completion.py
// and tests/proxy_server proxy behavior) ----

func TestChatCompletionNonStream(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "POST", "/v1/chat/completions", MasterKey, map[string]any{
		"model":    "gpt-4o",
		"messages": []map[string]any{{"role": "user", "content": "Say hello"}},
	}, nil)
	env.mustStatus(t, status, body, 200)
	resp := jsonMap(t, body)
	if resp["object"] != "chat.completion" {
		t.Errorf("object = %v", resp["object"])
	}
	if resp["model"] != "gpt-4o" {
		t.Errorf("model echo = %v", resp["model"])
	}
	choices, ok := resp["choices"].([]any)
	if !ok || len(choices) != 1 {
		t.Fatalf("choices = %v", resp["choices"])
	}
	c0 := choices[0].(map[string]any)
	msg := c0["message"].(map[string]any)
	if msg["role"] != "assistant" {
		t.Errorf("role = %v", msg["role"])
	}
	if msg["content"] != "Hello from fake provider!" {
		t.Errorf("content = %v", msg["content"])
	}
	if c0["finish_reason"] != "stop" {
		t.Errorf("finish_reason = %v", c0["finish_reason"])
	}
	usage := resp["usage"].(map[string]any)
	if usage["prompt_tokens"].(float64) != 10 || usage["completion_tokens"].(float64) != 5 {
		t.Errorf("usage = %v", usage)
	}
}

func TestChatCompletionExtraParamsPassThrough(t *testing.T) {
	env := newTestEnv(t)
	env.do(t, "POST", "/v1/chat/completions", MasterKey, map[string]any{
		"model":    "gpt-4o",
		"messages": []map[string]any{{"role": "user", "content": "hi"}},
		"num_ctx":  4096, // arbitrary provider-specific param
	}, nil)
	if got := env.Fake.lastBody["num_ctx"].(float64); got != 4096 {
		t.Errorf("extra param not forwarded: %v", env.Fake.lastBody)
	}
	if _, ok := env.Fake.lastBody["metadata"]; ok {
		t.Error("proxy metadata must not reach the provider")
	}
}

func TestUnknownModel404(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "POST", "/v1/chat/completions", MasterKey, map[string]any{
		"model":    "definitely-missing",
		"messages": []map[string]any{{"role": "user", "content": "x"}},
	}, nil)
	env.mustStatus(t, status, body, 404)
	if !strings.Contains(body, "not found") {
		t.Errorf("body = %s", body)
	}
}

func TestAuthRequired(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "POST", "/v1/chat/completions", "", map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "x"}},
	}, nil)
	env.mustStatus(t, status, body, 401)
	if !strings.Contains(body, "error") {
		t.Errorf("error envelope missing: %s", body)
	}
	status, body = env.do(t, "POST", "/v1/chat/completions", "sk-wrong", map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "x"}},
	}, nil)
	env.mustStatus(t, status, body, 401)
}

func TestEmbeddings(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "POST", "/v1/embeddings", MasterKey, map[string]any{
		"model": "text-embedding-3-small", "input": "hello world",
	}, nil)
	env.mustStatus(t, status, body, 200)
	resp := jsonMap(t, body)
	if resp["object"] != "list" {
		t.Errorf("object = %v", resp["object"])
	}
	data := resp["data"].([]any)
	if len(data) != 1 || data[0].(map[string]any)["embedding"] == nil {
		t.Errorf("data = %v", data)
	}
}

func TestModelsEndpoints(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "GET", "/v1/models", MasterKey, nil, nil)
	env.mustStatus(t, status, body, 200)
	resp := jsonMap(t, body)
	if resp["object"] != "list" {
		t.Errorf("object = %v", resp["object"])
	}
	data := resp["data"].([]any)
	found := false
	for _, d := range data {
		if d.(map[string]any)["id"] == "gpt-4o" {
			found = true
		}
	}
	if !found {
		t.Errorf("gpt-4o missing from %v", data)
	}
	status, body = env.do(t, "GET", "/v1/models/gpt-4o", MasterKey, nil, nil)
	env.mustStatus(t, status, body, 200)
	status, body = env.do(t, "GET", "/v1/models/nope", MasterKey, nil, nil)
	env.mustStatus(t, status, body, 404)
}

// Failover: primary deployment returns 429 once, retry lands on the healthy
// deployment (router cooldown + retry, port of tests/router_tests cooldowns).
func TestFailoverOnRateLimit(t *testing.T) {
	env := integrationNewEnvLeastBusy(t)
	env.SetFailNext(1)
	status, body := env.do(t, "POST", "/v1/chat/completions", MasterKey, map[string]any{
		"model":    "gpt-4o",
		"messages": []map[string]any{{"role": "user", "content": "hi"}},
	}, nil)
	env.mustStatus(t, status, body, 200)
	// Exactly two provider calls: the failed attempt + the successful retry.
	if got := env.RequestCount(); got != 2 {
		t.Errorf("provider requests = %d, want 2 (failover)", got)
	}
}

// integrationNewEnvLeastBusy builds a deterministic least-busy environment.
func integrationNewEnvLeastBusy(t *testing.T) *TestEnv {
	t.Helper()
	env := NewEnvWithOptions(EnvOptions{})
	env.Cfg.ModelList = []config.ModelListEntry{
		{ModelName: "gpt-4o", LitellmParams: config.LitellmParams{Model: "openai/gpt-4o", APIKey: "fake-key", APIBase: env.Fake.URL + "/v1"}},
		{ModelName: "gpt-4o", LitellmParams: config.LitellmParams{Model: "openai/gpt-4o-mini", APIKey: "fake-key", APIBase: env.Fake.URL + "/v1"}},
	}
	env.Cfg.RouterSettings.RoutingStrategy = "least-busy"
	r, err := router.New(env.Cfg, ratelimit.NewMemoryLimiter())
	if err != nil {
		t.Fatal(err)
	}
	env.Router = r
	env.Service.Router = r
	return env
}

// ---- spend tracking over HTTP ----

func TestSpendLogsAfterRequest(t *testing.T) {
	env := newTestEnv(t)
	env.do(t, "POST", "/v1/chat/completions", MasterKey, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "count me"}},
	}, nil)
	status, body := env.do(t, "GET", "/spend/logs", MasterKey, nil, nil)
	env.mustStatus(t, status, body, 200)
	resp := jsonMap(t, body)
	results := resp["results"].([]any)
	if len(results) == 0 {
		t.Fatal("spend logs empty after request")
	}
	l0 := results[0].(map[string]any)
	if l0["spend"].(float64) <= 0 {
		t.Errorf("spend must be > 0, got %v", l0["spend"])
	}
	if l0["model"] != "gpt-4o" {
		t.Errorf("model = %v", l0["model"])
	}
	if l0["prompt_tokens"].(float64) != 10 {
		t.Errorf("prompt_tokens = %v", l0["prompt_tokens"])
	}
}

func TestSpendLogsNonAdminSelfOnly(t *testing.T) {
	env := newTestEnv(t)
	// Create a virtual key and use it.
	status, body := env.do(t, "POST", "/key/generate", MasterKey, map[string]any{"key_alias": "mine"}, nil)
	env.mustStatus(t, status, body, 200)
	key := jsonMap(t, body)["key"].(string)
	env.do(t, "POST", "/v1/chat/completions", key, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "hi"}},
	}, nil)
	status, body = env.do(t, "GET", "/spend/logs", key, nil, nil)
	env.mustStatus(t, status, body, 200)
	results := jsonMap(t, body)["results"].([]any)
	if len(results) == 0 {
		t.Fatal("expected own-key spend logs")
	}
	// Admin endpoints must reject virtual keys.
	status, _ = env.do(t, "GET", "/global/spend/keys", key, nil, nil)
	if status != 403 {
		t.Errorf("virtual key on admin endpoint = %d, want 403", status)
	}
}

// ---- health & metrics ----

func TestHealthEndpoints(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "GET", "/health/liveliness", "", nil, nil)
	env.mustStatus(t, status, body, 200)
	if !strings.Contains(body, "alive") {
		t.Errorf("liveliness body = %s", body)
	}
	status, body = env.do(t, "GET", "/health/readiness", "", nil, nil)
	env.mustStatus(t, status, body, 200)
	status, body = env.do(t, "GET", "/health", "", nil, nil)
	env.mustStatus(t, status, body, 200)
	resp := jsonMap(t, body)
	if resp["healthy_count"].(float64) < 2 {
		t.Errorf("healthy_count = %v", resp["healthy_count"])
	}
}

func TestMetricsEndpoint(t *testing.T) {
	env := newTestEnv(t)
	env.do(t, "POST", "/v1/chat/completions", MasterKey, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "m"}},
	}, nil)
	status, body := env.do(t, "GET", "/metrics", "", nil, nil)
	env.mustStatus(t, status, body, 200)
	if !strings.Contains(body, "litellm_proxy_requests_total") {
		t.Error("prometheus metric missing")
	}
}

// ---- caching ----

func TestCacheHit(t *testing.T) {
	env := NewEnvWithOptions(EnvOptions{CacheEnabled: true})
	req := map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "cache me"}},
	}
	status1, body1 := env.do(t, "POST", "/v1/chat/completions", MasterKey, req, nil)
	env.mustStatus(t, status1, body1, 200)
	n := env.RequestCount()
	status2, body2 := env.do(t, "POST", "/v1/chat/completions", MasterKey, req, nil)
	env.mustStatus(t, status2, body2, 200)
	resp2 := jsonMap(t, body2)
	if !strings.HasPrefix(resp2["id"].(string), "chatcmpl-cache") {
		t.Errorf("second response not served from cache: id=%v", resp2["id"])
	}
	if n2 := env.RequestCount(); n2 != n {
		t.Errorf("provider hit again on cached request: %d -> %d", n, n2)
	}
}

// ---- guardrails ----

func TestGuardrailKeywordBlock(t *testing.T) {
	env := newTestEnv(t)
	env.Service.Guardrails = newKeywordGuardrail(t)
	status, body := env.do(t, "POST", "/v1/chat/completions", MasterKey, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "please say forbiddenword now"}},
	}, nil)
	env.mustStatus(t, status, body, 400)
	if !strings.Contains(body, "guardrail") && !strings.Contains(body, "Guardrail") {
		t.Errorf("guardrail error expected, got %s", body)
	}
	// PII masking path
	env.Service.Guardrails = newPIIGuardrail(t)
	status, body = env.do(t, "POST", "/v1/chat/completions", MasterKey, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "email me at john@example.com"}},
	}, nil)
	env.mustStatus(t, status, body, 200)
}

// ---- error passthrough ----

func TestProviderRateLimitPassthrough(t *testing.T) {
	env := newTestEnv(t)
	env.SetFailNext(3)
	status, body := env.do(t, "POST", "/v1/chat/completions", MasterKey, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "x"}},
	}, nil)
	if status != 429 {
		t.Errorf("status = %d, want 429; body=%s", status, body)
	}
	if !strings.Contains(body, "Rate limit") {
		t.Errorf("body = %s", body)
	}
}

var _ = json.Marshal
