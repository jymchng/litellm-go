package providers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	litellmerr "github.com/jymchng/litellm-go/pkg/errors"
)

// HTTPClient is shared across all providers for connection reuse.
var HTTPClient = &http.Client{
	Transport: &http.Transport{
		MaxIdleConns:        200,
		MaxIdleConnsPerHost: 50,
		IdleConnTimeout:     90 * time.Second,
	},
}

// DoJSON performs a JSON request and returns the raw body + status. Non-2xx
// responses are converted into normalized LiteLLM-compatible errors.
func DoJSON(ctx context.Context, method, url string, headers map[string]string, payload any, timeout time.Duration) ([]byte, int, error) {
	body, _, _, err := doRequest(ctx, method, url, headers, payload, timeout)
	return body, 0, err
}

// DoRawJSON performs a JSON request returning (body, response-header, error).
func DoRawJSON(ctx context.Context, method, url string, headers map[string]string, payload any, timeout time.Duration) ([]byte, http.Header, error) {
	body, _, hdr, err := doRequest(ctx, method, url, headers, payload, timeout)
	return body, hdr, err
}

// doRequest is the shared HTTP core for buffered requests.
func doRequest(ctx context.Context, method, url string, headers map[string]string, payload any, timeout time.Duration) ([]byte, int, http.Header, error) {
	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, nil, litellmerr.InternalError("failed to marshal provider payload: %v", err)
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return nil, 0, nil, litellmerr.InternalError("invalid provider request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := HTTPClient
	if timeout > 0 {
		client = &http.Client{Timeout: timeout, Transport: HTTPClient.Transport}
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, nil, litellmerr.TimeoutError("Request timed out: %v", ctx.Err())
		}
		return nil, 0, nil, litellmerr.ServiceUnavailableError("Connection error calling provider: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, resp.Header, litellmerr.InternalError("failed reading provider response: %v", err)
	}
	if resp.StatusCode >= 300 {
		return body, resp.StatusCode, resp.Header, MapProviderError(resp.StatusCode, body)
	}
	return body, resp.StatusCode, resp.Header, nil
}

// OpenStream performs a JSON request and returns the raw response body for
// streaming consumption. No client-level timeout is applied (the caller uses
// ctx cancellation); non-2xx responses are converted to normalized errors.
func OpenStream(ctx context.Context, method, url string, headers map[string]string, payload any) (io.ReadCloser, error) {
	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, litellmerr.InternalError("failed to marshal provider payload: %v", err)
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return nil, litellmerr.InternalError("invalid provider request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := HTTPClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, litellmerr.TimeoutError("Request timed out: %v", ctx.Err())
		}
		return nil, litellmerr.ServiceUnavailableError("Connection error calling provider: %v", err)
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return nil, MapProviderError(resp.StatusCode, body)
	}
	return resp.Body, nil
}

// MapProviderError normalizes any provider error payload into a
// LiteLLM-compatible error, preserving the message and status.
func MapProviderError(status int, body []byte) error {
	msg, errType, code := parseErrorBody(status, body)
	e := &litellmerr.LiteLLMError{HTTPStatus: status, Message: msg, Type: errType, Code: code}
	if code == "" {
		e.Code = fmt.Sprintf("%d", status)
	}
	return e
}

func parseErrorBody(status int, body []byte) (string, string, string) {
	var openaiStyle struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    any    `json:"code"`
		} `json:"error"`
	}
	var anthropicStyle struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	var generic struct {
		Message string `json:"message"`
		Detail  any    `json:"detail"`
	}
	defaultType := map[int]string{
		400: litellmerr.TypeInvalidRequest, 401: litellmerr.TypeAuthentication,
		403: litellmerr.TypePermission, 404: litellmerr.TypeNotFound,
		429: litellmerr.TypeRateLimit, 408: litellmerr.TypeTimeout,
		500: litellmerr.TypeInternal, 502: litellmerr.TypeUnavailable,
		503: litellmerr.TypeUnavailable, 504: litellmerr.TypeTimeout,
	}[status]
	if err := json.Unmarshal(body, &openaiStyle); err == nil && openaiStyle.Error.Message != "" {
		code := ""
		switch c := openaiStyle.Error.Code.(type) {
		case string:
			code = c
		case float64:
			code = fmt.Sprintf("%.0f", c)
		}
		t := openaiStyle.Error.Type
		if t == "" {
			t = defaultType
		}
		return openaiStyle.Error.Message, t, code
	}
	if err := json.Unmarshal(body, &anthropicStyle); err == nil && anthropicStyle.Error.Message != "" {
		return anthropicStyle.Error.Message, defaultType, anthropicStyle.Error.Type
	}
	if err := json.Unmarshal(body, &generic); err == nil {
		if generic.Message != "" {
			return generic.Message, defaultType, ""
		}
		if s, ok := generic.Detail.(string); ok {
			return s, defaultType, ""
		}
	}
	if len(body) > 0 {
		return strings.TrimSpace(string(body)), defaultType, ""
	}
	return fmt.Sprintf("provider returned HTTP %d", status), defaultType, ""
}

// ReadSSE consumes an SSE stream, invoking fn for every data event. Handles
// multi-line data and "event:" lines. Returns when the stream ends, fn returns
// an error, or ctx is cancelled.
func ReadSSE(ctx context.Context, body io.ReadCloser, fn func(event string, data []byte) error) error {
	defer body.Close()
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 256*1024), 4*1024*1024)
	event := ""
	var dataLines []string
	flush := func() error {
		if len(dataLines) == 0 {
			event = ""
			return nil
		}
		data := strings.Join(dataLines, "\n")
		dataLines = nil
		ev := event
		event = ""
		return fn(ev, []byte(data))
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if !scanner.Scan() {
			break
		}
		line := scanner.Text()
		switch {
		case line == "":
			if err := flush(); err != nil {
				return err
			}
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := flush(); err != nil {
		return err
	}
	return scanner.Err()
}
