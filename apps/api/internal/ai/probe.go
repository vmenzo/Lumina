package ai

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

// TestConnection sends a generated image through the same vision request as
// normal analysis. It never falls back to local tagging or uploads user images.
func TestConnection(ctx context.Context, settings Settings) error {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: color.RGBA{R: 240, G: 80, B: 60, A: 255}}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(32, 0, 64, 64), &image.Uniform{C: color.RGBA{R: 60, G: 100, B: 240, A: 255}}, image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return err
	}
	_, err := callOpenAIVision(ctx, settings, buf.Bytes(), "image/png")
	return err
}
