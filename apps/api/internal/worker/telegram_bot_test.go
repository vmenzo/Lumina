package worker

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"lumina-imagehost/internal/imaging"
	"lumina-imagehost/internal/secretbox"
)

func TestTelegramBotSettingsRoundTrip(t *testing.T) {
	kr, err := secretbox.NewKeyring(bytes.Repeat([]byte{7}, secretbox.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	in := TelegramBotSettings{Enabled: true, BotToken: "123456:plain-bot-token", ChatIDs: "42, -10099"}
	raw, err := EncodeTelegramBotSettings(in, kr)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "plain-bot-token") {
		t.Fatalf("bot token stored in plaintext: %s", raw)
	}
	if !strings.Contains(string(raw), "42") {
		t.Fatalf("whitelist must stay plaintext: %s", raw)
	}
	out, err := DecodeTelegramBotSettings(raw, kr)
	if err != nil || out != in {
		t.Fatalf("round trip = %+v, %v", out, err)
	}

	other, _ := secretbox.NewKeyring(bytes.Repeat([]byte{8}, secretbox.KeySize))
	out, err = DecodeTelegramBotSettings(raw, other)
	if !errors.Is(err, ErrTelegramBotCredentials) || out.BotToken != "" || !out.Enabled || out.ChatIDs != "42, -10099" {
		t.Fatalf("wrong key = %+v, %v", out, err)
	}
	if _, err := DecodeTelegramBotSettings([]byte(`{"bot_token":"plain-token"}`), kr); !errors.Is(err, ErrTelegramBotCredentials) {
		t.Fatalf("plaintext token must be rejected, got %v", err)
	}
	if out, err := DecodeTelegramBotSettings([]byte(`{"enabled":true,"chat_ids":"1"}`), nil); err != nil || !out.Enabled || out.ChatIDs != "1" {
		t.Fatalf("record without token = %+v, %v", out, err)
	}
}

func TestParseTelegramChatIDs(t *testing.T) {
	cases := []struct {
		in   string
		want []int64
	}{
		{"", nil},
		{"42", []int64{42}},
		{"42, -10099, 7", []int64{42, -10099, 7}},
		{" 42 , abc , , 7x ", []int64{42}},
		{"0", []int64{0}},
	}
	for _, tc := range cases {
		got := parseTelegramChatIDs(tc.in)
		if len(got) != len(tc.want) {
			t.Fatalf("parse %q = %v, want %v", tc.in, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("parse %q = %v, want %v", tc.in, got, tc.want)
			}
		}
	}
}

func TestTelegramBotSettingsAllows(t *testing.T) {
	s := TelegramBotSettings{ChatIDs: "42, -10099"}
	if !s.Allows(42) || !s.Allows(-10099) {
		t.Fatalf("whitelisted id rejected: %+v", s)
	}
	if s.Allows(43) {
		t.Fatalf("non-whitelisted id allowed: %+v", s)
	}
	if (TelegramBotSettings{}).Allows(42) {
		t.Fatalf("empty whitelist must allow nobody")
	}
}

func TestDetectTelegramImageMime(t *testing.T) {
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}
	png := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0, 0, 0, 0}
	webp := []byte{'R', 'I', 'F', 'F', 0, 0, 0, 0, 'W', 'E', 'B', 'P', 0, 0}
	gif := []byte{'G', 'I', 'F', '8', '9', 'a', 0, 0, 0, 0}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	text := []byte("hello, this is plain text, not an image at all")
	cases := []struct {
		name     string
		data     []byte
		filename string
		want     string
	}{
		{"jpeg", jpeg, "photo.jpg", "image/jpeg"},
		{"png", png, "x.png", "image/png"},
		{"webp", webp, "x.webp", "image/webp"},
		{"gif", gif, "x.gif", "image/gif"},
		{"svg", svg, "x.svg", "image/svg+xml"},
		{"svg wrong ext", svg, "x.png", ""},
		{"text", text, "x.txt", ""},
		{"text as jpg", text, "x.jpg", ""},
	}
	for _, tc := range cases {
		if got := detectTelegramImageMime(tc.data, tc.filename); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestTelegramUpdateParsing(t *testing.T) {
	var u tgUpdate
	if err := json.Unmarshal([]byte(`{"update_id":99,"message":{"message_id":1,"chat":{"id":42},"photo":[{"file_id":"a","file_unique_id":"u1","width":90,"height":90,"file_size":100},{"file_id":"b","file_unique_id":"u2","width":1280,"height":720,"file_size":200000}]}}`), &u); err != nil {
		t.Fatal(err)
	}
	if u.UpdateID != 99 || u.Message == nil || len(u.Message.Photo) != 2 {
		t.Fatalf("photo update = %+v", u)
	}
	if biggest := u.Message.Photo[len(u.Message.Photo)-1]; biggest.FileID != "b" {
		t.Fatalf("largest photo = %+v", biggest)
	}
	var d tgUpdate
	if err := json.Unmarshal([]byte(`{"update_id":100,"message":{"message_id":2,"chat":{"id":43},"document":{"file_id":"f","file_unique_id":"uf","file_name":"orig.png","mime_type":"image/png","file_size":1234}}}`), &d); err != nil {
		t.Fatal(err)
	}
	if d.Message.Document == nil || d.Message.Document.MimeType != "image/png" || d.Message.Document.FileName != "orig.png" {
		t.Fatalf("document update = %+v", d)
	}
}

func TestTelegramUploadErrorText(t *testing.T) {
	if got := telegramUploadErrorText(imaging.ErrDecodeBusy); got != "系统繁忙，请稍后再试" {
		t.Errorf("decode busy = %q", got)
	}
	if got := telegramUploadErrorText(errors.New("该图片命中违规黑名单")); got != "该图片命中违规黑名单" {
		t.Errorf("blacklist = %q", got)
	}
	if got := telegramUploadErrorText(errors.New("存储配额不足")); got != "存储配额不足" {
		t.Errorf("quota = %q", got)
	}
	if got := telegramUploadErrorText(errors.New("something unexpected")); got != "上传失败，请重试" {
		t.Errorf("unknown = %q", got)
	}
}

func TestTgSignRawURL(t *testing.T) {
	a := tgSignRawURL("secret", "abc12345", 1700000000)
	b := tgSignRawURL("secret", "abc12345", 1700000000)
	c := tgSignRawURL("other", "abc12345", 1700000000)
	if a != b || len(a) != 32 {
		t.Fatalf("signature not deterministic / wrong length: %q", a)
	}
	if a == c {
		t.Fatalf("signature ignores secret: %q", a)
	}
	for _, ch := range a {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			t.Fatalf("signature not hex: %q", a)
		}
	}
	if got := tgSignRawURL("", "abc12345", 1700000000); got != "" {
		t.Fatalf("empty secret = %q", got)
	}
}
