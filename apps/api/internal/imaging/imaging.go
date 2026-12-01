package imaging

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"sort"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	"lumina-imagehost/internal/config"
)

const MaxDecodePixels = 32_000_000

var ErrImageTooLarge = errors.New("image exceeds the 32 megapixel processing limit")

// Header is an image's dimensions and the estimated memory needed to
// decode it, read without allocating the pixel buffer.
type Header struct {
	Width  int
	Height int
	Format string
	// DecodeBytes estimates the bytes image.Decode allocates for pixels
	// (and coefficient buffers for progressive JPEG).
	DecodeBytes int64
}

// ReadHeader parses the image header and enforces MaxDecodePixels.
func ReadHeader(raw []byte) (Header, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return Header{}, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width) > MaxDecodePixels/int64(cfg.Height) {
		return Header{}, ErrImageTooLarge
	}
	bpp := int64(4) // RGBA/NRGBA; YCbCr and paletted images need less
	switch cfg.ColorModel {
	case color.RGBA64Model, color.NRGBA64Model:
		bpp = 8 // 16-bit PNG
	}
	if format == "jpeg" && isProgressiveJPEG(raw) {
		// Progressive decoding keeps an int32 coefficient per sample
		// for up to 3 components in addition to the YCbCr image.
		bpp = 16
	}
	return Header{Width: cfg.Width, Height: cfg.Height, Format: format, DecodeBytes: int64(cfg.Width) * int64(cfg.Height) * bpp}, nil
}

// Decode reserves decode memory from the process-wide limiter (header
// estimate plus extraBytes for buffers the caller derives from the image),
// then decodes. The caller must Release the returned lease once the image
// and derived buffers are no longer used. Returns ErrDecodeBusy when the
// budget stays exhausted; ErrImageTooLarge before allocating pixels.
func Decode(ctx context.Context, raw []byte, extraBytes int64) (image.Image, string, *DecodeLease, error) {
	hdr, err := ReadHeader(raw)
	if err != nil {
		return nil, "", nil, err
	}
	lease, err := AcquireDecodeMemory(ctx, hdr.DecodeBytes+extraBytes)
	if err != nil {
		return nil, "", nil, err
	}
	img, format, err := lease.Decode(raw)
	if err != nil {
		lease.Release()
		return nil, "", nil, err
	}
	return img, format, lease, nil
}

// Decode decodes raw under an existing reservation without acquiring more
// memory. The caller must have included ReadHeader(raw).DecodeBytes in the
// lease's weight.
func (le *DecodeLease) Decode(raw []byte) (image.Image, string, error) {
	if _, err := ReadHeader(raw); err != nil {
		return nil, "", err
	}
	return image.Decode(bytes.NewReader(raw))
}

// isProgressiveJPEG reports whether the first frame header is SOF2.
func isProgressiveJPEG(data []byte) bool {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return false
	}
	pos := 2
	for pos+4 <= len(data) {
		if data[pos] != 0xFF {
			return false
		}
		marker := data[pos+1]
		switch {
		case marker == 0xFF: // fill byte
			pos++
			continue
		case marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7):
			pos += 2
			continue
		case marker == 0xC2:
			return true
		case marker == 0xDA || marker == 0xD9 || (marker >= 0xC0 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC):
			return false
		}
		pos += 2 + int(binary.BigEndian.Uint16(data[pos+2:pos+4]))
	}
	return false
}

type ImageMeta struct {
	Width         int
	Height        int
	DominantColor string
	ColorPalette  []string
	ExifData      map[string]string
}

// Inspect decodes image dimensions, extracts sanitized EXIF metadata (no GPS), and computes a 5-color palette.
// Metadata is best-effort: undecodable or oversized images yield defaults
// and a nil error. The only error is ErrDecodeBusy (decode memory budget
// exhausted), which callers must surface (503 / task retry) rather than
// storing the image without metadata.
func Inspect(ctx context.Context, raw []byte) (ImageMeta, error) {
	meta := ImageMeta{
		DominantColor: "#64748b",
		ColorPalette:  []string{"#64748b", "#94a3b8", "#334155", "#cbd5e1", "#1e293b"},
		ExifData:      map[string]string{},
	}
	if len(raw) == 0 {
		return meta, nil
	}

	meta.ExifData = ParseJPEGExif(raw)

	img, _, lease, err := Decode(ctx, raw, 0)
	if errors.Is(err, ErrDecodeBusy) {
		return meta, err
	}
	if err != nil {
		return meta, nil
	}
	defer lease.Release()
	b := img.Bounds()
	meta.Width = b.Dx()
	meta.Height = b.Dy()

	type bucket struct {
		rSum, gSum, bSum uint64
		count            uint64
	}
	buckets := make(map[uint32]*bucket)
	stepX := maxInt(1, meta.Width/32)
	stepY := maxInt(1, meta.Height/32)

	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			cr, cg, cb, ca := img.At(x, y).RGBA()
			if ca < 0x8000 {
				continue
			}
			r8 := uint8(cr >> 8)
			g8 := uint8(cg >> 8)
			b8 := uint8(cb >> 8)
			key := (uint32(r8>>5) << 6) | (uint32(g8>>5) << 3) | uint32(b8>>5)
			bk, ok := buckets[key]
			if !ok {
				bk = &bucket{}
				buckets[key] = bk
			}
			bk.rSum += uint64(r8)
			bk.gSum += uint64(g8)
			bk.bSum += uint64(b8)
			bk.count++
		}
	}

	list := make([]*bucket, 0, len(buckets))
	for _, bk := range buckets {
		list = append(list, bk)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].count > list[j].count })

	if len(list) > 0 {
		palette := make([]string, 0, 5)
		for i := 0; i < len(list) && i < 5; i++ {
			bk := list[i]
			hx := fmt.Sprintf("#%02x%02x%02x", bk.rSum/bk.count, bk.gSum/bk.count, bk.bSum/bk.count)
			palette = append(palette, hx)
		}
		meta.DominantColor = palette[0]
		meta.ColorPalette = palette
	}
	return meta, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// BuildImgproxyURL generates HMAC-SHA256 signed imgproxy URLs for local or S3/R2 objects.
// It fails instead of falling back to the literal "insecure" signature:
// an unsigned imgproxy URL can be forged by anyone to bypass /raw access
// checks for private, password-protected and expiring images. Config
// validation at startup rejects missing or malformed keys, so this error
// path is defense in depth.
func BuildImgproxyURL(cfg *config.Config, engine, objectKey, processingOpts, ext string) (string, error) {
	var srcURI string
	if engine == "r2" && cfg.R2Bucket != "" {
		srcURI = fmt.Sprintf("s3://%s/%s", cfg.R2Bucket, objectKey)
	} else {
		srcURI = fmt.Sprintf("local:///%s", objectKey)
	}
	encodedSrc := base64.RawURLEncoding.EncodeToString([]byte(srcURI))
	path := fmt.Sprintf("/%s/%s.%s", processingOpts, encodedSrc, ext)

	keyBin, errK := hex.DecodeString(cfg.ImgproxyKey)
	saltBin, errS := hex.DecodeString(cfg.ImgproxySalt)
	if errK != nil || errS != nil || len(keyBin) == 0 || len(saltBin) == 0 {
		return "", errors.New("imgproxy key/salt are missing or not valid hex; refusing to sign URL")
	}
	mac := hmac.New(sha256.New, keyBin)
	mac.Write(saltBin)
	mac.Write([]byte(path))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return fmt.Sprintf("%s/img/%s%s", cfg.CDNPublicURL, sig, path), nil
}
