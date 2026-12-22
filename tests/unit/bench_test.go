package unit

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jymchng/litellm-go/internal/auth"
	"github.com/jymchng/litellm-go/internal/cache"
	"github.com/jymchng/litellm-go/internal/config"
	"github.com/jymchng/litellm-go/internal/database"
	"github.com/jymchng/litellm-go/internal/ratelimit"
	"github.com/jymchng/litellm-go/internal/router"
	"github.com/jymchng/litellm-go/pkg/cost"
	"github.com/jymchng/litellm-go/pkg/types"
)

// BenchmarkRouterSelect measures deployment selection under the default
// weighted (simple-shuffle) strategy with 5 deployments.
func BenchmarkRouterSelect(b *testing.B) {
	var entries []config.ModelListEntry
	for i := 0; i < 5; i++ {
		entries = append(entries, deployment(b, "gpt-4o", "openai/gpt-4o"))
	}
	cfg := testConfig(b, entries, "simple-shuffle")
	r, _ := router.New(cfg, ratelimit.NewMemoryLimiter())
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = r.Select(ctx, "gpt-4o", "chat")
	}
}

// BenchmarkAuthenticateMasterKey measures master-key authentication.
func BenchmarkAuthenticateMasterKey(b *testing.B) {
	a := auth.NewAuthenticator("sk-master-benchmark", database.NewMemoryStore())
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = a.Authenticate(ctx, "sk-master-benchmark")
	}
}

// BenchmarkAuthenticateVirtualKey measures the cached virtual-key path.
func BenchmarkAuthenticateVirtualKey(b *testing.B) {
	store := database.NewMemoryStore()
	a := auth.NewAuthenticator("sk-master-benchmark", store)
	plaintext, hash := auth.GenerateKey()
	_ = store.CreateKey(context.Background(), &database.Key{Token: hash})
	_, _ = a.Authenticate(context.Background(), plaintext) // populate cache
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = a.Authenticate(ctx, plaintext)
	}
}

// BenchmarkCacheKeyBuild measures cache-key construction.
func BenchmarkCacheKeyBuild(b *testing.B) {
	req := &types.ChatCompletionRequest{
		Model:    "gpt-4o",
		Messages: []types.Message{{Role: "user", Content: "benchmark prompt with some length to it"}},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = cache.BuildCacheKey("gpt-4o", req, "")
	}
}

// BenchmarkCacheOps measures memory cache get/set.
func BenchmarkCacheOps(b *testing.B) {
	c := cache.NewMemoryCache(10000)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.Set(ctx, "k", []byte("payload"), time.Minute)
		_, _ = c.Get(ctx, "k")
	}
}

// BenchmarkCostCalc measures cost computation.
func BenchmarkCostCalc(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = cost.CostForUsage("gpt-4o", 1500, 500, 200)
	}
}

// BenchmarkChunkMarshal measures SSE chunk serialization.
func BenchmarkChunkMarshal(b *testing.B) {
	fr := "stop"
	chunk := &types.ChatCompletionChunk{
		ID: "chatcmpl-bench", Object: "chat.completion.chunk", Created: 1700000000, Model: "gpt-4o",
		Choices: []types.ChunkChoice{{Index: 0, Delta: types.Message{Content: "hello world"}, FinishReason: &fr}},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = json.Marshal(chunk)
	}
}
