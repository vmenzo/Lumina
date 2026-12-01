package handlers

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeJSONBoundsAndTrailingValues(t *testing.T) {
	for _, tt := range []struct {
		body string
		ok   bool
	}{
		{`{"value":"ok"}`, true},
		{"{\"value\":\"ok\"} \n\t", true},
		{`{"value":"ok"} {"value":"other"}`, false},
		{`{"value":"ok"} garbage`, false},
		{``, false},
		{`{"value":"` + strings.Repeat("a", 2<<20) + `"}`, false},
	} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(tt.body))
		var value map[string]string
		if err := decodeJSON(r, &value); (err == nil) != tt.ok {
			t.Errorf("length %d: err=%v, want valid=%v", len(tt.body), err, tt.ok)
		}
	}
}
