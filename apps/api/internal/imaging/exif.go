package imaging

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

// StripJPEGMetadata losslessly strips APP1 (EXIF/GPS/XMP) segments from a JPEG byte slice
// so GPS coordinates and sensitive camera identifiers are physically removed without re-encoding pixels.
func StripJPEGMetadata(data []byte) []byte {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return data
	}
	var out bytes.Buffer
	out.Grow(len(data))
	out.Write(data[:2]) // SOI

	pos := 2
	for pos+2 <= len(data) {
		if data[pos] != 0xFF {
			out.Write(data[pos:])
			break
		}
		// Skip fill 0xFF bytes
		for pos+1 < len(data) && data[pos+1] == 0xFF {
			pos++
		}
		if pos+2 > len(data) {
			out.Write(data[pos:])
			break
		}
		marker := data[pos+1]
		// Start of Scan (SOS) or End of Image (EOI): copy remaining stream verbatim
		if marker == 0xDA || marker == 0xD9 {
			out.Write(data[pos:])
			break
		}
		// Standalone markers without length
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			out.Write(data[pos : pos+2])
			pos += 2
			continue
		}
		if pos+4 > len(data) {
			out.Write(data[pos:])
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[pos+2 : pos+4]))
		if segLen < 2 || pos+2+segLen > len(data) {
			out.Write(data[pos:])
			break
		}
		// Strip APP1 (0xE1: EXIF/GPS/XMP) and APP13 (0xED: IPTC)
		if marker == 0xE1 || marker == 0xED {
			pos += 2 + segLen
			continue
		}
		out.Write(data[pos : pos+2+segLen])
		pos += 2 + segLen
	}
	return out.Bytes()
}

// StripMetadata losslessly removes privacy-sensitive metadata (GPS/EXIF/XMP
// and free-form text chunks) for the given image type. PNG (eXIf) and WebP
// (EXIF) can carry GPS coordinates just like JPEG.
func StripMetadata(data []byte, mimeType string) []byte {
	switch mimeType {
	case "image/jpeg":
		return StripJPEGMetadata(data)
	case "image/png":
		return StripPNGMetadata(data)
	case "image/webp":
		return StripWebPMetadata(data)
	default:
		return data
	}
}

// StripPNGMetadata removes the eXIf chunk (EXIF, may contain GPS) and all
// text chunks (tEXt/zTXt/iTXt, free-form key/value metadata that can carry
// location or identity). Chunks are copied whole with their CRCs, so the
// file stays valid; color profiles (iCCP) and timestamps (tIME) are kept.
func StripPNGMetadata(data []byte) []byte {
	const pngSig = "\x89PNG\r\n\x1a\n"
	if len(data) < 8 || string(data[:8]) != pngSig {
		return data
	}
	out := make([]byte, 0, len(data))
	out = append(out, data[:8]...)
	pos := 8
	for pos+8 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		typ := string(data[pos+4 : pos+8])
		end := pos + 8 + length + 4
		if length < 0 || end > len(data) {
			// Malformed chunk: copy the rest verbatim rather than
			// corrupting the file.
			out = append(out, data[pos:]...)
			return out
		}
		switch typ {
		case "eXIf", "tEXt", "zTXt", "iTXt":
			// dropped
		default:
			out = append(out, data[pos:end]...)
		}
		pos = end
	}
	if pos < len(data) {
		out = append(out, data[pos:]...)
	}
	return out
}

// StripWebPMetadata removes the EXIF and XMP chunks from a RIFF/WebP file
// (both can carry GPS) and clears the EXIF/XMP flags in the VP8X header,
// fixing up the RIFF size so the file stays valid.
func StripWebPMetadata(data []byte) []byte {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return data
	}
	out := make([]byte, 0, len(data))
	out = append(out, data[:12]...)
	removed := 0
	pos := 12
	for pos+8 <= len(data) {
		size := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		end := pos + 8 + size
		if size < 0 || end > len(data) {
			out = append(out, data[pos:]...)
			break
		}
		// Chunks are padded to an even size.
		paddedEnd := end
		if size%2 == 1 {
			paddedEnd++
		}
		if paddedEnd > len(data) {
			paddedEnd = len(data)
		}
		fourCC := string(data[pos : pos+4])
		switch fourCC {
		case "EXIF", "XMP ":
			removed += paddedEnd - pos
		case "VP8X":
			// Clear the EXIF (0x08) and XMP (0x04) feature flags in
			// the VP8X header so decoders don't expect the chunks.
			chunk := make([]byte, paddedEnd-pos)
			copy(chunk, data[pos:paddedEnd])
			if len(chunk) > 8 {
				chunk[8] &^= 0x08 | 0x04
			}
			out = append(out, chunk...)
		default:
			out = append(out, data[pos:paddedEnd]...)
		}
		pos = paddedEnd
	}
	if pos < len(data) {
		// Trailing bytes too short to be a chunk header: keep them.
		out = append(out, data[pos:]...)
	}
	if removed > 0 && len(out) >= 8 {
		// RIFF size field = file size - 8.
		binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	}
	return out
}

