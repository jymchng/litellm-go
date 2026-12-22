package unit

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jymchng/litellm-go/internal/cache"
	"github.com/jymchng/litellm-go/internal/config"
	"github.com/jymchng/litellm-go/internal/ratelimit"
	"github.com/jymchng/litellm-go/internal/router"
	"github.com/jymchng/litellm-go/pkg/errors"
	"github.com/jymchng/litellm-go/pkg/types"
)

//nolint:dupl
func testConfig(t testing.TB, entries []config.ModelListEntry, strategy string) *config.Config {
	t.Helper()
	cfg := &config.Config{ModelList: entries}
	cfg.RouterSettings.RoutingStrategy = strategy
	cfg.Defaults()
	return cfg
}

func deployment(t testing.TB, name, model string) config.ModelListEntry {
	t.Helper()
	return config.ModelListEntry{
		ModelName: name,
		LitellmParams: config.LitellmParams{
			Model: model, APIKey: "test-key", APIBase: "http://localhost:1",
		},
	}
}

// Router strategy tests, ported from tests/router_tests semantics:
// round-robin cycles deployments; least-busy picks idle deployments;
// cooldowns exclude failed deployments; unknown models 404.
func TestRouterRoundRobin(t *testing.T) {
	cfg := testConfig(t, []config.ModelListEntry{
		deployment(t, "gpt-4o", "openai/gpt-4o"),
		deployment(t, "gpt-4o", "openai/gpt-4o-mini"),
	}, "round-robin")
	r, err := router.New(cfg, ratelimit.NewMemoryLimiter())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	d1, err := r.Select(ctx, "gpt-4o", "chat")
	if err != nil {
		t.Fatal(err)
	}
	d2, _ := r.Select(ctx, "gpt-4o", "chat")
	d3, _ := r.Select(ctx, "gpt-4o", "chat")
	// round robin: d1, d2, d1
	if d1.ID == d2.ID || d1.ID != d3.ID {
		t.Errorf("round robin order wrong: %s %s %s", d1.ID, d2.ID, d3.ID)
	}
}

func TestRouterUnknownModel(t *testing.T) {
	cfg := testConfig(t, []config.ModelListEntry{deployment(t, "gpt-4o", "openai/gpt-4o")}, "simple-shuffle")
	r, _ := router.New(cfg, ratelimit.NewMemoryLimiter())
	_, err := r.Select(context.Background(), "nope", "chat")
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected ModelGroupNotFoundError, got %v", err)
	}
}

// A rate-limited deployment is cooled down immediately (upstream behavior for
// 429 failures: retry on the next deployment, never the cooled one).
func TestRouterCooldownOnRateLimit(t *testing.T) {
	cfg := testConfig(t, []config.ModelListEntry{
		deployment(t, "gpt-4o", "openai/gpt-4o"),
		deployment(t, "gpt-4o", "openai/gpt-4o-mini"),
	}, "simple-shuffle")
	r, _ := router.New(cfg, ratelimit.NewMemoryLimiter())
	ctx := context.Background()
	first, _ := r.Select(ctx, "gpt-4o", "chat")
	r.RecordFailure(first, errors.RateLimitError("rl"), 3, 50*time.Millisecond)
	if !first.InCooldown() {
		t.Fatal("429 must trigger cooldown")
	}
	for i := 0; i < 10; i++ {
		d, err := r.Select(ctx, "gpt-4o", "chat")
		if err != nil {
			t.Fatal(err)
		}
		if d.ID == first.ID {
			t.Errorf("cooled deployment selected (iteration %d)", i)
		}
	}
	time.Sleep(60 * time.Millisecond)
	if first.InCooldown() {
		t.Error("cooldown should have expired")
	}
}

func TestRouterFallbacks(t *testing.T) {
	cfg := testConfig(t, []config.ModelListEntry{deployment(t, "gpt-4o", "openai/gpt-4o")}, "simple-shuffle")
	cfg.RouterSettings.Fallbacks = []map[string][]string{{"gpt-4o": {"gpt-3.5-turbo"}}}
	r, _ := router.New(cfg, ratelimit.NewMemoryLimiter())
	fbs := r.FallbacksFor("gpt-4o", "standard")
	if len(fbs) != 1 || fbs[0] != "gpt-3.5-turbo" {
		t.Errorf("fallbacks = %v", fbs)
	}
}

func TestLeastBusy(t *testing.T) {
	cfg := testConfig(t, []config.ModelListEntry{
		deployment(t, "gpt-4o", "openai/gpt-4o"),
		deployment(t, "gpt-4o", "openai/gpt-4o-mini"),
	}, "least-busy")
	r, _ := router.New(cfg, ratelimit.NewMemoryLimiter())
	ctx := context.Background()
	d1, _ := r.Select(ctx, "gpt-4o", "chat")
	r.TrackInFlight(d1)
	for i := 0; i < 20; i++ {
		d, err := r.Select(ctx, "gpt-4o", "chat")
		if err != nil {
			t.Fatal(err)
		}
		if d.ID == d1.ID {
			t.Fatalf("least-busy selected the busy deployment (iter %d)", i)
		}
	}
}

