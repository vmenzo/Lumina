package config

import (
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"lumina-imagehost/internal/secretbox"
)

// Publicly known example imgproxy key/salt pair
// (hex for "secretkey1234567890abcdef" / "secretsalt1234567890abcdef").
// Anyone can forge imgproxy URLs with these, bypassing /raw access checks.
const (
	leakedImgproxyKey  = "7365637265746b657931323334353637383930616263646566"
	leakedImgproxySalt = "73656372657473616c7431323334353637383930616263646566"
)

func validateImgproxySecret(name, value, leaked string) error {
	if value == "" {
		return fmt.Errorf("%s must be set to a random even-length hex string; run make init", name)
	}
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) < 16 {
		return fmt.Errorf("%s must be a valid hex string of at least 16 bytes (32 hex chars)", name)
	}
	if strings.EqualFold(value, leaked) {
		return fmt.Errorf("%s must not use the publicly known example value; run make init", name)
	}
	return nil
}

// Validate rejects publicly known signing keys before the API accepts requests.
func (c *Config) Validate() error {
	for name, value := range map[string]string{"JWT_SECRET": c.JWTSecret, "LOCAL_SIGN_SECRET": c.LocalSignSecret} {
		if len(value) < 32 || strings.HasPrefix(value, "dev_") || strings.HasPrefix(value, "replace_with_") {
			return fmt.Errorf("%s must contain at least 32 bytes of a custom secret; run make init", name)
		}
	}
	if c.JWTSecret == c.LocalSignSecret {
		return fmt.Errorf("JWT_SECRET and LOCAL_SIGN_SECRET must be different")
	}
	// imgproxy signs every thumbnail/transform URL; a missing or known key
	// would let anyone forge URLs that bypass /raw private/password/expiry
	// checks.
	if err := validateImgproxySecret("IMGPROXY_KEY", c.ImgproxyKey, leakedImgproxyKey); err != nil {
		return err
	}
	if err := validateImgproxySecret("IMGPROXY_SALT", c.ImgproxySalt, leakedImgproxySalt); err != nil {
		return err
	}
	if strings.EqualFold(c.ImgproxyKey, c.ImgproxySalt) {
		return fmt.Errorf("IMGPROXY_KEY and IMGPROXY_SALT must be different")
	}
	// Third-party credentials saved via the admin panel are encrypted with
	// this key; without it they can be neither written nor read back.
	if strings.TrimSpace(c.DataEncryptionKey) == "" {
		return fmt.Errorf("DATA_ENCRYPTION_KEY must be set to 32 random bytes (64 hex chars or base64); run make init")
	}
	keyring, err := secretbox.ParseKeyring(c.DataEncryptionKey, c.DataEncryptionKeysOld)
	if err != nil {
		return fmt.Errorf("DATA_ENCRYPTION_KEY / DATA_ENCRYPTION_KEYS_OLD invalid: %v (each key must be 32 bytes as 64 hex chars or base64)", err)
	}
	c.Secrets = keyring
	for name, value := range map[string]string{"APP_PUBLIC_URL": c.AppPublicURL, "CDN_PUBLIC_URL": c.CDNPublicURL} {
		u, err := url.Parse(value)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			return fmt.Errorf("%s must be an absolute http(s) origin without credentials, query or path", name)
		}
	}
	// 0 (struct literal / library use) means DefaultImageDecodeMemoryMB;
	// Load maps an explicit non-positive or non-numeric value to -1.
	if c.ImageDecodeMemoryMB < 0 || c.ImageDecodeMemoryMB > maxImageDecodeMemoryMB {
		return fmt.Errorf("IMAGE_DECODE_MEMORY_MB must be a positive number of megabytes (at most %d)", maxImageDecodeMemoryMB)
	}
	return nil
}

// DefaultImageDecodeMemoryMB is the default process-wide budget for decoded
// image pixels. A single 32 MP RGBA decode needs ~128 MB.
const DefaultImageDecodeMemoryMB = 512

const maxImageDecodeMemoryMB = 1 << 20 // 1 TiB; keeps MB<<20 far from overflow

type Config struct {
	Port                  string
	DatabaseURL           string
	RedisAddr             string
	RedisPassword         string
	AppPublicURL          string
	CDNPublicURL          string
	JWTSecret             string
	LocalSignSecret       string
	AdminUsername         string
	AdminEmail            string
	AdminPassword         string
	LocalStoragePath      string
	LocalEnabled          bool
	R2Enabled             bool
	R2AccountID           string
	R2Endpoint            string
	R2Bucket              string
	R2AccessKeyID         string
	R2SecretAccessKey     string
	R2PublicURL           string
	SmartRouteThresholdMB int64
	ImageDecodeMemoryMB   int64 // budget for concurrent in-process image decodes
	ImgproxyKey           string
	ImgproxySalt          string
	CFZoneID              string
	CFAPIToken            string
	ModerationWebhookURL  string
	ModerationSecret      string
	UploadWebhookURL      string
	UploadWebhookSecret   string
	GitHubClientID        string
	GitHubClientSecret    string
	GoogleClientID        string
	GoogleClientSecret    string
	// AI Vision (OpenAI-compatible: OpenAI, Gemini, Qwen-VL, Ollama)
	AIAPIBase string
	AIAPIKey  string
	AIModel   string
	// SMTP Mailer
	SMTPHost string
	SMTPPort int
	SMTPUser string
	SMTPPass string
	SMTPFrom string
	// DataEncryptionKey encrypts third-party credentials stored in the
	// database; DataEncryptionKeysOld (comma-separated) only decrypts.
	DataEncryptionKey     string
	DataEncryptionKeysOld string
	// Secrets is the keyring parsed from the keys above. It is set by
	// Validate (nil until then, or when the keys are invalid).
	Secrets *secretbox.Keyring
}

