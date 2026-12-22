// Package cache implements LiteLLM-compatible response caching: in-memory,
// Redis, dual (memory+redis), and a basic semantic cache.
package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"github.com/jymchng/litellm-go/pkg/types"
)

// Cache is the minimal interface the core pipeline needs.
type Cache interface {
	Get(ctx context.Context, key string) ([]byte, bool)
	Set(ctx context.Context, key string, val []byte, ttl time.Duration)
	Delete(ctx context.Context, key string)
}

// MemoryCache is a TTL + size-capped in-memory cache with LRU-ish eviction.
type MemoryCache struct {
	mu       sync.RWMutex
	items    map[string]memoryItem
	maxItems int
}

type memoryItem struct {
	val       []byte
	expiresAt time.Time
	lastUsed  time.Time
}

func NewMemoryCache(maxItems int) *MemoryCache {
	if maxItems <= 0 {
		maxItems = 10000
	}
	return &MemoryCache{items: map[string]memoryItem{}, maxItems: maxItems}
}

func (c *MemoryCache) Get(_ context.Context, key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	it, ok := c.items[key]
	if !ok {
		return nil, false
	}
	if time.Now().After(it.expiresAt) {
		delete(c.items, key)
		return nil, false
	}
	it.lastUsed = time.Now()
	c.items[key] = it
	return it.val, true
}

func (c *MemoryCache) Set(_ context.Context, key string, val []byte, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.items) >= c.maxItems {
		c.evictLocked()
	}
	c.items[key] = memoryItem{val: val, expiresAt: time.Now().Add(ttl), lastUsed: time.Now()}
}

func (c *MemoryCache) Delete(_ context.Context, key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.items, key)
}

func (c *MemoryCache) evictLocked() {
	// Evict the single least-recently-used item (cheap, adequate for LRU-ish).
	var oldestKey string
	var oldest time.Time
	first := true
	for k, it := range c.items {
		if first || it.lastUsed.Before(oldest) {
			oldest, oldestKey, first = it.lastUsed, k, false
		}
	}
	if oldestKey != "" {
		delete(c.items, oldestKey)
	}
}

// RedisCache wraps go-redis.
type RedisCache struct {
	client    redisClient
	namespace string
}

// redisClient is the subset of go-redis we use, allowing fake implementations
// in tests.
type redisClient interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key string, val any, ttl time.Duration) error
	Del(ctx context.Context, keys ...string) error
}

func NewRedisCache(c redisClient, namespace string) *RedisCache {
	if namespace == "" {
		namespace = "litellm:cache"
	}
	return &RedisCache{client: c, namespace: namespace}
}

func (c *RedisCache) k(key string) string { return c.namespace + ":" + key }

func (c *RedisCache) Get(ctx context.Context, key string) ([]byte, bool) {
	s, err := c.client.Get(ctx, c.k(key))
	if err != nil || s == "" {
		return nil, false
	}
	return []byte(s), true
}

func (c *RedisCache) Set(ctx context.Context, key string, val []byte, ttl time.Duration) {
	_ = c.client.Set(ctx, c.k(key), val, ttl)
}

func (c *RedisCache) Delete(ctx context.Context, key string) {
	_ = c.client.Del(ctx, c.k(key))
}

// DualCache is LiteLLM's default when Redis is configured: a local in-memory
// layer backed by a shared Redis layer.
type DualCache struct {
	Local Cache
	Redis Cache
}

func (c *DualCache) Get(ctx context.Context, key string) ([]byte, bool) {
	if v, ok := c.Local.Get(ctx, key); ok {
		return v, true
	}
	v, ok := c.Redis.Get(ctx, key)
	if ok && c.Local != nil {
		c.Local.Set(ctx, key, v, 5*time.Second)
	}
	return v, ok
}

func (c *DualCache) Set(ctx context.Context, key string, val []byte, ttl time.Duration) {
	if c.Local != nil {
		c.Local.Set(ctx, key, val, ttl)
	}
	if c.Redis != nil {
		c.Redis.Set(ctx, key, val, ttl)
	}
}

func (c *DualCache) Delete(ctx context.Context, key string) {
	if c.Local != nil {
		c.Local.Delete(ctx, key)
	}
	if c.Redis != nil {
		c.Redis.Delete(ctx, key)
	}
}

// BuildCacheKey computes the cache key for a chat request, mirroring
// LiteLLM's approach: a hash of the model + normalized messages + parameters
// that affect the response. `user` is included so responses are never shared
// across end users.
func BuildCacheKey(model string, req *types.ChatCompletionRequest, extra string) string {
	msgs := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		msgs = append(msgs, map[string]any{"role": m.Role, "content": m.Content})
	}
	params := map[string]any{
		"model":                 model,
		"messages":              msgs,
		"temperature":           req.Temperature,
		"top_p":                 req.TopP,
		"n":                     req.N,
		"stop":                  req.Stop,
		"max_tokens":            req.MaxTokens,
		"max_completion_tokens": req.MaxCompletionTokens,
		"frequency_penalty":     req.FrequencyPenalty,
		"presence_penalty":      req.PresencePenalty,
		"seed":                  req.Seed,
		"response_format":       req.ResponseFormat,
		"tools":                 req.Tools,
		"tool_choice":           req.ToolChoice,
		"user":                  req.User,
		"extra":                 extra,
	}
	canonical, _ := types.CanonicalJSON(params)
	sum := sha256.Sum256([]byte(canonical))
	return "chat:" + hex.EncodeToString(sum[:])
}

// NoStore reports whether the request opted out of caching via the standard
// Cache-Control header semantics LiteLLM honors.
func NoStore(cacheControl string) bool {
	return strings.Contains(strings.ToLower(cacheControl), "no-store")
}
