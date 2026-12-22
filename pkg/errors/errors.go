// Package errors implements LiteLLM/OpenAI-compatible error semantics:
// typed errors that map to HTTP status codes and the OpenAI error envelope.
package errors

import (
	"fmt"
	"net/http"
)

// ErrorType values mirror the "type" field of the OpenAI error envelope.
const (
	TypeInvalidRequest  = "invalid_request_error"
	TypeAuthentication  = "invalid_request_error"
	TypeNotFound        = "invalid_request_error"
	TypeRateLimit       = "rate_limit_error"
	TypeTimeout         = "timeout_error"
	TypeUnavailable     = "service_unavailable_error"
	TypeInternal        = "internal_error"
	TypeUnsupported     = "unsupported_params_error"
	TypeContextWindow   = "context_window_error"
	TypeBudgetExceeded  = "budget_exceeded"
	TypeContentFilter   = "content_policy_error"
	TypePermission      = "permission_denied"
	TypeModelGroupError = "model_group_error"
)

// LiteLLMError is the canonical error type; it renders as the OpenAI error
// envelope {"error": {"message", "type", "code", "param"}} which the LiteLLM
// proxy emits for both OpenAI-compatible and management endpoints.
type LiteLLMError struct {
	HTTPStatus int               `json:"-"`
	Code       string            `json:"code,omitempty"`
	Type       string            `json:"type"`
	Message    string            `json:"message"`
	Param      string            `json:"param,omitempty"`
	Headers    map[string]string `json:"-"`
}

func (e *LiteLLMError) Error() string { return e.Message }

// Body renders the OpenAI-style error envelope.
func (e *LiteLLMError) Body() map[string]any {
	inner := map[string]any{
		"message": e.Message,
		"type":    e.Type,
		"code":    e.Code,
	}
	if e.Param != "" {
		inner["param"] = e.Param
	} else {
		inner["param"] = nil
	}
	return map[string]any{"error": inner}
}

func newErr(status int, errType, code, format string, args ...any) *LiteLLMError {
	return &LiteLLMError{HTTPStatus: status, Type: errType, Code: code, Message: fmt.Sprintf(format, args...)}
}

func BadRequest(format string, args ...any) *LiteLLMError {
	return newErr(http.StatusBadRequest, TypeInvalidRequest, "400", format, args...)
}

func AuthenticationError(format string, args ...any) *LiteLLMError {
	return newErr(http.StatusUnauthorized, TypeAuthentication, "invalid_api_key", format, args...)
}

func PermissionDenied(format string, args ...any) *LiteLLMError {
	return newErr(http.StatusForbidden, TypePermission, "403", format, args...)
}

func NotFoundError(format string, args ...any) *LiteLLMError {
	return newErr(http.StatusNotFound, TypeNotFound, "404", format, args...)
}

func RateLimitError(format string, args ...any) *LiteLLMError {
	return newErr(http.StatusTooManyRequests, TypeRateLimit, "429", format, args...)
}

func BudgetExceededError(currentSpend, maxBudget float64) *LiteLLMError {
	e := newErr(http.StatusTooManyRequests, TypeBudgetExceeded, "429",
		"ExceededBudget: Budget has been exceeded. Current spend: %.6f; Max Budget: %.6f.", currentSpend, maxBudget)
	e.Headers = map[string]string{}
	return e
}

func TimeoutError(format string, args ...any) *LiteLLMError {
	return newErr(http.StatusGatewayTimeout, TypeTimeout, "504", format, args...)
}

func ServiceUnavailableError(format string, args ...any) *LiteLLMError {
	return newErr(http.StatusServiceUnavailable, TypeUnavailable, "503", format, args...)
}

func InternalError(format string, args ...any) *LiteLLMError {
	return newErr(http.StatusInternalServerError, TypeInternal, "500", format, args...)
}

func UnsupportedParamsError(param, provider string) *LiteLLMError {
	e := newErr(http.StatusBadRequest, TypeUnsupported, "400",
		"UnsupportedParamsError: %s is not supported by %s. Set drop_params=True in litellm_settings to drop this parameter, or remove it from the request.", param, provider)
	e.Param = param
	return e
}

func ContextWindowExceededError(model string, maxTokens int) *LiteLLMError {
	e := newErr(http.StatusBadRequest, TypeContextWindow, "400",
		"ContextWindowExceededError: Prompt is too long for model %s. Max input tokens: %d.", model, maxTokens)
	return e
}

func ContentPolicyViolation(format string, args ...any) *LiteLLMError {
	return newErr(http.StatusBadRequest, TypeContentFilter, "400", format, args...)
}

func ModelGroupNotFoundError(model string) *LiteLLMError {
	e := newErr(http.StatusNotFound, TypeModelGroupError, "404",
		"ModelGroupNotFoundError: model %s not found. Valid model names: check GET /v1/models or /model/info.", model)
	return e
}

// IsRetryable reports whether the error suggests retrying the request
// (used by the router retry/fallback logic).
func IsRetryable(err error) bool {
	if e, ok := err.(*LiteLLMError); ok {
		switch e.HTTPStatus {
		case http.StatusTooManyRequests, http.StatusGatewayTimeout,
			http.StatusServiceUnavailable, http.StatusInternalServerError:
			return true
		}
		return false
	}
	return false // non-typed errors (network) are treated by router separately
}

// IsCooldownWorthy reports whether a failure should immediately place the
// deployment in cooldown (mirrors LiteLLM's behavior for auth/not-found/rate
// limit failures).
func IsCooldownWorthy(err error) bool {
	e, ok := err.(*LiteLLMError)
	if !ok {
		return true
	}
	switch e.HTTPStatus {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests:
		return true
	}
	return false
}
