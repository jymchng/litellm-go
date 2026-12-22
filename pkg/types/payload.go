package types

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

// ToProviderPayload serializes a typed request struct into a generic map and
// merges the arbitrary extra parameters the client sent. Providers then strip
// or translate fields they do not support.
func ToProviderPayload(req any, extras map[string]any) (map[string]any, error) {
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	for k, v := range extras {
		if v == nil {
			continue
		}
		m[k] = v
	}
	return m, nil
}

// CanonicalJSON produces a deterministic serialization (sorted map keys) so
// cache keys and hash comparisons are stable.
func CanonicalJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	var generic any
	if err := json.Unmarshal(b, &generic); err != nil {
		return string(b), nil
	}
	normalized := normalize(generic)
	out, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func normalize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make(map[string]any, len(t))
		for _, k := range keys {
			out[k] = normalize(t[k])
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = normalize(e)
		}
		return out
	default:
		return v
	}
}

// SHA256Hex returns the hex-encoded sha256 digest of s.
func SHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// FirstStringContent extracts the string content of a message, joining text
// parts when the content is a multimodal array. Used for cache keys,
// guardrails and token estimation.
func FirstStringContent(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var out string
		for _, p := range c {
			if m, ok := p.(map[string]any); ok {
				if t, ok := m["text"].(string); ok {
					out += t
				}
			}
		}
		return out
	case nil:
		return ""
	default:
		b, _ := json.Marshal(c)
		return string(b)
	}
}