func Load() *Config {
	return &Config{
		Port:                  getEnv("PORT", "8080"),
		DatabaseURL:           getEnv("DATABASE_URL", "postgres://lumina:lumina@localhost:5432/lumina?sslmode=disable"),
		RedisAddr:             getEnv("REDIS_ADDR", "localhost:6379"),
		RedisPassword:         getEnv("REDIS_PASSWORD", ""),
		AppPublicURL:          strings.TrimRight(getEnv("APP_PUBLIC_URL", "http://localhost"), "/"),
		CDNPublicURL:          strings.TrimRight(getEnv("CDN_PUBLIC_URL", "http://localhost"), "/"),
		JWTSecret:             getEnv("JWT_SECRET", "dev_jwt_secret_change_me_please_32chars"),
		LocalSignSecret:       getEnv("LOCAL_SIGN_SECRET", "dev_local_sign_secret_change_me_32chars"),
		AdminUsername:         getEnv("ADMIN_USERNAME", "admin"),
		AdminEmail:            getEnv("ADMIN_EMAIL", "admin@example.com"),
		AdminPassword:         getEnv("ADMIN_PASSWORD", "ChangeMe_StrongPass123!"),
		LocalStoragePath:      getEnv("LOCAL_STORAGE_PATH", "/data/uploads"),
		LocalEnabled:          getBool("LOCAL_ENABLED", true),
		R2Enabled:             getBool("R2_ENABLED", false),
		R2AccountID:           getEnv("R2_ACCOUNT_ID", ""),
		R2Endpoint:            strings.TrimRight(getEnv("R2_ENDPOINT", ""), "/"),
		R2Bucket:              getEnv("R2_BUCKET", ""),
		R2AccessKeyID:         getEnv("R2_ACCESS_KEY_ID", ""),
		R2SecretAccessKey:     getEnv("R2_SECRET_ACCESS_KEY", ""),
		R2PublicURL:           strings.TrimRight(getEnv("R2_PUBLIC_URL", ""), "/"),
		SmartRouteThresholdMB: getInt64("SMART_ROUTE_THRESHOLD_MB", 5),
		ImageDecodeMemoryMB:   getPositiveInt64("IMAGE_DECODE_MEMORY_MB", DefaultImageDecodeMemoryMB),
		ImgproxyKey:           getEnv("IMGPROXY_KEY", ""),
		ImgproxySalt:          getEnv("IMGPROXY_SALT", ""),
		CFZoneID:              getEnv("CF_ZONE_ID", ""),
		CFAPIToken:            getEnv("CF_API_TOKEN", ""),
		ModerationWebhookURL:  getEnv("MODERATION_WEBHOOK_URL", ""),
		ModerationSecret:      getEnv("MODERATION_WEBHOOK_SECRET", ""),
		UploadWebhookURL:      getEnv("UPLOAD_WEBHOOK_URL", ""),
		UploadWebhookSecret:   getEnv("UPLOAD_WEBHOOK_SECRET", ""),
		GitHubClientID:        getEnv("GITHUB_CLIENT_ID", ""),
		GitHubClientSecret:    getEnv("GITHUB_CLIENT_SECRET", ""),
		GoogleClientID:        getEnv("GOOGLE_CLIENT_ID", ""),
		GoogleClientSecret:    getEnv("GOOGLE_CLIENT_SECRET", ""),
		AIAPIBase:             strings.TrimRight(getEnv("AI_API_BASE", "https://api.openai.com/v1"), "/"),
		AIAPIKey:              getEnv("AI_API_KEY", ""),
		AIModel:               getEnv("AI_MODEL", "gpt-4o-mini"),
		SMTPHost:              getEnv("SMTP_HOST", ""),
		SMTPPort:              int(getInt64("SMTP_PORT", 587)),
		SMTPUser:              getEnv("SMTP_USER", ""),
		SMTPPass:              getEnv("SMTP_PASS", ""),
		SMTPFrom:              getEnv("SMTP_FROM", ""),
		DataEncryptionKey:     getEnv("DATA_ENCRYPTION_KEY", ""),
		DataEncryptionKeysOld: getEnv("DATA_ENCRYPTION_KEYS_OLD", ""),
	}
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getBool(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if v == "true" || v == "1" || v == "yes" {
		return true
	}
	if v == "false" || v == "0" || v == "no" {
		return false
	}
	return fallback
}

// getPositiveInt64 returns fallback when key is unset and -1 when it is set
// to anything but a positive integer, so Validate can reject it.
func getPositiveInt64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
		return n
	}
	return -1
}

func getInt64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return n
	}
	return fallback
}
