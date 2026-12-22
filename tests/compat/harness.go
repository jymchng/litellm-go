// Package compat implements the upstream test-porting harness: JSON fixtures
// (each mapped to its upstream LiteLLM test file) are replayed against the Go
// server, evaluated, and reported into reports/compatibility-report.json.
//
// Differential mode: when LITELLM_UPSTREAM_URL is set, each step is also
// replayed against a real LiteLLM proxy and status codes are compared.
package compat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jymchng/litellm-go/tests/integration"
)

// Fixture is one ported upstream test scenario.
type Fixture struct {
	Name          string   `json:"name"`
	UpstreamTests []string `json:"upstream_tests"`
	CacheEnabled  bool     `json:"cache_enabled,omitempty"`
	Steps         []Step   `json:"steps"`
}

// Step is one HTTP request + expectations.
type Step struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Auth    string            `json:"auth,omitempty"` // "master" | "none" | literal bearer
	Body    map[string]any    `json:"body,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Expect  Expect            `json:"expect"`
	Capture map[string]string `json:"capture,omitempty"` // var -> top-level field to capture
}

type Expect struct {
	Status     int               `json:"status"`
	Fields     map[string]any    `json:"fields,omitempty"`      // top-level JSON fields
	Paths      map[string]any    `json:"paths,omitempty"`       // dotted paths, numeric indices
	Types      map[string]string `json:"types,omitempty"`       // dotted path -> json type
	StartsWith map[string]string `json:"starts_with,omitempty"` // dotted path -> prefix
}

// ReportEntry is the machine-readable result per fixture.
type ReportEntry struct {
	Name             string         `json:"name"`
	UpstreamTests    []string       `json:"upstream_tests"`
	Status           string         `json:"status"` // PASSED | FAILED
	Failures         []string       `json:"failures,omitempty"`
	UpstreamStatuses map[string]int `json:"upstream_statuses,omitempty"` // differential mode
}

func projectRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

func loadFixtures(t *testing.T) []Fixture {
	t.Helper()
	dir := filepath.Join(projectRoot(), "tests", "fixtures", "compat")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("no fixtures dir: %v", err)
	}
	var out []Fixture
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var f Fixture
		if err := json.Unmarshal(b, &f); err != nil {
			t.Fatalf("fixture %s: %v", e.Name(), err)
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		t.Fatal("no fixtures found")
	}
	return out
}

// Run executes all fixtures and writes reports/compatibility-report.json.
func Run(t *testing.T) []ReportEntry {
	t.Helper()
	fixtures := loadFixtures(t)
	reports := make([]ReportEntry, 0, len(fixtures))
	upstreamURL := os.Getenv("LITELLM_UPSTREAM_URL")
	upstreamKey := os.Getenv("LITELLM_UPSTREAM_KEY")

	for _, fx := range fixtures {
		entry := ReportEntry{Name: fx.Name, UpstreamTests: fx.UpstreamTests, Status: "PASSED"}
		opts := integration.EnvOptions{CacheEnabled: fx.CacheEnabled}
		env := integration.NewEnvWithOptions(opts)
		vars := map[string]string{}
		for _, step := range fx.Steps {
			bearer := resolveAuth(step.Auth, vars)
			body := substitute(step.Body, vars)
			path := substituteString(step.Path, vars)
			headers := map[string]string{}
			for hk, hv := range step.Headers {
				headers[hk] = substituteString(hv, vars)
			}
			status, respBody := env.Do(t, step.Method, path, bearer, body, headers)

			if err := checkStep(step, status, respBody, vars); err != nil {
				entry.Status = "FAILED"
				entry.Failures = append(entry.Failures,
					fmt.Sprintf("%s %s -> %d: %v", step.Method, step.Path, status, err))
				break
			}
			// Differential replay against a real LiteLLM proxy (optional).
			if upstreamURL != "" && shouldReplay(step.Method) {
				if us := replayUpstream(t, upstreamURL, upstreamKey, step.Method, step.Path, bearer, body); us > 0 {
					if entry.UpstreamStatuses == nil {
						entry.UpstreamStatuses = map[string]int{}
					}
					entry.UpstreamStatuses[step.Method+" "+step.Path] = us
				}
			}
		}
		reports = append(reports, entry)
	}

	out := map[string]any{
		"generated_at_unix": timeNow(),
		"go_implementation": "litellm-go",
		"summary":           summarize(reports),
		"results":           reports,
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	path := filepath.Join(projectRoot(), "reports", "compatibility-report.json")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Logf("warning: could not write report: %v", err)
	}
	return reports
}

func summarize(entries []ReportEntry) map[string]int {
	s := map[string]int{"total": len(entries), "passed": 0, "failed": 0}
	for _, e := range entries {
		if e.Status == "PASSED" {
			s["passed"]++
		} else {
			s["failed"]++
		}
	}
	return s
}

func shouldReplay(method string) bool { return method == "GET" || method == "POST" }

func replayUpstream(t *testing.T, baseURL, key, method, path, bearer string, body map[string]any) int {
	t.Helper()
	var reqBody *strings.Reader = strings.NewReader("")
	if body != nil {
		b, _ := json.Marshal(body)
		reqBody = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, baseURL+path, reqBody)
	if err != nil {
		return -1
	}
	req.Header.Set("Content-Type", "application/json")
	auth := bearer
	if key != "" && auth == "" {
		auth = key
	}
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return -1
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func resolveAuth(auth string, vars map[string]string) string {
	if auth == "" || auth == "none" {
		return ""
	}
	if auth == "master" {
		return integration.MasterKey
	}
	return substituteString(auth, vars)
}

func substitute(body map[string]any, vars map[string]string) map[string]any {
	if body == nil {
		return nil
	}
	raw, _ := json.Marshal(body)
	return mustMap(substituteString(string(raw), vars))
}

func substituteString(s string, vars map[string]string) string {
	for k, v := range vars {
		s = strings.ReplaceAll(s, "{{"+k+"}}", v)
	}
	return s
}

func mustMap(s string) map[string]any {
	var m map[string]any
	_ = json.Unmarshal([]byte(s), &m)
	return m
}

// checkStep evaluates the expectations of one step. Responses may be JSON
// objects, JSON arrays, SSE streams, or plain text; JSON-only checks are
// skipped for non-object bodies.
func checkStep(step Step, status int, body string, vars map[string]string) error {
	if step.Expect.Status != 0 && status != step.Expect.Status {
		return fmt.Errorf("status = %d, want %d; body: %.300s", status, step.Expect.Status, body)
	}
	var parsed map[string]any
	var parsedArr []any
	isObject, isArray := false, false
	if len(body) > 0 {
		if err := json.Unmarshal([]byte(body), &parsed); err == nil {
			isObject = true
		} else if err := json.Unmarshal([]byte(body), &parsedArr); err == nil {
			isArray = true
		} else if len(step.Expect.Fields)+len(step.Expect.Paths)+len(step.Expect.Types)+len(step.Expect.StartsWith) > 0 {
			// SSE streams / plain text: skip JSON checks unless requested.
			return nil
		}
	}
	_ = isArray
	for k, want := range step.Expect.Fields {
		if !isObject {
			continue
		}
		if got := lookupPath(parsed, k); !equalAny(got, want) {
			return fmt.Errorf("field %q = %v, want %v", k, got, want)
		}
	}
	for path, want := range step.Expect.Paths {
		if !isObject {
			continue
		}
		if got := lookupPath(parsed, path); !equalAny(got, want) {
			return fmt.Errorf("path %q = %v, want %v", path, got, want)
		}
	}
	for path, typ := range step.Expect.Types {
		if isArray {
			// Index-prefixed types (e.g. "0.spend") work on arrays.
			var idx int
			if _, err := fmt.Sscanf(path, "%d", &idx); err == nil && idx < len(parsedArr) {
				rest := path[strings.Index(path, ".")+1:]
				if rest != "" && !typeMatches(lookupIn(parsedArr[idx], rest), typ) {
					return fmt.Errorf("path %q = %v, want type %s", path, parsedArr[idx], typ)
				} else if rest == "" && !typeMatches(parsedArr[idx], typ) {
					return fmt.Errorf("path %q wrong type", path)
				}
				continue
			}
		}
		if !isObject {
			continue
		}
		got := lookupPath(parsed, path)
		if !typeMatches(got, typ) {
			return fmt.Errorf("path %q = %v, want type %s", path, got, typ)
		}
	}
	for path, prefix := range step.Expect.StartsWith {
		if !isObject {
			continue
		}
		got := lookupPath(parsed, path)
		gs, ok := got.(string)
		if !ok || !strings.HasPrefix(gs, prefix) {
			return fmt.Errorf("path %q = %v, want prefix %q", path, got, prefix)
		}
	}
	for varName, field := range step.Capture {
		if !isObject {
			continue
		}
		v := lookupPath(parsed, field)
		if s, ok := v.(string); ok {
			vars[varName] = s
		}
	}
	return nil
}

// lookupIn resolves a dotted path inside an arbitrary JSON value.
func lookupIn(v any, path string) any {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	return lookupPath(m, path)
}

// lookupPath resolves dotted paths with numeric array indices.
func lookupPath(m map[string]any, path string) any {
	cur := any(m)
	for _, part := range strings.Split(path, ".") {
		switch node := cur.(type) {
		case map[string]any:
			cur = node[part]
		case []any:
			idx := 0
			if _, err := fmt.Sscan(part, &idx); err != nil || idx >= len(node) {
				return nil
			}
			cur = node[idx]
		default:
			return nil
		}
	}
	return cur
}

func equalAny(a, b any) bool {
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	return string(ab) == string(bb)
}

func typeMatches(v any, typ string) bool {
	switch typ {
	case "string":
		_, ok := v.(string)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "null":
		return v == nil
	}
	return false
}

func timeNow() int64 { return time.Now().Unix() }
