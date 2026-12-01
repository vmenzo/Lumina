package handlers

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http/httptest"
	"runtime"
	"testing"

	"lumina-imagehost/internal/imaging"
	"lumina-imagehost/internal/models"
)

func TestStoreRawBytesFailsBeforeStoringWhenDecodeBusy(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // limiter acquire fails immediately with ErrDecodeBusy
	// Zero Server: any DB/storage access would panic, proving the upload
	// is rejected before anything (including un-stripped bytes) is stored.
	s := &Server{}
	_, _, err := s.storeRawBytes(ctx, nil, &models.RolePolicy{}, buf.Bytes(), "a.png", "image/png", "", nil, "public", "", nil)
	if !isDecodeBusy(err) {
		t.Fatalf("want ErrDecodeBusy, got %v", err)
	}

	rr := httptest.NewRecorder()
	writeDecodeBusy(rr)
	if rr.Code != 503 || rr.Header().Get("Retry-After") == "" {
		t.Fatalf("busy response: %d %q", rr.Code, rr.Header().Get("Retry-After"))
	}
}

func TestWatermarkLogoDimsBoundedByCanvas(t *testing.T) {
	dw, dh := 6000, 4000
	for _, angle := range []int{0, 45, 90} {
		wp := &models.WatermarkPreset{Scale: 0.8, Angle: angle}
		sw, sh, rw, rh := watermarkLogoDims(dw, dh, 1, 32000, wp) // tall, 1px-wide logo
		if int64(sw)*int64(sh) > int64(dw)*int64(dh) || int64(rw)*int64(rh) > int64(dw)*int64(dh)+int64(rw+rh) {
			t.Fatalf("angle %d: logo buffers %dx%d / %dx%d exceed canvas", angle, sw, sh, rw, rh)
		}
	}
	src := imaging.Header{Width: dw, Height: dh, Format: "jpeg", DecodeBytes: int64(dw) * int64(dh) * 4}
	logo := imaging.Header{Width: 1, Height: 32000, DecodeBytes: 32000 * 4}
	if n := watermarkBufferBytes(src, &models.WatermarkPreset{Scale: 0.8, Angle: 30}, true, &logo); n > int64(dw)*int64(dh)*16 {
		t.Fatalf("logo reservation unexpectedly large: %d", n)
	}
}

func TestTextWatermarkStampIsCapped(t *testing.T) {
	canvas := image.NewRGBA(image.Rect(0, 0, 400, 300))
	wp := &models.WatermarkPreset{Mode: "text", TextContent: string(bytes.Repeat([]byte("W"), 5000)), FontSize: 100000, Opacity: 0.5, Angle: 45}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	applyTextWatermark(canvas, wp)
	runtime.ReadMemStats(&after)
	// Reservation for text is 3 stamp buffers capped at textStampMaxPixels.
	limit := uint64(3*textStampMaxPixels(400, 300)*4) + 16<<20
	if got := after.TotalAlloc - before.TotalAlloc; got > limit {
		t.Fatalf("text stamp allocated %d bytes, want <= %d", got, limit)
	}
}
