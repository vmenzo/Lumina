package handlers

import (
	"errors"
	"fmt"
	"log"

	"lumina-imagehost/internal/secretbox"
)

// errStoredSecret marks a stored credential that cannot be decrypted, which
// means DATA_ENCRYPTION_KEY / DATA_ENCRYPTION_KEYS_OLD is misconfigured.
var errStoredSecret = errors.New("stored credential cannot be decrypted")

// storedSecretMessage is shown to admins when a saved credential cannot be
// decrypted. Re-entering the credential replaces it.
const storedSecretMessage = "已保存的密钥无法解密，请检查 DATA_ENCRYPTION_KEY / DATA_ENCRYPTION_KEYS_OLD，或重新填写该密钥"

func (s *Server) secretKeyring() *secretbox.Keyring {
	if s.Cfg == nil {
		return nil
	}
	return s.Cfg.Secrets
}

// sealSecret encrypts a third-party credential before it is written to the
// database. Empty values stay empty.
func (s *Server) sealSecret(field, plaintext string) (string, error) {
	enc, err := s.secretKeyring().Encrypt(plaintext)
	if err != nil {
		log.Printf("[secrets] cannot encrypt %s: %v", field, err)
		return "", fmt.Errorf("encrypt %s: %w", field, err)
	}
	return enc, nil
}

// openSecret decrypts a credential read from the database. Failures are
// logged (never the value) and wrap errStoredSecret.
func (s *Server) openSecret(field, stored string) (string, error) {
	plain, err := s.secretKeyring().Decrypt(stored)
	if err != nil {
		return "", storedSecretError(field, err)
	}
	return plain, nil
}

// storedSecretError logs a decryption failure and wraps it in errStoredSecret.
func storedSecretError(field string, err error) error {
	log.Printf("[secrets] cannot decrypt %s (check DATA_ENCRYPTION_KEY / DATA_ENCRYPTION_KEYS_OLD): %v", field, err)
	return fmt.Errorf("%w: %s: %v", errStoredSecret, field, err)
}

// loadErrMessage picks the admin-facing message for a settings load error.
func loadErrMessage(err error, fallback string) string {
	if errors.Is(err, errStoredSecret) {
		return storedSecretMessage
	}
	return fallback
}
