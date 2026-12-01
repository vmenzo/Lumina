package config

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestValidateDataEncryptionKey(t *testing.T) {
	cfg := validConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Secrets == nil {
		t.Fatal("Validate must populate the secrets keyring")
	}
	enc, err := cfg.Secrets.Encrypt("smtp-password")
	if err != nil || !strings.HasPrefix(enc, "enc:v1:") {
		t.Fatalf("Encrypt = %q, %v", enc, err)
	}

	oldKey := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	rotated := validConfig()
	rotated.DataEncryptionKey = base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("n", 32)))
	rotated.DataEncryptionKeysOld = oldKey + "," + validConfig().DataEncryptionKey
	if err := rotated.Validate(); err != nil {
		t.Fatalf("rotation config rejected: %v", err)
	}
	if got, err := rotated.Secrets.Decrypt(enc); err != nil || got != "smtp-password" {
		t.Fatalf("old key must still decrypt: %q, %v", got, err)
	}

	for name, tc := range map[string][2]string{
		"missing":       {"", ""},
		"blank":         {"   ", ""},
		"short hex":     {strings.Repeat("ab", 16), ""},
		"long hex":      {strings.Repeat("ab", 33), ""},
		"not encoded":   {"replace_with_random_data_encryption_key", ""},
		"short base64":  {base64.StdEncoding.EncodeToString([]byte("too short")), ""},
		"bad old key":   {validConfig().DataEncryptionKey, "nope"},
		"short old key": {validConfig().DataEncryptionKey, strings.Repeat("ab", 31)},
	} {
		cfg := validConfig()
		cfg.DataEncryptionKey, cfg.DataEncryptionKeysOld = tc[0], tc[1]
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "DATA_ENCRYPTION_KEY") {
			t.Errorf("%s: expected DATA_ENCRYPTION_KEY error, got %v", name, err)
		}
	}
}
