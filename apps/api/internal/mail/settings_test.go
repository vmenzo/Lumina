package mail

import (
	"encoding/json"
	"lumina-imagehost/internal/config"
	"strings"
	"testing"
)

func TestSettingsSecretLifecycle(t *testing.T) {
	settings := DefaultSettings(&config.Config{SMTPHost: "smtp.example.test", SMTPPort: 587, SMTPUser: "sender@example.test", SMTPPass: "private-password"})
	if !settings.Enabled || settings.Encryption != "auto" {
		t.Fatal("environment defaults not applied")
	}
	for _, body := range []string{`{}`, `{"password":""}`} {
		var update SettingsUpdate
		if err := json.Unmarshal([]byte(body), &update); err != nil {
			t.Fatal(err)
		}
		updated, err := settings.Apply(update)
		if err != nil || updated.Password != settings.Password {
			t.Fatalf("password should be retained: %v", err)
		}
	}
	newPassword := " space-preserved "
	replaced, err := settings.Apply(SettingsUpdate{Password: &newPassword})
	if err != nil || replaced.Password != newPassword {
		t.Fatal("password whitespace must be preserved")
	}
	cleared, err := settings.Apply(SettingsUpdate{ClearPassword: true})
	if err != nil || cleared.Password != "" {
		t.Fatalf("clear failed: %v", err)
	}
	raw, _ := json.Marshal(cleared)
	reloaded := settings
	_ = json.Unmarshal(raw, &reloaded)
	if reloaded.Password != "" {
		t.Fatal("cleared password restored from environment")
	}
	public, _ := json.Marshal(settings.Public())
	if strings.Contains(string(public), settings.Password) || !settings.Public().PasswordSet {
		t.Fatal("public configuration exposed password")
	}
}

func TestSettingsValidation(t *testing.T) {
	valid := Settings{Enabled: true, Host: "smtp.example.test", Port: 587, Encryption: "starttls", Username: "sender@example.test"}
	cases := []string{
		`{"port":0}`, `{"port":65536}`, `{"host":"smtp://mail.example.test"}`,
		`{"host":"mail.example.test:587"}`, `{"host":"mail.example.test/path"}`,
		`{"host":""}`, `{"encryption":"unknown"}`, `{"encryption":"none"}`,
		`{"from":"attacker@example.test\r\nBcc: victim@example.test"}`, `{"from":"not-an-email"}`,
		`{"password":"secret\r\nother"}`, `{"username":"not-an-email"}`,
	}
	for _, body := range cases {
		var update SettingsUpdate
		_ = json.Unmarshal([]byte(body), &update)
		if _, err := valid.Apply(update); err == nil {
			t.Errorf("accepted invalid settings: %s", body)
		}
	}
	host := "::1"
	if _, err := valid.Apply(SettingsUpdate{Host: &host}); err != nil {
		t.Fatalf("IPv6 should be supported: %v", err)
	}
	for _, address := range []string{"a@b.test,c@d.test", "Name <a@b.test>", "a@b.test\r\nBcc: c@d.test", "bad"} {
		if ValidateAddress(address) == nil {
			t.Errorf("accepted invalid mailbox %q", address)
		}
	}
	relay := Settings{Enabled: true, Host: "relay", Port: 2525, Encryption: "none", From: "sender@example.test"}
	if _, err := relay.Apply(SettingsUpdate{}); err != nil {
		t.Fatal(err)
	}
}
