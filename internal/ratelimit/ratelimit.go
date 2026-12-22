// Package ratelimit implements LiteLLM-compatible rate limiting
// (rpm/tpm per API key, team, and deployment) with fixed-window counters
// backed by memory or Redis.
package ratelimit

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Limiter counts hits inside a fixed window and reports whether the limit is
// exceeded.
type Limiter interface {
	// Hit increments the counter by 1 for a fresh request and reports allowance.
	Hit(ctx context.Context, key string, limit int, window time.Duration) (remaining int64, allowed bool, err error)
	// IncrBy adds delta tokens to the counter (post-call tpm accounting).
	IncrBy(ctx context.Context, key string, delta int64, limit int, window time.Duration) (remaining int64, allowed bool, err error)
	// Count returns the current window count without modifying it.
	Count(ctx context.Context, key string) (int64, error)
}

// MemoryLimiter is the local fixed-window limiter (used when Redis is not
// configured; single-node correctness).
type MemoryLimiter struct {
	mu      sync.Mutex
	windows map[string]*windowEntry
}

type windowEntry struct {
	count     int64
	expiresAt time.Time
}

func NewMemoryLimiter() *MemoryLimiter {
	return &MemoryLimiter{windows: map[string]*windowEntry{}}
}

func (l *MemoryLimiter) current(now time.Time, key string, win time.Duration) *windowEntry {
	w, ok := l.windows[key]
	if !ok || now.After(w.expiresAt) {
		w = &windowEntry{count: 0, expiresAt: now.Add(win)}
		l.windows[key] = w
	}
	return w
}

func (l *MemoryLimiter) Hit(_ context.Context, key string, limit int, win time.Duration) (int64, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.current(time.Now(), key, win)
	w.count++
	allowed := limit <= 0 || w.count <= int64(limit)
	return int64(limit) - w.count, allowed, nil
}

func (l *MemoryLimiter) IncrBy(_ context.Context, key string, delta int64, limit int, win time.Duration) (int64, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.current(time.Now(), key, win)
	w.count += delta
	allowed := limit <= 0 || w.count <= int64(limit)
	return int64(limit) - w.count, allowed, nil
}

func (l *MemoryLimiter) Count(_ context.Context, key string) (int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w, ok := l.windows[key]
	if !ok || time.Now().After(w.expiresAt) {
		return 0, nil
	}
	return w.count, nil
}

// RedisLimiter implements the same semantics over INCR/EXPIRE (matching
// LiteLLM's redis fixed-window counters).
type RedisLimiter struct {
	client RedisClient
}

// RedisClient is the minimal redis command subset used by the limiter.
type RedisClient interface {
	IncrBy(ctx context.Context, key string, delta int64) (int64, error)
	Expire(ctx context.Context, key string, ttl time.Duration) error
	Get(ctx context.Context, key string) (string, error)
}

func NewRedisLimiter(c RedisClient) *RedisLimiter { return &RedisLimiter{client: c} }

func (l *RedisLimiter) Hit(ctx context.Context, key string, limit int, window time.Duration) (int64, bool, error) {
	return l.IncrBy(ctx, key, 1, limit, window)
}

func (l *RedisLimiter) IncrBy(ctx context.Context, key string, delta int64, limit int, window time.Duration) (int64, bool, error) {
	n, err := l.client.IncrBy(ctx, "litellm:rl:"+key, delta)
	if err != nil {
		return 0, true, fmt.Errorf("ratelimit: redis incr: %w", err)
	}
	if n == delta { // first hit in this window: set expiry
		if err := l.client.Expire(ctx, "litellm:rl:"+key, window); err != nil {
			return 0, true, fmt.Errorf("ratelimit: redis expire: %w", err)
		}
	}
	allowed := limit <= 0 || n <= int64(limit)
	return int64(limit) - n, allowed, nil
}

func (l *RedisLimiter) Count(ctx context.Context, key string) (int64, error) {
	s, err := l.client.Get(ctx, "litellm:rl:"+key)
	if err != nil || s == "" {
		return 0, nil
	}
	var n int64
	_, _ = fmt.Sscan(s, &n)
	return n, nil
}
