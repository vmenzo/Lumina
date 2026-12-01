package handlers

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"lumina-imagehost/internal/imaging"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/models"
)

var (
	cjkFontOnce sync.Once
	cjkOTFont   *opentype.Font
)

func loadSystemCJKFont() *opentype.Font {
	cjkFontOnce.Do(func() {
		candidates := []string{
			"/usr/share/fonts/wenquanyi/wqy-zenhei/wqy-zenhei.ttc",
			"/usr/share/fonts/wqy-zenhei/wqy-zenhei.ttc",
			"/usr/share/fonts/noto/NotoSansCJK-Regular.ttc",
			"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
			"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
			"/usr/share/fonts/ttf-dejavu/DejaVuSans.ttf",
		}
		for _, p := range candidates {
			b, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			if col, err := opentype.ParseCollection(b); err == nil && col.NumFonts() > 0 {
				if f, err := col.Font(0); err == nil {
					cjkOTFont = f
					return
				}
			}
			if f, err := opentype.Parse(b); err == nil {
				cjkOTFont = f
				return
			}
		}
	})
	return cjkOTFont
}

// ServeWatermarkedImage renders a real server-side watermarked image (both text with CJK/rotation & image logo modes)
// at GET /raw/{code}/watermark (optional ?preset_id=123).
func (s *Server) ServeWatermarkedImage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !s.checkAccessPolicy(w, r) {
		return
	}

	code := chi.URLParam(r, "code")
	if dot := strings.IndexByte(code, '.'); dot > 0 {
		code = code[:dot]
	}

	var (
		ownerID    *int64
		engine     string
		key        string
		mimeType   string
		shaHex     string
		modStatus  string
		visibility string
		passHash   string
		expiresAt  *time.Time
	)
	err := s.Pool.QueryRow(r.Context(), `
		SELECT ua.user_id, so.storage_engine, so.object_key, so.mime_type, so.sha256,
		       so.moderation_status, ua.visibility, ua.access_password_hash, ua.expires_at
		FROM user_assets ua
		JOIN storage_objects so ON so.id = ua.object_id
		WHERE ua.short_code = $1 AND ua.deleted_at IS NULL
	`, code).Scan(&ownerID, &engine, &key, &mimeType, &shaHex, &modStatus, &visibility, &passHash, &expiresAt)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if modStatus == "blocked" {
		http.Error(w, "Image blocked", http.StatusUnavailableForLegalReasons)
		return
	}
	if modStatus != "passed" {
		// Same rule as ServeRawImage: pending images are not publicly
		// servable, owner/admin preview only — except a valid HMAC-signed
		// /raw link (the moderation webhook's fetch URL), which must be
		// allowed through or moderation deadlocks (see serve.go).
		if !s.verifyRawSignature(code, r.URL.Query().Get("exp"), r.URL.Query().Get("sig")) {
			p := middleware.PrincipalFromCtx(r.Context())
			if p == nil || (p.Role != "admin" && (ownerID == nil || *ownerID != p.UserID)) {
				http.Error(w, "Image under review", http.StatusUnavailableForLegalReasons)
				return
			}
		}
	}
	if expiresAt != nil && time.Now().After(*expiresAt) {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "Image expired", http.StatusGone)
		return
	}
	p := middleware.PrincipalFromCtx(r.Context())
	if visibility == "private" || visibility == "password" {
		allowed := s.verifyRawSignature(code, r.URL.Query().Get("exp"), r.URL.Query().Get("sig"))
		if !allowed && p != nil {
			if p.Role == "admin" || (ownerID != nil && *ownerID == p.UserID) {
				allowed = true
			}
		}
		if !allowed && visibility == "password" && passHash != "" {
			pwd := r.URL.Query().Get("password")
			if pwd == "" {
				pwd = r.Header.Get("X-Share-Password")
			}
			if pwd != "" && bcrypt.CompareHashAndPassword([]byte(passHash), []byte(pwd)) == nil {
				allowed = true
			}
		}
		if !allowed {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
	}

	// Resolve watermark preset: explicit ?preset_id (must belong to asset owner or caller) -> owner's default preset -> fallback
	var wp *models.WatermarkPreset
	if pidStr := strings.TrimSpace(r.URL.Query().Get("preset_id")); pidStr != "" {
		if pid, err := strconv.ParseInt(pidStr, 10, 64); err == nil {
			var tmp models.WatermarkPreset
			if s.Pool.QueryRow(r.Context(), `
				SELECT id, user_id, name, mode, text_content, image_url, font_size, text_color,
				       opacity, position, offset_x, offset_y, scale, angle, tiled, is_default, created_at
				FROM watermark_presets WHERE id = $1
			`, pid).Scan(
				&tmp.ID, &tmp.UserID, &tmp.Name, &tmp.Mode, &tmp.TextContent, &tmp.ImageURL, &tmp.FontSize, &tmp.TextColor,
				&tmp.Opacity, &tmp.Position, &tmp.OffsetX, &tmp.OffsetY, &tmp.Scale, &tmp.Angle, &tmp.Tiled, &tmp.IsDefault, &tmp.CreatedAt,
			) == nil {
				if (ownerID != nil && tmp.UserID == *ownerID) || (p != nil && (tmp.UserID == p.UserID || p.Role == "admin")) {
					wp = &tmp
				}
			}
		}
	}
	if wp == nil {
		wp = s.getUserDefaultWatermark(r.Context(), ownerID)
	}
	if wp == nil {
		wp = &models.WatermarkPreset{
			Mode:        "text",
			TextContent: "Lumina Gallery",
			FontSize:    24,
			TextColor:   "#FFFFFF",
			Opacity:     0.55,
			Position:    "soea",
			Scale:       0.25,
		}
	}

	drv, err := s.Router.GetDriver(engine)
	if err != nil {
		http.Error(w, "Storage unavailable", http.StatusServiceUnavailable)
		return
	}
	rc, _, _, err := drv.Get(r.Context(), key)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	rawBytes, err := io.ReadAll(io.LimitReader(rc, 48*1024*1024))
	rc.Close()
	if err != nil {
		http.Error(w, "Read source failed", http.StatusInternalServerError)
		return
	}

	serveUndecodable := func() {
		w.Header().Set("Content-Type", mimeType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if mimeType == "image/svg+xml" {
			w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
			safeCode := strings.NewReplacer(`"`, "", "\\", "", "\r", "", "\n", "", "/", "_").Replace(code)
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.svg"`, safeCode))
		}
		_, _ = w.Write(rawBytes)
	}
	hdr, err := imaging.ReadHeader(rawBytes)
	if errors.Is(err, imaging.ErrImageTooLarge) {
		http.Error(w, "图片超过 3200 万像素处理上限，请使用原图链接", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		serveUndecodable()
		return
	}

	// Fetch the logo and read its header before reserving decode memory,
	// so the whole render is covered by one reservation (no nested
	// acquires) and no budget is held during network I/O.
	imageMode := wp.Mode == "image" && strings.TrimSpace(wp.ImageURL) != ""
	var logoBytes []byte
	var logoHdr *imaging.Header
	if imageMode {
		if b, err := fetchWatermarkLogo(wp.ImageURL); err == nil {
			if h, err := imaging.ReadHeader(b); err == nil {
				logoBytes, logoHdr = b, &h
			}
		}
	}
	lease, err := imaging.AcquireDecodeMemory(r.Context(), hdr.DecodeBytes+watermarkBufferBytes(hdr, wp, imageMode, logoHdr))
	if err != nil {
		setDecodeBusyRetryAfter(w)
		http.Error(w, decodeBusyMessage, http.StatusServiceUnavailable)
		return
	}
	defer lease.Release()

	srcImg, format, err := lease.Decode(rawBytes)
	if err != nil {
		lease.Release()
		serveUndecodable()
		return
	}

	bounds := srcImg.Bounds()
	canvas := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(canvas, canvas.Bounds(), srcImg, bounds.Min, draw.Src)

	if imageMode {
		if logoBytes != nil {
			if logoImg, _, err := lease.Decode(logoBytes); err == nil {
				applyImageWatermark(canvas, logoImg, wp)
			}
		}
	} else {
		applyTextWatermark(canvas, wp)
	}

	var out bytes.Buffer
	outCT := "image/jpeg"
	if format == "png" {
		outCT = "image/png"
		_ = png.Encode(&out, canvas)
	} else {
		_ = jpeg.Encode(&out, canvas, &jpeg.Options{Quality: 88})
	}
	// Pixel buffers are dead now; don't hold decode budget while a slow
	// client downloads the (compressed) result.
	lease.Release()

	w.Header().Set("Content-Type", outCT)
	// Same rule as /raw: only passed, public/unlisted, non-expiring images
	// may be stored by shared caches; everything else keeps private, no-store.
	if modStatus == "passed" && (visibility == "public" || visibility == "unlisted") && expiresAt == nil {
		w.Header().Set("Cache-Control", "public, no-cache")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", out.Len()))
	_, _ = w.Write(out.Bytes())
}

// watermarkBufferBytes estimates the memory ServeWatermarkedImage allocates
// besides the decoded source: the RGBA canvas, the encoded output, and the
// overlay (decoded+scaled+rotated logo, or the capped text stamp buffers).
func watermarkBufferBytes(src imaging.Header, wp *models.WatermarkPreset, imageMode bool, logo *imaging.Header) int64 {
	px := int64(src.Width) * int64(src.Height)
	n := px * 4 // RGBA canvas
	if src.Format == "png" {
		n += px * 4 // worst-case PNG output
	} else {
		n += px // JPEG q88 output, generous
	}
	switch {
	case imageMode && logo != nil:
		sw, sh, rw, rh := watermarkLogoDims(src.Width, src.Height, logo.Width, logo.Height, wp)
		n += logo.DecodeBytes + int64(sw)*int64(sh)*4
		if wp.Angle%360 != 0 {
			n += int64(rw) * int64(rh) * 4
		}
	case !imageMode:
		// stamp, its rotation and its fit-to-width resize
		n += 3 * textStampMaxPixels(src.Width, src.Height) * 4
	}
	return n
}

// watermarkLogoDims returns the scaled logo size and its post-rotation
// buffer size. Both are kept within the canvas area: a very tall, narrow
// logo would otherwise need an unbounded targetW x (aspect*targetW) buffer.
func watermarkLogoDims(dw, dh, lw, lh int, wp *models.WatermarkPreset) (sw, sh, rw, rh int) {
	scale := wp.Scale
	if scale <= 0.05 || scale > 0.8 {
		scale = 0.22
	}
	sw = int(float64(dw) * scale)
	if sw < 32 {
		sw = 32
	}
	sh = int(float64(lh) * float64(sw) / math.Max(1, float64(lw)))
	if sh < 16 {
		sh = 16
	}
	rw, rh = rotatedSize(sw, sh, wp.Angle)
	maxArea := int64(dw) * int64(dh)
	if area := int64(rw) * int64(rh); area > maxArea {
		f := math.Sqrt(float64(maxArea) / float64(area))
		sw = maxIntVal(1, int(float64(sw)*f))
		sh = maxIntVal(1, int(float64(sh)*f))
		rw, rh = rotatedSize(sw, sh, wp.Angle)
	}
	return sw, sh, rw, rh
}

// maxWatermarkTextRunes bounds preset text; longer text is truncated.
const maxWatermarkTextRunes = 200

// textStampMaxPixels caps the text stamp (after rotation) to the canvas
// area, at most 4 MP; font size and text length are user-controlled.
func textStampMaxPixels(dw, dh int) int64 {
	n := int64(dw) * int64(dh)
	if n > 4<<20 {
		n = 4 << 20
	}
	if n < 1<<16 {
		n = 1 << 16
	}
	return n
}

func fetchWatermarkLogo(rawURL string) ([]byte, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || isPrivateHost(u.Hostname()) {
		return nil, fmt.Errorf("invalid watermark logo url")
	}
	client := SafeHTTPClient(8 * time.Second)
	resp, err := client.Get(u.String())
	if err != nil || resp.StatusCode >= 400 {
		if resp != nil {
			resp.Body.Close()
		}
		return nil, fmt.Errorf("fetch logo failed")
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
}

// rotatedSize returns the bounding box of a w x h image rotated by angleDeg.
func rotatedSize(w, h, angleDeg int) (int, int) {
	if angleDeg%360 == 0 {
		return w, h
	}
	rad := float64(angleDeg) * math.Pi / 180.0
	cosA, sinA := math.Abs(math.Cos(rad)), math.Abs(math.Sin(rad))
	nw := int(math.Ceil(float64(w)*cosA + float64(h)*sinA))
	nh := int(math.Ceil(float64(w)*sinA + float64(h)*cosA))
	return maxIntVal(1, nw), maxIntVal(1, nh)
}

// rotateRGBA rotates an RGBA image around its center by angleDeg degrees.
func rotateRGBA(src *image.RGBA, angleDeg int) *image.RGBA {
	if angleDeg%360 == 0 {
		return src
	}
	rad := float64(angleDeg) * math.Pi / 180.0
	cosA := math.Cos(rad)
	sinA := math.Sin(rad)
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	nw, nh := rotatedSize(sw, sh, angleDeg)
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	cx, cy := float64(sw)/2.0, float64(sh)/2.0
	ncx, ncy := float64(nw)/2.0, float64(nh)/2.0

	for y := 0; y < nh; y++ {
		dy := float64(y) - ncy
		for x := 0; x < nw; x++ {
			dx := float64(x) - ncx
			sx := int(math.Round(dx*cosA + dy*sinA + cx))
			sy := int(math.Round(-dx*sinA + dy*cosA + cy))
			if sx >= 0 && sx < sw && sy >= 0 && sy < sh {
				dst.SetRGBA(x, y, src.RGBAAt(sx, sy))
			}
		}
	}
	return dst
}

func applyImageWatermark(dst *image.RGBA, logo image.Image, wp *models.WatermarkPreset) {
	dw, dh := dst.Bounds().Dx(), dst.Bounds().Dy()
	lb := logo.Bounds()
	targetW, targetH, _, _ := watermarkLogoDims(dw, dh, lb.Dx(), lb.Dy(), wp)

	scaled := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), logo, lb, draw.Over, nil)
	if wp.Angle != 0 {
		scaled = rotateRGBA(scaled, wp.Angle)
		targetW = scaled.Bounds().Dx()
		targetH = scaled.Bounds().Dy()
	}

	opacity := wp.Opacity
	if opacity <= 0 || opacity > 1 {
		opacity = 0.5
	}
	alphaMask := image.NewUniform(color.Alpha{A: uint8(opacity * 255)})

	if wp.Tiled {
		stepX := targetW + maxIntVal(40, dw/8)
		stepY := targetH + maxIntVal(40, dh/8)
		for y := 24; y < dh; y += stepY {
			for x := 24; x < dw; x += stepX {
				r := image.Rect(x, y, x+targetW, y+targetH)
				draw.DrawMask(dst, r, scaled, image.Point{}, alphaMask, image.Point{}, draw.Over)
			}
		}
		return
	}

	x, y := computeGridPos(dw, dh, targetW, targetH, wp.Position, wp.OffsetX, wp.OffsetY)
	draw.DrawMask(dst, image.Rect(x, y, x+targetW, y+targetH), scaled, image.Point{}, alphaMask, image.Point{}, draw.Over)
}

func applyTextWatermark(dst *image.RGBA, wp *models.WatermarkPreset) {
	text := strings.TrimSpace(wp.TextContent)
	if text == "" {
		text = "Lumina Gallery"
	}
	if r := []rune(text); len(r) > maxWatermarkTextRunes {
		text = string(r[:maxWatermarkTextRunes])
	}

	fontSize := wp.FontSize
	if fontSize < 12 {
		fontSize = 24
	}
	dw, dh := dst.Bounds().Dx(), dst.Bounds().Dy()
	effectiveSize := float64(fontSize)
	if dw > 1600 {
		effectiveSize *= float64(dw) / 1400.0
	}

	rCol, gCol, bCol := parseWatermarkColor(wp.TextColor)
	opacity := wp.Opacity
	if opacity <= 0 || opacity > 1 {
		opacity = 0.55
	}
	alpha := uint8(opacity * 255)
	shadowAlpha := uint8(opacity * 150)

	// Font size and text are user-controlled: shrink the stamp so it and
	// its rotated copy stay within the area reserved for them.
	maxStampPx := textStampMaxPixels(dw, dh)
	shrinkFor := func(w, h int) float64 {
		rw, rh := rotatedSize(w, h, wp.Angle)
		if area := int64(rw) * int64(rh); area > maxStampPx {
			return 0.95 * math.Sqrt(float64(maxStampPx)/float64(area))
		}
		return 1
	}

	var stamp *image.RGBA
	if otf := loadSystemCJKFont(); otf != nil {
		var face font.Face
		var textW, ascent, descent int
		pad := 8
		for attempt := 0; attempt < 4; attempt++ {
			f, err := opentype.NewFace(otf, &opentype.FaceOptions{
				Size:    effectiveSize,
				DPI:     72,
				Hinting: font.HintingFull,
			})
			if err != nil {
				break
			}
			textW = font.MeasureString(f, text).Ceil()
			metrics := f.Metrics()
			ascent = metrics.Ascent.Ceil()
			descent = metrics.Descent.Ceil()
			if k := shrinkFor(maxIntVal(1, textW+pad*2), maxIntVal(1, ascent+descent+pad*2)); k < 1 {
				f.Close()
				effectiveSize *= k
				continue
			}
			face = f
			break
		}
		if face != nil {
			defer face.Close()
			stamp = image.NewRGBA(image.Rect(0, 0, maxIntVal(1, textW+pad*2), maxIntVal(1, ascent+descent+pad*2)))
			sd := &font.Drawer{
				Dst:  stamp,
				Src:  image.NewUniform(color.NRGBA{R: 0, G: 0, B: 0, A: shadowAlpha}),
				Face: face,
				Dot:  fixed.P(pad+2, pad+ascent+2),
			}
			sd.DrawString(text)
			d := &font.Drawer{
				Dst:  stamp,
				Src:  image.NewUniform(color.NRGBA{R: rCol, G: gCol, B: bCol, A: alpha}),
				Face: face,
				Dot:  fixed.P(pad, pad+ascent),
			}
			d.DrawString(text)
		}
	}

	if stamp == nil {
		// Fallback to basicfont scaled smoothly
		face := basicfont.Face7x13
		textW := font.MeasureString(face, text).Ceil()
		if textW <= 0 {
			textW = len([]rune(text)) * 7
		}
		small := image.NewRGBA(image.Rect(0, 0, textW+8, 18))
		sd := &font.Drawer{
			Dst:  small,
			Src:  image.NewUniform(color.NRGBA{R: 0, G: 0, B: 0, A: shadowAlpha}),
			Face: face,
			Dot:  fixed.P(5, 14),
		}
		sd.DrawString(text)
		d := &font.Drawer{
			Dst:  small,
			Src:  image.NewUniform(color.NRGBA{R: rCol, G: gCol, B: bCol, A: alpha}),
			Face: face,
			Dot:  fixed.P(4, 13),
		}
		d.DrawString(text)
		scaleFactor := effectiveSize / 13.0
		tw := maxIntVal(1, int(float64(small.Bounds().Dx())*scaleFactor))
		th := maxIntVal(1, int(float64(small.Bounds().Dy())*scaleFactor))
		if k := shrinkFor(tw, th); k < 1 {
			tw = maxIntVal(1, int(float64(tw)*k))
			th = maxIntVal(1, int(float64(th)*k))
		}
		stamp = image.NewRGBA(image.Rect(0, 0, tw, th))
		xdraw.BiLinear.Scale(stamp, stamp.Bounds(), small, small.Bounds(), draw.Over, nil)
	}

	if wp.Angle != 0 {
		stamp = rotateRGBA(stamp, wp.Angle)
	}
	tw, th := stamp.Bounds().Dx(), stamp.Bounds().Dy()
	if tw > dw-24 && dw > 48 {
		ratio := float64(dw-24) / math.Max(1, float64(tw))
		ntw := maxIntVal(1, int(float64(tw)*ratio))
		nth := maxIntVal(1, int(float64(th)*ratio))
		resized := image.NewRGBA(image.Rect(0, 0, ntw, nth))
		xdraw.BiLinear.Scale(resized, resized.Bounds(), stamp, stamp.Bounds(), draw.Over, nil)
		stamp = resized
		tw, th = ntw, nth
	}

	if wp.Tiled {
		stepX := tw + maxIntVal(60, dw/6)
		stepY := th + maxIntVal(60, dh/6)
		for y := 24; y < dh; y += stepY {
			for x := 24; x < dw; x += stepX {
				draw.Draw(dst, image.Rect(x, y, x+tw, y+th), stamp, image.Point{}, draw.Over)
			}
		}
		return
	}

	x, y := computeGridPos(dw, dh, tw, th, wp.Position, wp.OffsetX, wp.OffsetY)
	draw.Draw(dst, image.Rect(x, y, x+tw, y+th), stamp, image.Point{}, draw.Over)
}

func computeGridPos(dw, dh, w, h int, pos string, offX, offY int) (int, int) {
	margin := maxIntVal(16, dw/40)
	var x, y int
	switch pos {
	case "nowe":
		x, y = margin, margin
	case "no":
		x, y = (dw-w)/2, margin
	case "noea":
		x, y = dw-w-margin, margin
	case "we":
		x, y = margin, (dh-h)/2
	case "ce":
		x, y = (dw-w)/2, (dh-h)/2
	case "ea":
		x, y = dw-w-margin, (dh-h)/2
	case "sowe":
		x, y = margin, dh-h-margin
	case "so":
		x, y = (dw-w)/2, dh-h-margin
	default: // "soea"
		x, y = dw-w-margin, dh-h-margin
	}
	return x + offX, y + offY
}

func parseWatermarkColor(hex string) (uint8, uint8, uint8) {
	hex = strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(hex) != 6 {
		return 255, 255, 255
	}
	r, _ := strconv.ParseUint(hex[0:2], 16, 8)
	g, _ := strconv.ParseUint(hex[2:4], 16, 8)
	b, _ := strconv.ParseUint(hex[4:6], 16, 8)
	return uint8(r), uint8(g), uint8(b)
}

func maxIntVal(a, b int) int {
	if a > b {
		return a
	}
	return b
}
