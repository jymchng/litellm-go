package unit

import (
	"testing"

	"github.com/jymchng/litellm-go/pkg/cost"
	"github.com/jymchng/litellm-go/pkg/errors"
	"github.com/jymchng/litellm-go/pkg/utils"
)

// Cost calculation tests, ported from upstream completion_cost semantics
// (known models produce known costs; unknown models produce 0).
func TestCostForUsage(t *testing.T) {
	// gpt-4o: $2.50/1M input, $10/1M output
	c := cost.CostForUsage("gpt-4o", 1000, 500, 0)
	want := float64(1000)*0.0000025 + float64(500)*0.00001
	if c != want {
		t.Errorf("gpt-4o cost = %v, want %v", c, want)
	}
	// cached tokens billed at cache_read price ($1.25/1M)
	c2 := cost.CostForUsage("gpt-4o", 1000, 100, 400)
	want2 := float64(400)*0.00000125 + float64(600)*0.0000025 + float64(100)*0.00001
	if c2 != want2 {
		t.Errorf("cached cost = %v, want %v", c2, want2)
	}
	// unknown model -> 0 (upstream returns 0 with a debug log)
	if c3 := cost.CostForUsage("definitely-not-a-model", 10, 10, 0); c3 != 0 {
		t.Errorf("unknown model cost = %v, want 0", c3)
	}
	// provider-prefixed name falls back to bare key
	if c4 := cost.CostForUsage("azure/gpt-4o", 1000, 0, 0); c4 != float64(1000)*0.0000025 {
		t.Errorf("azure prefix fallback cost = %v", c4)
	}
}

func TestMaxContext(t *testing.T) {
	in, out, ok := cost.MaxContext("gpt-4o")
	if !ok || in != 128000 || out != 16384 {
		t.Errorf("MaxContext(gpt-4o) = %v,%v,%v", in, out, ok)
	}
}

func TestCustomPricingLoad(t *testing.T) {
	data := []byte(`{"my-custom-model": {"litellm_provider":"openai","mode":"chat","input_cost_per_token":0.001,"output_cost_per_token":0.002}}`)
	if err := cost.LoadCustomBytes(data); err != nil {
		t.Fatal(err)
	}
	c := cost.CostForUsage("my-custom-model", 10, 10, 0)
	if c != 10*0.001+10*0.002 {
		t.Errorf("custom model cost = %v", c)
	}
}

// Error semantics tests (ported from upstream exception mapping tests).
func TestErrorStatuses(t *testing.T) {
	cases := []struct {
		err    *errors.LiteLLMError
		status int
		typ    string
	}{
		{errors.BadRequest("bad"), 400, "invalid_request_error"},
		{errors.AuthenticationError("no"), 401, "invalid_request_error"},
		{errors.NotFoundError("x"), 404, "invalid_request_error"},
		{errors.RateLimitError("rl"), 429, "rate_limit_error"},
		{errors.TimeoutError("t"), 504, "timeout_error"},
		{errors.ServiceUnavailableError("s"), 503, "service_unavailable_error"},
		{errors.InternalError("i"), 500, "internal_error"},
		{errors.UnsupportedParamsError("logit_bias", "Anthropic"), 400, "unsupported_params_error"},
	}
	for _, tc := range cases {
		if tc.err.HTTPStatus != tc.status {
			t.Errorf("%s status = %d, want %d", tc.err.Type, tc.err.HTTPStatus, tc.status)
		}
		if tc.err.Type != tc.typ {
			t.Errorf("type = %q, want %q", tc.err.Type, tc.typ)
		}
		body := tc.err.Body()
		inner, ok := body["error"].(map[string]any)
		if !ok {
			t.Fatal("error envelope missing")
		}
		if inner["message"] == nil || inner["type"] == nil {
			t.Errorf("error envelope incomplete: %v", inner)
		}
	}
}

func TestBudgetExceededMessage(t *testing.T) {
	e := errors.BudgetExceededError(5.0, 3.0)
	if e.HTTPStatus != 429 {
		t.Errorf("budget exceeded status = %d", e.HTTPStatus)
	}
	if len(e.Message) == 0 {
		t.Error("message required")
	}
}

func TestRetryability(t *testing.T) {
	if !errors.IsRetryable(errors.RateLimitError("x")) {
		t.Error("429 must be retryable")
	}
	if !errors.IsRetryable(errors.TimeoutError("x")) {
		t.Error("504 must be retryable")
	}
	if errors.IsRetryable(errors.BadRequest("x")) {
		t.Error("400 must not be retryable")
	}
	if !errors.IsCooldownWorthy(errors.AuthenticationError("x")) {
		t.Error("401 must trigger cooldown")
	}
	if errors.IsCooldownWorthy(errors.BadRequest("x")) {
		t.Error("400 must not trigger cooldown")
	}
}

func TestParseBudgetDuration(t *testing.T) {
	d, err := utils.ParseBudgetDuration("30d")
	if err != nil || d.Hours() != 24*30 {
		t.Errorf("30d = %v err %v", d, err)
	}
	if _, err := utils.ParseBudgetDuration("1mo"); err != nil {
		t.Errorf("1mo should parse: %v", err)
	}
	if _, err := utils.ParseBudgetDuration("bogus"); err == nil {
		t.Error("bogus duration must fail")
	}
}
