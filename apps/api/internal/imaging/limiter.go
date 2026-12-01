package imaging

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"golang.org/x/sync/semaphore"

	"lumina-imagehost/internal/config"
)

// ErrDecodeBusy means the process-wide decode memory budget stayed exhausted
// for longer than the caller could wait. HTTP handlers map it to 503 with
// Retry-After; worker tasks return it so asynq retries.
var ErrDecodeBusy = errors.New("image processing is busy, please retry shortly")

const (
	// DefaultDecodeMaxWait bounds how long a request queues for decode
	// memory, so bursts fail fast instead of piling up goroutines.
	DefaultDecodeMaxWait = 15 * time.Second
	// DecodeBusyRetryAfterSeconds is the Retry-After hint sent with 503s.
	DecodeBusyRetryAfterSeconds = 5
)

// DecodeLimiter is a weighted semaphore over estimated pixel-buffer bytes.
// Waiters are served FIFO, so a large request is not starved by small ones.
type DecodeLimiter struct {
	sem     *semaphore.Weighted
	budget  int64
	maxWait time.Duration
}

// NewDecodeLimiter creates a limiter with the given byte budget. maxWait <= 0
// waits until ctx is done.
func NewDecodeLimiter(budgetBytes int64, maxWait time.Duration) *DecodeLimiter {
	if budgetBytes < 1 {
		budgetBytes = 1
	}
	return &DecodeLimiter{sem: semaphore.NewWeighted(budgetBytes), budget: budgetBytes, maxWait: maxWait}
}

// Budget returns the limiter's total byte budget.
func (l *DecodeLimiter) Budget() int64 { return l.budget }

// Acquire reserves n bytes, waiting until they are available, ctx is done or
// the limiter's max wait elapses (the latter two return ErrDecodeBusy, also
// wrapping ctx's error). n is clamped to [1, budget] so a single legal image
// larger than the budget can still run, alone.
func (l *DecodeLimiter) Acquire(ctx context.Context, n int64) (*DecodeLease, error) {
	if n < 1 {
		n = 1
	}
	if n > l.budget {
		n = l.budget
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDecodeBusy, err)
	}
	if !l.sem.TryAcquire(n) {
		waitCtx := ctx
		if l.maxWait > 0 {
			var cancel context.CancelFunc
			waitCtx, cancel = context.WithTimeout(ctx, l.maxWait)
			defer cancel()
		}
		if err := l.sem.Acquire(waitCtx, n); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrDecodeBusy, err)
		}
	}
	return &DecodeLease{limiter: l, n: n}, nil
}

// DecodeLease is a reservation of decode memory. Hold it for as long as the
// decoded pixels (and any derived canvases) are alive, then Release it.
type DecodeLease struct {
	limiter  *DecodeLimiter
	n        int64
	released atomic.Bool
}

// Release returns the reservation. Safe to call more than once and on nil.
func (le *DecodeLease) Release() {
	if le == nil || !le.released.CompareAndSwap(false, true) {
		return
	}
	le.limiter.sem.Release(le.n)
}

// Bytes returns the reserved (clamped) weight.
func (le *DecodeLease) Bytes() int64 {
	if le == nil {
		return 0
	}
	return le.n
}

var globalLimiter atomic.Pointer[DecodeLimiter]

// InitDecodeLimiter installs the process-wide limiter with a budget of
// memoryMB megabytes. Call it once at startup; until then (tests, library
// callers) a limiter with config.DefaultImageDecodeMemoryMB is used.
func InitDecodeLimiter(memoryMB int64) {
	if memoryMB <= 0 {
		memoryMB = config.DefaultImageDecodeMemoryMB
	}
	globalLimiter.Store(NewDecodeLimiter(memoryMB<<20, DefaultDecodeMaxWait))
}

func decodeLimiter() *DecodeLimiter {
	if l := globalLimiter.Load(); l != nil {
		return l
	}
	globalLimiter.CompareAndSwap(nil, NewDecodeLimiter(int64(config.DefaultImageDecodeMemoryMB)<<20, DefaultDecodeMaxWait))
	return globalLimiter.Load()
}

// AcquireDecodeMemory reserves n bytes from the process-wide limiter.
func AcquireDecodeMemory(ctx context.Context, n int64) (*DecodeLease, error) {
	return decodeLimiter().Acquire(ctx, n)
}
