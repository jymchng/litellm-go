// Package redisclient adapts go-redis to the minimal interfaces used by the
// cache and ratelimit packages.
package redisclient

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// Adapter wraps a go-redis client.
type Adapter struct {
	RDB *redis.Client
}

// New builds a client from a URL like redis://[:password@]host:port/db.
func New(url string) (*Adapter, error) {
	opts, err := redis.ParseURL(url)
	if err != nil {
		return nil, err
	}
	opts.DialTimeout = 5 * time.Second
	rdb := redis.NewClient(opts)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		return nil, err
	}
	return &Adapter{RDB: rdb}, nil
}

func (a *Adapter) Close() error { return a.RDB.Close() }

func (a *Adapter) Ping(ctx context.Context) error { return a.RDB.Ping(ctx).Err() }

// cache interface

func (a *Adapter) Get(ctx context.Context, key string) (string, error) {
	return a.RDB.Get(ctx, key).Result()
}

func (a *Adapter) Set(ctx context.Context, key string, val any, ttl time.Duration) error {
	return a.RDB.Set(ctx, key, val, ttl).Err()
}

func (a *Adapter) Del(ctx context.Context, keys ...string) error {
	return a.RDB.Del(ctx, keys...).Err()
}

// ratelimit interface

func (a *Adapter) IncrBy(ctx context.Context, key string, delta int64) (int64, error) {
	return a.RDB.IncrBy(ctx, key, delta).Result()
}

func (a *Adapter) Expire(ctx context.Context, key string, ttl time.Duration) error {
	return a.RDB.Expire(ctx, key, ttl).Err()
}
