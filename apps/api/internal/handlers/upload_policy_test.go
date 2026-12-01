package handlers

import (
	"testing"
	"time"
)

func TestUploadExpiry(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                     string
		guest                    bool
		requested, setting, want int
		fail                     bool
	}{
		{"guest default", true, 0, 6, 6, false},
		{"guest cannot extend", true, 100, 6, 6, false},
		{"guest can shorten", true, 1, 6, 1, false},
		{"bad stored guest setting falls back", true, 0, 0, 24, false},
		{"member permanent", false, 0, 6, 0, false},
		{"member explicit expiry", false, 48, 6, 48, false},
		{"negative invalid", true, -1, 6, 0, true},
		{"overflow invalid", true, 10000000, 6, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expiry, err := calculateUploadExpiry(now, tc.guest, tc.requested, tc.setting)
			if tc.fail {
				if err == nil {
					t.Fatal("expected invalid expiry")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == 0 {
				if expiry != nil {
					t.Fatal("member permanent image got expiry")
				}
				return
			}
			if expiry == nil || !expiry.Equal(now.Add(time.Duration(tc.want)*time.Hour)) {
				t.Fatalf("wrong expiry: %v", expiry)
			}
		})
	}
}

func TestGuestExpiryDefaults(t *testing.T) {
	for _, value := range []any{nil, 0, -1, 0.5, "6", float64(0), float64(8761), float64(1.5)} {
		if got := guestExpiryHours(map[string]any{"guest_expire_hours": value}); got != 24 {
			t.Errorf("invalid value %v yielded %d", value, got)
		}
	}
	if got := guestExpiryHours(map[string]any{"guest_expire_hours": float64(6)}); got != 6 {
		t.Fatal("valid setting ignored")
	}
}
