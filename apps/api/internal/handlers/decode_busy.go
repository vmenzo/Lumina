package handlers

import (
	"errors"
	"net/http"
	"strconv"

	"lumina-imagehost/internal/imaging"
)

const decodeBusyMessage = "图片处理繁忙，请稍后重试"

// isDecodeBusy reports whether err means the process-wide image decode
// memory budget was exhausted; such requests get 503 + Retry-After.
func isDecodeBusy(err error) bool {
	return errors.Is(err, imaging.ErrDecodeBusy)
}

func setDecodeBusyRetryAfter(w http.ResponseWriter) {
	w.Header().Set("Retry-After", strconv.Itoa(imaging.DecodeBusyRetryAfterSeconds))
}

// writeDecodeBusy writes the JSON 503 used by the API's upload endpoints.
func writeDecodeBusy(w http.ResponseWriter) {
	setDecodeBusyRetryAfter(w)
	writeErr(w, http.StatusServiceUnavailable, decodeBusyMessage)
}
