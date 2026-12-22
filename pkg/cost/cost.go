// Package cost implements LiteLLM-compatible cost calculation. Prices are
// never hardcoded in business logic: they come from a JSON price map that can
// be extended or replaced via configuration, matching upstream behavior.
package cost

import (
        _ "embed"
        "encoding/json"
        "fmt"
        "os"
        "strings"
        "sync"
)

//go:embed model_prices.json
var defaultPricesJSON []byte

// ModelPrice holds per-model pricing (USD), using the upstream field names.
type ModelPrice struct {
        LitellmProvider         string  `json:"litellm_provider"`
        Mode                    string  `json:"mode"`
        InputCostPerToken       float64 `json:"input_cost_per_token"`
        OutputCostPerToken      float64 `json:"output_cost_per_token"`
        CacheReadInputTokenCost float64 `json:"cache_read_input_token_cost"`
        InputCostPerImage       float64 `json:"input_cost_per_image"`
        InputCostPerCharacter   float64 `json:"input_cost_per_character"`
        InputCostPerAudioSecond float64 `json:"input_cost_per_audio_per_second"`
        InputCostPerSearchQuery float64 `json:"input_cost_per_search_query"`
        MaxInputTokens          int64   `json:"max_input_tokens"`
        MaxOutputTokens         int64   `json:"max_output_tokens"`
}

var (
        mu     sync.RWMutex
        prices map[string]ModelPrice
)

func init() {
        prices = map[string]ModelPrice{}
        LoadCustomBytes(defaultPricesJSON)
}

// LoadCustomFile merges a custom price JSON file into the map (same schema as
// upstream model_prices_and_context_window.json).
func LoadCustomFile(path string) error {
        b, err := os.ReadFile(path)
        if err != nil {
                return fmt.Errorf("cost: read pricing file: %w", err)
        }
        return LoadCustomBytes(b)
}

// LoadCustomBytes merges a custom price JSON payload into the map. Keys
// starting with "_" (metadata like _comment) are skipped.
func LoadCustomBytes(b []byte) error {
        raw := map[string]json.RawMessage{}
        if err := json.Unmarshal(b, &raw); err != nil {
                return fmt.Errorf("cost: parse pricing file: %w", err)
        }
        mu.Lock()
        defer mu.Unlock()
        for k, v := range raw {
                if strings.HasPrefix(k, "_") {
                        continue
                }
                var p ModelPrice
                if err := json.Unmarshal(v, &p); err != nil {
                        return fmt.Errorf("cost: parse model %q: %w", k, err)
                }
                prices[k] = p
        }
        return nil
}

// lookup finds the price entry: exact match first, then the model name with a
// "provider/" prefix stripped (e.g. "azure/gpt-4o" -> "gpt-4o").
func lookup(model string) (ModelPrice, bool) {
        mu.RLock()
        defer mu.RUnlock()
        if p, ok := prices[model]; ok {
                return p, true
        }
        if i := strings.Index(model, "/"); i >= 0 {
                if p, ok := prices[model[i+1:]]; ok {
                        return p, true
                }
        }
        return ModelPrice{}, false
}

// Lookup returns pricing info for a model (false when unknown; cost 0 like
// upstream when the model is missing from the map).
func Lookup(model string) (ModelPrice, bool) { return lookup(model) }

// CostForUsage returns the computed cost in USD for a completed request.
// Cached tokens are billed at cache_read_input_token_cost when available.
func CostForUsage(model string, promptTokens, completionTokens, cachedTokens int) float64 {
        p, ok := lookup(model)
        if !ok {
                return 0
        }
        cached := cachedTokens
        if cached > promptTokens {
                cached = promptTokens
        }
        uncached := promptTokens - cached
        var total float64
        if cached > 0 && p.CacheReadInputTokenCost > 0 {
                total += float64(cached) * p.CacheReadInputTokenCost
                total += float64(uncached) * p.InputCostPerToken
        } else {
                total += float64(promptTokens) * p.InputCostPerToken
        }
        total += float64(completionTokens) * p.OutputCostPerToken
        if total < 0 {
                return 0
        }
        return total
}

// MaxContext returns (max_input_tokens, max_output_tokens, known).
func MaxContext(model string) (int64, int64, bool) {
        p, ok := lookup(model)
        if !ok {
                return 0, 0, false
        }
        return p.MaxInputTokens, p.MaxOutputTokens, true
}
