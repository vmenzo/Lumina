package middleware

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

// Increment and expiry must be atomic; a key somehow left without a TTL gets one.
var rateLimitScript = redis.NewScript(`
local count = redis.call('INCR', KEYS[1])
local ttl = redis.call('PTTL', KEYS[1])
if ttl < 0 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
  ttl = tonumber(ARGV[1])
end
return {count, ttl}
`)

type RateLimitResult struct {
	Allowed      bool
	Remaining    int64
	RetrySeconds int64
}

func CheckRateLimit(ctx context.Context, client *redis.Client, key string, limit int, window time.Duration) (RateLimitResult, error) {
	if client == nil || limit < 1 || window < time.Millisecond {
		return RateLimitResult{}, errors.New("rate limiter unavailable or invalid configuration")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	values, err := rateLimitScript.Run(ctx, client, []string{key}, window.Milliseconds()).Int64Slice()
	if err != nil {
		return RateLimitResult{}, err
	}
	if len(values) != 2 || values[0] < 1 || values[1] < 0 {
		return RateLimitResult{}, errors.New("invalid rate limiter response")
	}
	remaining := max(int64(limit)-values[0], 0)
	return RateLimitResult{
		Allowed: values[0] <= int64(limit), Remaining: remaining,
		RetrySeconds: max((values[1]+999)/1000, 1),
	}, nil
}
