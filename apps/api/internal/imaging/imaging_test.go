package imaging

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"testing"
)

func TestDecodeRejectsHugePNGHeaderBeforeAllocation(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	binary.BigEndian.PutUint32(raw[16:20], 100000)
	binary.BigEndian.PutUint32(raw[20:24], 100000)
	binary.BigEndian.PutUint32(raw[29:33], crc32.ChecksumIEEE(raw[12:29]))
	if _, _, _, err := Decode(context.Background(), raw, 0); !errors.Is(err, ErrImageTooLarge) {
		t.Fatalf("huge image wasn't rejected before decoding pixels: %v", err)
	}
	meta, err := Inspect(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Width != 0 || meta.Height != 0 {
		t.Fatal("oversized image was fully inspected")
	}
}
