package integration

import (
	"encoding/json"
	"testing"

	"github.com/jymchng/litellm-go/internal/config"
	"github.com/jymchng/litellm-go/internal/guardrails"
)

// newTestEnv returns the standard test environment (test-side helper).
func newTestEnv(t *testing.T) *TestEnv {
	t.Helper()
	return NewEnv()
}

// env.do (lowercase sugar used inside the tests).
func (e *TestEnv) do(t *testing.T, method, path, bearer string, body any, headers map[string]string) (int, string) {
	t.Helper()
	return e.Do(t, method, path, bearer, body, headers)
}

// env.mustStatus asserts an expected status code.
func (e *TestEnv) mustStatus(t *testing.T, status int, body string, want int) {
	t.Helper()
	if status != want {
		t.Fatalf("status = %d, want %d; body: %s", status, want, body)
	}
}

// jsonMap parses a JSON object response.
func jsonMap(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("invalid JSON response: %v; body: %s", err, body)
	}
	return m
}

func newKeywordGuardrail(t *testing.T) *guardrails.Engine {
	t.Helper()
	e, err := guardrails.NewEngine([]config.Guardrail{{
		GuardrailName: "test-block", Modes: []string{"pre_call"}, Type: "keyword",
		DenyKeywords: []string{"forbiddenword"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func newPIIGuardrail(t *testing.T) *guardrails.Engine {
	t.Helper()
	e, err := guardrails.NewEngine([]config.Guardrail{{
		GuardrailName: "pii", Modes: []string{"pre_call"}, Type: "pii",
		PIIAction: "MASK", PIIEntities: []string{"EMAIL_ADDRESS"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return e
}
