package imaging

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDecodeLimiterClampsWeightToBudget(t *testing.T) {
	l := NewDecodeLimiter(100, 50*time.Millisecond)
	lease, err := l.Acquire(context.Background(), 10_000)
	if err != nil {
		t.Fatalf("oversized request must run alone, got %v", err)
	}
	if lease.Bytes() != 100 {
		t.Fatalf("weight not clamped to budget: %d", lease.Bytes())
	}
	if _, err := l.Acquire(context.Background(), 1); !errors.Is(err, ErrDecodeBusy) {
		t.Fatalf("budget should be exhausted, got %v", err)
	}
	lease.Release()
	lease.Release() // idempotent: must not over-release
	a, err := l.Acquire(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Acquire(context.Background(), 1); !errors.Is(err, ErrDecodeBusy) {
		t.Fatalf("double Release over-released the semaphore: %v", err)
	}
	a.Release()

	if z, err := l.Acquire(context.Background(), 0); err != nil || z.Bytes() != 1 {
		t.Fatalf("zero weight should reserve 1 byte: %v %d", err, z.Bytes())
	}
}

func TestDecodeLimiterBlocksUntilRelease(t *testing.T) {
	l := NewDecodeLimiter(100, 0)
	first, err := l.Acquire(context.Background(), 60)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		lease, err := l.Acquire(context.Background(), 60)
		if err == nil {
			defer lease.Release()
		}
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("second acquire should block while budget is held, got %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	first.Release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter not woken after release")
	}
}

func TestDecodeLimiterContextCancelAndMaxWait(t *testing.T) {
	l := NewDecodeLimiter(10, 0)
	held, _ := l.Acquire(context.Background(), 10)
	defer held.Release()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	_, err := l.Acquire(ctx, 5)
	if !errors.Is(err, ErrDecodeBusy) || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait: want ErrDecodeBusy+Canceled, got %v", err)
	}

	// Already-cancelled context fails immediately even when capacity exists.
	free := NewDecodeLimiter(10, 0)
	if _, err := free.Acquire(ctx, 1); !errors.Is(err, ErrDecodeBusy) {
		t.Fatalf("cancelled ctx: want ErrDecodeBusy, got %v", err)
	}

	bounded := NewDecodeLimiter(10, 30*time.Millisecond)
	h2, _ := bounded.Acquire(context.Background(), 10)
	defer h2.Release()
	start := time.Now()
	_, err = bounded.Acquire(context.Background(), 1)
	if !errors.Is(err, ErrDecodeBusy) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("max wait: want ErrDecodeBusy+DeadlineExceeded, got %v", err)
	}
	if el := time.Since(start); el > 2*time.Second {
		t.Fatalf("max wait not enforced: %v", el)
	}
}

func TestDecodeLimiterConcurrentNeverExceedsBudget(t *testing.T) {
	const budget = 1000
	l := NewDecodeLimiter(budget, 0)
	var inUse, peak atomic.Int64
	var wg sync.WaitGroup
	for g := 0; g < 32; g++ {
		wg.Add(1)
		go func(seed int64) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(seed))
			for i := 0; i < 200; i++ {
				lease, err := l.Acquire(context.Background(), int64(rng.Intn(budget*2))+1)
				if err != nil {
					t.Error(err)
					return
				}
				cur := inUse.Add(lease.Bytes())
				for {
					p := peak.Load()
					if cur <= p || peak.CompareAndSwap(p, cur) {
						break
					}
				}
				if cur > budget {
					t.Errorf("in-use %d exceeds budget", cur)
				}
				inUse.Add(-lease.Bytes())
				lease.Release()
			}
		}(int64(g))
	}
	wg.Wait()
	if inUse.Load() != 0 {
		t.Fatalf("leak: %d", inUse.Load())
	}
	// Everything released: the full budget must be available again.
	if full, err := l.Acquire(context.Background(), budget); err != nil {
		t.Fatalf("budget not fully returned: %v", err)
	} else {
		full.Release()
	}
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReadHeaderEstimates(t *testing.T) {
	h, err := ReadHeader(encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 10, 20))))
	if err != nil || h.Width != 10 || h.Height != 20 || h.DecodeBytes != 10*20*4 {
		t.Fatalf("8-bit png: %+v %v", h, err)
	}
	img16 := image.NewNRGBA64(image.Rect(0, 0, 10, 20))
	img16.Set(0, 0, color.NRGBA64{R: 1, A: 0x8000})
	if h, err := ReadHeader(encodePNG(t, img16)); err != nil || h.DecodeBytes != 10*20*8 {
		t.Fatalf("16-bit png: %+v %v", h, err)
	}

	var jb bytes.Buffer
	if err := jpeg.Encode(&jb, image.NewRGBA(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
	baseline := jb.Bytes()
	if h, err := ReadHeader(baseline); err != nil || h.DecodeBytes != 16*16*4 || isProgressiveJPEG(baseline) {
		t.Fatalf("baseline jpeg: %+v %v", h, err)
	}
	prog := append([]byte(nil), baseline...)
	i := bytes.Index(prog, []byte{0xFF, 0xC0})
	if i < 0 {
		t.Fatal("no SOF0 marker")
	}
	prog[i+1] = 0xC2
	if h, err := ReadHeader(prog); err != nil || h.DecodeBytes != 16*16*16 {
		t.Fatalf("progressive jpeg should reserve coefficient buffers: %+v %v", h, err)
	}
}

func TestInspectReturnsDecodeBusy(t *testing.T) {
	prev := globalLimiter.Load()
	defer globalLimiter.Store(prev)
	l := NewDecodeLimiter(1<<20, 20*time.Millisecond)
	globalLimiter.Store(l)
	held, _ := l.Acquire(context.Background(), 1<<20)

	raw := encodePNG(t, image.NewRGBA(image.Rect(0, 0, 8, 8)))
	if _, err := Inspect(context.Background(), raw); !errors.Is(err, ErrDecodeBusy) {
		t.Fatalf("want ErrDecodeBusy, got %v", err)
	}
	held.Release()
	meta, err := Inspect(context.Background(), raw)
	if err != nil || meta.Width != 8 {
		t.Fatalf("after release: %+v %v", meta, err)
	}
	// Undecodable input stays best-effort.
	if _, err := Inspect(context.Background(), []byte("not an image")); err != nil {
		t.Fatalf("undecodable input should not error: %v", err)
	}
}
