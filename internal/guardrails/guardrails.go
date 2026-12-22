// Package guardrails implements LiteLLM-compatible request/response
// guardrails: keyword blocking, PII masking, and custom endpoint validation,
// applied as pre-call and post-call hooks.
package guardrails

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jymchng/litellm-go/internal/config"
	"github.com/jymchng/litellm-go/pkg/errors"
)

// Engine applies configured guardrails.
type Engine struct {
	guardrails []guardrail
	client     *http.Client
}

type guardrail struct {
	name     string
	modes    map[string]bool                                              // pre_call | post_call
	run      func(ctx context.Context, text string) (string, bool, error) // (modified, blocked, err)
	failOpen bool
}

func NewEngine(cfgs []config.Guardrail) (*Engine, error) {
	e := &Engine{client: &http.Client{Timeout: 5 * time.Second}}
	for _, c := range cfgs {
		modes := map[string]bool{}
		for _, m := range c.Modes {
			modes[strings.ToLower(m)] = true
		}
		if len(modes) == 0 {
			modes["pre_call"] = true
		}
		var run func(ctx context.Context, text string) (string, bool, error)
		switch strings.ToLower(c.Type) {
		case "keyword":
			run = keywordRunner(c.DenyKeywords)
		case "pii":
			run = piiRunner(c.PIIAction, c.PIIEntities)
		case "custom_endpoint":
			run = customEndpointRunner(e.client, c.EndpointURL)
		default:
			return nil, fmt.Errorf("guardrail %q: unsupported type %q (supported: keyword, pii, custom_endpoint)", c.GuardrailName, c.Type)
		}
		e.guardrails = append(e.guardrails, guardrail{
			name: c.GuardrailName, modes: modes, run: run, failOpen: c.FailOpen,
		})
	}
	return e, nil
}

// Enabled reports whether any guardrail is configured.
func (e *Engine) Enabled() bool { return e != nil && len(e.guardrails) > 0 }

// ApplyPreCall runs pre_call guardrails over the prompt text. It may return a
// modified prompt or an error that maps to a 400 response.
func (e *Engine) ApplyPreCall(ctx context.Context, text string) (string, error) {
	return e.apply(ctx, "pre_call", text)
}

// ApplyPostCall runs post_call guardrails over the completion text.
func (e *Engine) ApplyPostCall(ctx context.Context, text string) (string, error) {
	return e.apply(ctx, "post_call", text)
}

func (e *Engine) apply(ctx context.Context, mode, text string) (string, error) {
	if !e.Enabled() || text == "" {
		return text, nil
	}
	for _, g := range e.guardrails {
		if !g.modes[mode] {
			continue
		}
		modified, blocked, err := g.run(ctx, text)
		if err != nil {
			if g.failOpen {
				continue
			}
			return "", errors.ServiceUnavailableError("Guardrail %q failed: %v", g.name, err)
		}
		if blocked {
			return "", errors.ContentPolicyViolation("GuardrailViolationError: request rejected by guardrail %q.", g.name)
		}
		text = modified
	}
	return text, nil
}

func keywordRunner(keywords []string) func(context.Context, string) (string, bool, error) {
	lower := make([]string, 0, len(keywords))
	for _, k := range keywords {
		lower = append(lower, strings.ToLower(k))
	}
	return func(_ context.Context, text string) (string, bool, error) {
		lt := strings.ToLower(text)
		for _, k := range lower {
			if strings.Contains(lt, k) {
				return "", true, nil
			}
		}
		return text, false, nil
	}
}

var piiPatterns = map[string]*regexp.Regexp{
	"EMAIL_ADDRESS":  regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`),
	"PHONE_NUMBER":   regexp.MustCompile(`(?:\+?1[-. ]?)?\(?\d{3}\)?[-. ]?\d{3}[-. ]?\d{4}`),
	"SSN":            regexp.MustCompile(`\d{3}-\d{2}-\d{4}`),
	"CREDIT_CARD":    regexp.MustCompile(`\b(?:\d[ -]?){13,16}\b`),
	"IP_ADDRESS":     regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`),
	"AWS_ACCESS_KEY": regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
}

func piiRunner(action string, entities []string) func(context.Context, string) (string, bool, error) {
	if action == "" {
		action = "MASK"
	}
	selected := entities
	if len(selected) == 0 {
		for name := range piiPatterns {
			selected = append(selected, name)
		}
	}
	return func(_ context.Context, text string) (string, bool, error) {
		out := text
		blocked := false
		for _, entity := range selected {
			re, ok := piiPatterns[entity]
			if !ok {
				continue
			}
			if action == "BLOCK" {
				if re.MatchString(out) {
					blocked = true
				}
			} else {
				out = re.ReplaceAllString(out, "[REDACTED_"+entity+"]")
			}
		}
		return out, blocked, nil
	}
}

func customEndpointRunner(client *http.Client, endpoint string) func(context.Context, string) (string, bool, error) {
	url := os.ExpandEnv(endpoint)
	return func(ctx context.Context, text string) (string, bool, error) {
		payload, _ := json.Marshal(map[string]string{"text": text})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			return "", false, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return "", false, err
		}
		defer resp.Body.Close()
		var result struct {
			Text  string `json:"text"`
			Block bool   `json:"blocked"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			return "", false, err
		}
		if result.Block {
			return "", true, nil
		}
		return result.Text, false, nil
	}
}