// Weighted distribution sanity: weight=3 deployment chosen ~3/4 of the time.
func TestWeightedDistribution(t *testing.T) {
	e1 := deployment(t, "m", "openai/m")
	e1.LitellmParams.Weight = ptrFloat64(1)
	e2 := deployment(t, "m", "openai/n")
	e2.LitellmParams.Weight = ptrFloat64(3)
	cfg := testConfig(t, []config.ModelListEntry{e1, e2}, "weighted")
	r, _ := router.New(cfg, ratelimit.NewMemoryLimiter())
	ds := r.DeploymentsFor("m")
	counts := map[string]int{}
	for i := 0; i < 2000; i++ {
		d, err := r.Select(context.Background(), "m", "chat")
		if err != nil {
			t.Fatal(err)
		}
		counts[d.ID]++
	}
	second := counts[ds[1].ID]
	if second < 1200 || second > 1800 {
		t.Errorf("weighted distribution off: %v", counts)
	}
}

func ptrFloat64(v float64) *float64 { return &v }

// ---- cache ----

func TestMemoryCacheTTL(t *testing.T) {
	c := cache.NewMemoryCache(10)
	c.Set(context.Background(), "k", []byte("v"), 20*time.Millisecond)
	if _, ok := c.Get(context.Background(), "k"); !ok {
		t.Fatal("expected hit")
	}
	time.Sleep(30 * time.Millisecond)
	if _, ok := c.Get(context.Background(), "k"); ok {
		t.Error("expected expiry")
	}
}

func TestDualCache(t *testing.T) {
	local := cache.NewMemoryCache(10)
	remote := cache.NewMemoryCache(10)
	dc := &cache.DualCache{Local: local, Redis: remote}
	dc.Set(context.Background(), "k", []byte("v"), time.Minute)
	if _, ok := local.Get(context.Background(), "k"); !ok {
		t.Error("local layer must be written")
	}
	if _, ok := remote.Get(context.Background(), "k"); !ok {
		t.Error("remote layer must be written")
	}
}

func TestCacheKeyStability(t *testing.T) {
	req := &types.ChatCompletionRequest{Model: "gpt-4o",
		Messages: []types.Message{{Role: "user", Content: "hi"}}}
	k1 := cache.BuildCacheKey("gpt-4o", req, "")
	k2 := cache.BuildCacheKey("gpt-4o", req, "")
	if k1 != k2 {
		t.Error("cache key must be stable")
	}
	req2 := &types.ChatCompletionRequest{Model: "gpt-4o",
		Messages: []types.Message{{Role: "user", Content: "different"}}}
	if cache.BuildCacheKey("gpt-4o", req2, "") == k1 {
		t.Error("different messages must produce different keys")
	}
	req3 := *req
	req3.User = "alice"
	if cache.BuildCacheKey("gpt-4o", &req3, "") == k1 {
		t.Error("user must be part of the cache key")
	}
}

// ---- rate limiting ----

func TestMemoryLimiterFixedWindow(t *testing.T) {
	l := ratelimit.NewMemoryLimiter()
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		_, allowed, _ := l.Hit(ctx, "k", 3, time.Minute)
		if !allowed {
			t.Fatalf("hit %d blocked unexpectedly", i+1)
		}
	}
	_, allowed, _ := l.Hit(ctx, "k", 3, time.Minute)
	if allowed {
		t.Error("4th hit must be blocked with limit 3")
	}
}

func TestRedisLimiterWithFake(t *testing.T) {
	fake := newFakeRedis()
	l := ratelimit.NewRedisLimiter(fake)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		_, allowed, _ := l.Hit(ctx, "k", 2, time.Minute)
		if !allowed {
			t.Fatalf("hit %d blocked", i+1)
		}
	}
	_, allowed, _ := l.Hit(ctx, "k", 2, time.Minute)
	if allowed {
		t.Error("3rd hit must be blocked")
	}
	if !fake.expired["litellm:rl:k"] {
		t.Error("expiry must be set on first hit")
	}
}

type fakeRedis struct {
	store   map[string]int64
	expired map[string]bool
}

func newFakeRedis() *fakeRedis {
	return &fakeRedis{store: map[string]int64{}, expired: map[string]bool{}}
}

func (f *fakeRedis) IncrBy(_ context.Context, key string, delta int64) (int64, error) {
	f.store[key] += delta
	return f.store[key], nil
}

func (f *fakeRedis) Expire(_ context.Context, key string, _ time.Duration) error {
	f.expired[key] = true
	return nil
}

func (f *fakeRedis) Get(_ context.Context, key string) (string, error) {
	return "", nil
}

// Model groups are listed in config order, once each, on every call.
func TestRouterModelGroupsKeepConfigOrder(t *testing.T) {
	cfg := testConfig(t, []config.ModelListEntry{
		deployment(t, "zeta", "openai/a"),
		deployment(t, "alpha", "openai/b"),
		deployment(t, "zeta", "openai/c"),
		deployment(t, "mid", "openai/d"),
		deployment(t, "beta", "openai/e"),
	}, "round-robin")
	r, err := router.New(cfg, ratelimit.NewMemoryLimiter())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if got := strings.Join(r.ModelGroups(), ","); got != "zeta,alpha,mid,beta" {
			t.Fatalf("ModelGroups() = %s, want zeta,alpha,mid,beta", got)
		}
	}
}
