package ai

import (
	"encoding/json"
	"strings"
	"testing"

	"lumina-imagehost/internal/config"
)

func TestSettingsPreserveAndClearSecret(t *testing.T) {
	settings := DefaultSettings(&config.Config{AIAPIBase: "https://example.com/v1", AIAPIKey: "private-test-key", AIModel: "vision"})
	for _, body := range []string{`{"model":"new-model"}`, `{"api_key":""}`, `{"api_key":"   "}`} {
		var update SettingsUpdate
		if err := json.Unmarshal([]byte(body), &update); err != nil {
			t.Fatal(err)
		}
		updated, err := settings.Apply(update)
		if err != nil || updated.APIKey != settings.APIKey {
			t.Fatalf("blank/omitted key did not preserve stored secret: %v", err)
		}
	}
	cleared, err := settings.Apply(SettingsUpdate{ClearAPIKey: true})
	if err != nil || cleared.APIKey != "" || cleared.Public().APIKeySet {
		t.Fatalf("explicit clearing failed: %v", err)
	}
	raw, _ := json.Marshal(cleared)
	reloaded := settings
	if err := json.Unmarshal(raw, &reloaded); err != nil || reloaded.APIKey != "" {
		t.Fatal("saved empty key must not restore the environment key")
	}
	public, _ := json.Marshal(settings.Public())
	if strings.Contains(string(public), settings.APIKey) || !settings.Public().APIKeySet {
		t.Fatal("public configuration must indicate key presence without disclosing it")
	}
}

func TestSettingsValidation(t *testing.T) {
	base := Settings{APIBase: "https://example.com/v1", Model: "vision"}
	for _, address := range []string{"", "file:///tmp/model", "https://user:secret@example.com/v1", "https://example.com/v1?key=secret", "https://example.com/v1#secret"} {
		if _, err := base.Apply(SettingsUpdate{APIBase: &address}); err == nil {
			t.Errorf("accepted invalid address %q", address)
		}
	}
	local := "http://ollama:11434/v1/"
	enabled := true
	settings, err := base.Apply(SettingsUpdate{APIBase: &local, Enabled: &enabled})
	if err != nil || settings.APIBase != "http://ollama:11434/v1" || !settings.Enabled {
		t.Fatalf("keyless local provider not supported: %v", err)
	}
}
