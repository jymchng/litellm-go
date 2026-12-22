package compat

import (
	"testing"
)

// TestCompatibilityHarness replays every fixture (each mapped to its upstream
// LiteLLM test files) against the Go server and fails on any mismatch.
// Results are written to reports/compatibility-report.json.
func TestCompatibilityHarness(t *testing.T) {
	reports := Run(t)
	passed, failed := 0, 0
	for _, r := range reports {
		if r.Status == "PASSED" {
			passed++
		} else {
			failed++
			t.Errorf("compat fixture %q FAILED: %v", r.Name, r.Failures)
		}
	}
	t.Logf("compatibility harness: %d passed, %d failed (report: reports/compatibility-report.json)", passed, failed)
}
