package worker

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"lumina-imagehost/internal/secretbox"
)

// ErrNotificationCredentials wraps failures to decrypt the stored webhook
// credentials (wrong or missing DATA_ENCRYPTION_KEY / DATA_ENCRYPTION_KEYS_OLD).
var ErrNotificationCredentials = errors.New("notification credentials cannot be decrypted")

// NotificationSettings is the site_settings 'notifications' record. The
// webhook URL and HMAC secret are third-party credentials (chat-bot webhook
// URLs embed their access tokens), so both are stored encrypted with
// secretbox; provider and chat id are stored as plaintext.
type NotificationSettings struct {
	Provider       string `json:"provider"`
	WebhookURL     string `json:"webhook_url"`
	WebhookSecret  string `json:"webhook_secret"`
	TelegramChatID string `json:"telegram_chat_id"`
}

// DecodeNotificationSettings parses a stored record and decrypts its
// credentials. On a decryption error the plaintext fields are still returned
// (with empty credentials) alongside the error.
func DecodeNotificationSettings(raw []byte, keyring *secretbox.Keyring) (NotificationSettings, error) {
	var stored NotificationSettings
	if err := json.Unmarshal(raw, &stored); err != nil {
		return NotificationSettings{}, fmt.Errorf("decode notification settings: %w", err)
	}
	out := NotificationSettings{
		Provider:       strings.TrimSpace(stored.Provider),
		TelegramChatID: strings.TrimSpace(stored.TelegramChatID),
	}
	webhookURL, err := keyring.Decrypt(stored.WebhookURL)
	if err != nil {
		return out, fmt.Errorf("%w: webhook_url: %v", ErrNotificationCredentials, err)
	}
	secret, err := keyring.Decrypt(stored.WebhookSecret)
	if err != nil {
		return out, fmt.Errorf("%w: webhook_secret: %v", ErrNotificationCredentials, err)
	}
	out.WebhookURL = strings.TrimSpace(webhookURL)
	out.WebhookSecret = strings.TrimSpace(secret)
	return out, nil
}

// EncodeNotificationSettings returns the stored form of n with its
// credentials encrypted under the keyring's current key.
func EncodeNotificationSettings(n NotificationSettings, keyring *secretbox.Keyring) ([]byte, error) {
	var err error
	if n.WebhookURL, err = keyring.Encrypt(n.WebhookURL); err != nil {
		return nil, fmt.Errorf("encrypt notifications.webhook_url: %w", err)
	}
	if n.WebhookSecret, err = keyring.Encrypt(n.WebhookSecret); err != nil {
		return nil, fmt.Errorf("encrypt notifications.webhook_secret: %w", err)
	}
	return json.Marshal(n)
}