// from a JPEG APP1 EXIF header in pure Go, strictly ignoring GPS IFD tags for privacy.
func ParseJPEGExif(data []byte) map[string]string {
	res := map[string]string{}
	if len(data) < 12 || data[0] != 0xFF || data[1] != 0xD8 {
		return res
	}

	pos := 2
	for pos+4 < len(data) {
		if data[pos] != 0xFF {
			break
		}
		marker := data[pos+1]
		if marker == 0xDA || marker == 0xD9 {
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[pos+2 : pos+4]))
		if segLen < 2 || pos+2+segLen > len(data) {
			break
		}
		if marker == 0xE1 && segLen > 8 && bytes.Equal(data[pos+4:pos+10], []byte("Exif\x00\x00")) {
			parseTIFF(data[pos+10:pos+2+segLen], res)
			break
		}
		pos += 2 + segLen
	}
	return res
}

func parseTIFF(tiff []byte, out map[string]string) {
	if len(tiff) < 8 {
		return
	}
	var bo binary.ByteOrder
	if tiff[0] == 'I' && tiff[1] == 'I' {
		bo = binary.LittleEndian
	} else if tiff[0] == 'M' && tiff[1] == 'M' {
		bo = binary.BigEndian
	} else {
		return
	}
	if bo.Uint16(tiff[2:4]) != 42 {
		return
	}
	ifd0Off := int(bo.Uint32(tiff[4:8]))
	exifOff := readIFD(tiff, bo, ifd0Off, out, false)
	if exifOff > 0 {
		readIFD(tiff, bo, exifOff, out, true)
	}
}

func readIFD(tiff []byte, bo binary.ByteOrder, off int, out map[string]string, isExif bool) int {
	if off < 0 || off+2 > len(tiff) {
		return 0
	}
	count := int(bo.Uint16(tiff[off : off+2]))
	exifSubIFD := 0

	for i := 0; i < count; i++ {
		eOff := off + 2 + i*12
		if eOff+12 > len(tiff) {
			break
		}
		tag := bo.Uint16(tiff[eOff : eOff+2])
		typ := bo.Uint16(tiff[eOff+2 : eOff+4])
		cnt := int(bo.Uint32(tiff[eOff+4 : eOff+8]))
		valOff := eOff + 8

		// Strictly skip GPS IFD pointer (0x8825)
		if tag == 0x8825 {
			continue
		}
		if !isExif && tag == 0x8769 {
			exifSubIFD = int(bo.Uint32(tiff[valOff : valOff+4]))
			continue
		}

		if !isExif {
			switch tag {
			case 0x010F:
				if s := readASCII(tiff, bo, typ, cnt, valOff); s != "" {
					out["Make"] = s
				}
			case 0x0110:
				if s := readASCII(tiff, bo, typ, cnt, valOff); s != "" {
					out["Model"] = s
				}
			}
		} else {
			switch tag {
			case 0x829A:
				if num, den, ok := readRational(tiff, bo, typ, valOff); ok && den > 0 {
					if num < den && num > 0 {
						out["Exposure"] = fmt.Sprintf("1/%ds", den/num)
					} else {
						out["Exposure"] = fmt.Sprintf("%.2fs", float64(num)/float64(den))
					}
				}
			case 0x829D:
				if num, den, ok := readRational(tiff, bo, typ, valOff); ok && den > 0 {
					out["Aperture"] = fmt.Sprintf("f/%.1f", float64(num)/float64(den))
				}
			case 0x8827:
				if typ == 3 && cnt >= 1 {
					out["ISO"] = fmt.Sprintf("%d", bo.Uint16(tiff[valOff:valOff+2]))
				}
			case 0x920A:
				if num, den, ok := readRational(tiff, bo, typ, valOff); ok && den > 0 {
					out["FocalLength"] = fmt.Sprintf("%.0fmm", float64(num)/float64(den))
				}
			case 0x9003:
				if s := readASCII(tiff, bo, typ, cnt, valOff); s != "" {
					out["TakenAt"] = s
				}
			case 0xA434:
				if s := readASCII(tiff, bo, typ, cnt, valOff); s != "" {
					out["Lens"] = s
				}
			}
		}
	}
	return exifSubIFD
}

func readASCII(tiff []byte, bo binary.ByteOrder, typ uint16, cnt int, valOff int) string {
	if typ != 2 || cnt <= 0 || cnt > 256 {
		return ""
	}
	var raw []byte
	if cnt <= 4 {
		raw = tiff[valOff : valOff+cnt]
	} else {
		p := int(bo.Uint32(tiff[valOff : valOff+4]))
		if p < 0 || p+cnt > len(tiff) {
			return ""
		}
		raw = tiff[p : p+cnt]
	}
	return strings.TrimSpace(strings.TrimRight(string(raw), "\x00"))
}

func readRational(tiff []byte, bo binary.ByteOrder, typ uint16, valOff int) (uint32, uint32, bool) {
	if typ != 5 {
		return 0, 0, false
	}
	p := int(bo.Uint32(tiff[valOff : valOff+4]))
	if p < 0 || p+8 > len(tiff) {
		return 0, 0, false
	}
	return bo.Uint32(tiff[p : p+4]), bo.Uint32(tiff[p+4 : p+8]), true
}
