// Package ratelimit implements the per-(IP, email) login rate limit
// described in ADR 0004 and the contract's /v1/auth/login endpoint.
// Backed by Redis; the algorithm is a simple INCR + EXPIRE.
package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Limiter is the rate-limit port.
type Limiter interface {
	Allow(ctx context.Context, ip, email string) (allowed bool, retryAfter time.Duration, err error)
}

// RedisLimiter is the standard implementation.
type RedisLimiter struct {
	Client redis.Cmdable
	Max    int
	Window time.Duration
	Key    string
}

// New returns a Redis-backed limiter.
func New(client redis.Cmdable, max int, window time.Duration) *RedisLimiter {
	return &RedisLimiter{
		Client: client,
		Max:    max,
		Window: window,
		Key:    "ratelimit:login",
	}
}

// Allow checks and consumes one attempt.
func (r *RedisLimiter) Allow(ctx context.Context, ip, email string) (bool, time.Duration, error) {
	if r.Client == nil {
		return true, 0, nil
	}
	key := fmt.Sprintf("%s:%s:%s", r.Key, ip, email)
	n, err := r.Client.Incr(ctx, key).Result()
	if err != nil {
		return false, 0, fmt.Errorf("redis incr: %w", err)
	}
	if n == 1 {
		if err := r.Client.Expire(ctx, key, r.Window).Err(); err != nil {
			return false, 0, fmt.Errorf("redis expire: %w", err)
		}
	}
	if n > int64(r.Max) {
		ttl, err := r.Client.TTL(ctx, key).Result()
		if err != nil || ttl < 0 {
			ttl = r.Window
		}
		return false, ttl, nil
	}
	return true, 0, nil
}

// NoopLimiter is the fallback used when Redis is unavailable in dev.
// It returns allowed=true unconditionally. The /readyz probe will
// report Redis as "down" so callers know the limiter is degraded.
type NoopLimiter struct{}

// Allow implements Limiter.
func (NoopLimiter) Allow(ctx context.Context, ip, email string) (bool, time.Duration, error) {
	return true, 0, nil
}

// ErrUnavailable is returned when the limiter cannot reach its store.
var ErrUnavailable = errors.New("rate limiter unavailable")
