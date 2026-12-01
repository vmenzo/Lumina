package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func TestRateLimitUnavailableFailsClosed(t *testing.T) {
	auth := &Authenticator{}
	called := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
	rr := httptest.NewRecorder()
	auth.RateLimit("auth", 10, time.Minute)(next).ServeHTTP(rr, httptest.NewRequest("POST", "/", nil))
	if rr.Code != http.StatusServiceUnavailable || called || rr.Header().Get("Retry-After") == "" {
		t.Fatal("missing Redis bypassed the rate limit")
	}
}

func TestRateLimitConcurrentWindowAndMissingTTL(t *testing.T) {
	addr := os.Getenv("LUMINA_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("LUMINA_TEST_REDIS_ADDR is not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	defer client.Close()
	ctx := context.Background()
	key := "test:rate:" + uuid.NewString()
	defer client.Del(ctx, key)
	// A key without a TTL (e.g. set by hand) must still get one.
	if err := client.Set(ctx, key, 1, 0).Err(); err != nil {
		t.Fatal(err)
	}
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := CheckRateLimit(ctx, client, key, 10, time.Minute)
			if err != nil {
				t.Error(err)
				return
			}
			if result.Allowed {
				allowed.Add(1)
			}
			if result.Remaining < 0 || result.RetrySeconds < 1 || result.RetrySeconds > 60 {
				t.Errorf("invalid rate limit result: %+v", result)
			}
		}()
	}
	wg.Wait()
	if allowed.Load() != 9 {
		t.Fatalf("concurrent limit accepted %d requests, want 9", allowed.Load())
	}
	if ttl := client.PTTL(ctx, key).Val(); ttl <= 0 || ttl > time.Minute {
		t.Fatalf("TTL-less key has invalid TTL: %v", ttl)
	}
}
