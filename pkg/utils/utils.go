// Package utils holds small shared helpers used across the server.
package utils

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

var envRef = regexp.MustCompile(`^os\.environ/([A-Za-z_][A-Za-z0-9_]*)$`)

// ExpandEnvString expands LiteLLM's "os.environ/VAR" syntax (and ${VAR}) using
// the process environment. Returns the original value when it is not an env
// reference. When required and the variable is missing, returns an error.
func ExpandEnvString(val string, required bool) (string, error) {
	if m := envRef.FindStringSubmatch(strings.TrimSpace(val)); m != nil {
		v, ok := os.LookupEnv(m[1])
		if !ok || v == "" {
			if required {
				return "", fmt.Errorf("environment variable %s referenced by config value %q is not set", m[1], val)
			}
			return "", nil
		}
		return v, nil
	}
	if strings.HasPrefix(val, "${") && strings.HasSuffix(val, "}") {
		name := val[2 : len(val)-1]
		if v, ok := os.LookupEnv(name); ok {
			return v, nil
		}
		if required {
			return "", fmt.Errorf("environment variable %s referenced by config value %q is not set", name, val)
		}
		return "", nil
	}
	return val, nil
}

// RandomKey generates a LiteLLM-style API key: "sk-" followed by 48 random
// url-safe base64 characters (cryptographically secure).
func RandomKey() string {
	b := make([]byte, 36)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return "sk-" + base64.RawURLEncoding.EncodeToString(b)
}

// RandomHex returns n random bytes hex-encoded.
func RandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return fmt.Sprintf("%x", b)
}

var durationRe = regexp.MustCompile(`^([0-9]+)(h|d|w|mo|s|m|y)$`)

// ParseBudgetDuration parses LiteLLM budget durations such as
// "1h", "6h", "12h", "1d", "7d", "30d", "1mo", "1y".
func ParseBudgetDuration(s string) (time.Duration, error) {
	m := durationRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, fmt.Errorf("invalid budget_duration %q: use forms like 1h, 7d, 30d, 1mo", s)
	}
	var unit time.Duration
	switch m[2] {
	case "s":
		unit = time.Second
	case "m":
		unit = time.Minute
	case "h":
		unit = time.Hour
	case "d":
		unit = 24 * time.Hour
	case "w":
		unit = 7 * 24 * time.Hour
	case "mo":
		unit = 30 * 24 * time.Hour
	case "y":
		unit = 365 * 24 * time.Hour
	}
	n := 0
	for _, c := range m[1] {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("invalid budget_duration %q", s)
		}
		n = n*10 + int(c-'0')
	}
	return time.Duration(n) * unit, nil
}

// EstimateTokens provides a lightweight token estimate (~4 chars/token) used
// only when a provider does not report usage. Provider-reported usage is
// always preferred, matching upstream behavior.
func EstimateTokens(s string) int {
	if len(s) == 0 {
		return 0
	}
	return (len(s) + 3) / 4
}

// Ptr returns a pointer to v (generic helper for optional request fields).
func Ptr[T any](v T) *T { return &v }
