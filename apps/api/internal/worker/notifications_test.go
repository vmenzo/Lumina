package worker

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"lumina-imagehost/internal/secretbox"
)

func TestNotificationSettingsRoundTrip(t *testing.T) {
	kr, err := secretbox.NewKeyring(bytes.Repeat([]byte{7}, secretbox.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	in := NotificationSettings{Provider: "telegram", WebhookURL: "https://api.telegram.org/botTOKEN/sendMessage", WebhookSecret: "hmac", TelegramChatID: "42"}
	raw, err := EncodeNotificationSettings(in, kr)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "botTOKEN") || strings.Contains(string(raw), `"hmac"`) {
		t.Fatalf("credentials stored in plaintext: %s", raw)
	}
	out, err := DecodeNotificationSettings(raw, kr)
	if err != nil || out != in {
		t.Fatalf("round trip = %+v, %v", out, err)
	}

	other, _ := secretbox.NewKeyring(bytes.Repeat([]byte{8}, secretbox.KeySize))
	out, err = DecodeNotificationSettings(raw, other)
	if !errors.Is(err, ErrNotificationCredentials) || out.WebhookURL != "" || out.Provider != "telegram" {
		t.Fatalf("wrong key = %+v, %v", out, err)
	}
	if _, err := DecodeNotificationSettings([]byte(`{"webhook_url":"https://plain.example.test"}`), kr); !errors.Is(err, ErrNotificationCredentials) {
		t.Fatalf("plaintext credentials must be rejected, got %v", err)
	}
	if out, err := DecodeNotificationSettings([]byte(`{"provider":"generic"}`), nil); err != nil || out.Provider != "generic" {
		t.Fatalf("record without credentials = %+v, %v", out, err)
	}
}
