package config

import (
	"strings"
	"testing"
)

func validConfig() *Config {
	return &Config{JWTSecret: strings.Repeat("a", 48), LocalSignSecret: strings.Repeat("b", 48), AppPublicURL: "https://img.example.test", CDNPublicURL: "https://cdn.example.test", ImgproxyKey: strings.Repeat("a1", 32), ImgproxySalt: strings.Repeat("b2", 32), DataEncryptionKey: strings.Repeat("c3", 32)}
}

func TestValidateConfiguration(t *testing.T) {
	if err := validConfig().Validate(); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"", "short", "dev_jwt_secret_change_me_please_32chars", "replace_with_at_least_32_random_characters_secret_key"} {
		cfg := validConfig()
		cfg.JWTSecret = secret
		if err := cfg.Validate(); err == nil {
			t.Errorf("accepted insecure signing key %q", secret)
		}
	}
	for _, origin := range []string{"/relative", "ftp://host", "https://user:pass@host", "https://host/path", "https://host?token=x", "https://host#x"} {
		cfg := validConfig()
		cfg.AppPublicURL = origin
		if err := cfg.Validate(); err == nil {
			t.Errorf("accepted invalid public origin %q", origin)
		}
	}
	cfg := validConfig()
	cfg.LocalSignSecret = cfg.JWTSecret
	if err := cfg.Validate(); err == nil {
		t.Fatal("accepted shared signing key")
	}
	// imgproxy keys: missing, malformed, too short, publicly leaked, or
	// identical key/salt must all be rejected.
	for _, tc := range []struct {
		name string
		key  string
		salt string
	}{
		{"empty key", "", validConfig().ImgproxySalt},
		{"empty salt", validConfig().ImgproxyKey, ""},
		{"non-hex key", "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz", validConfig().ImgproxySalt},
		{"odd hex key", "abc", validConfig().ImgproxySalt},
		{"short key", "aabbccdd", validConfig().ImgproxySalt},
		{"leaked example pair", "7365637265746b657931323334353637383930616263646566", "73656372657473616c7431323334353637383930616263646566"},
		{"key equals salt", strings.Repeat("a1", 32), strings.Repeat("a1", 32)},
	} {
		cfg := validConfig()
		cfg.ImgproxyKey = tc.key
		cfg.ImgproxySalt = tc.salt
		if err := cfg.Validate(); err == nil {
			t.Errorf("accepted insecure imgproxy secret (%s)", tc.name)
		}
	}
}
