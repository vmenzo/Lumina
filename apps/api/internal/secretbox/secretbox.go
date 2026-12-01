// Package secretbox encrypts third-party credentials (SMTP passwords, AI API
// keys, object-storage secret keys, webhook URLs/secrets, ...) before they
// are stored in the database.
//
// Values are sealed with AES-256-GCM using a random 12-byte nonce and encoded
// as
//
//	enc:v1:<keyid>:<base64url(nonce || ciphertext || tag)>
//
// where <keyid> is the first 8 hex characters of a domain-separated SHA-256
// of the key (see KeyID) and the base64url encoding is unpadded. The string
// "lumina-secretbox:v1:<keyid>" is bound as GCM additional data, so a value
// cannot be re-labelled with another key id without failing authentication.
//
// A Keyring holds one current key, used for every Encrypt, plus any number of
// old keys. Decrypt picks the key by the id embedded in the value, so keys can
// be rotated by moving the previous key to the old list; values are
// re-encrypted with the current key the next time they are saved.
//
// Empty strings are special: Encrypt("") returns "" and Decrypt("") returns
// "", so "no credential configured" stays distinguishable without a key and
// without storing ciphertext of nothing. Every non-empty value passed to
// Decrypt must carry the enc:v1: prefix; plaintext is never passed through.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Prefix marks a value produced by Encrypt.
const Prefix = "enc:v1:"

// KeySize is the required key length in bytes (AES-256).
const KeySize = 32

const (
	nonceSize    = 12
	aadContext   = "lumina-secretbox:v1:"
	keyIDContext = "lumina-secretbox-keyid:v1\x00"
)

var (
	// ErrNotEncrypted is returned when a non-empty value lacks the enc:v1: prefix.
	ErrNotEncrypted = errors.New("secretbox: value is not encrypted (missing enc:v1: prefix)")
	// ErrNoKeyring is returned by a nil Keyring.
	ErrNoKeyring = errors.New("secretbox: no data encryption key configured")
	// ErrMalformed is returned for values that cannot be parsed.
	ErrMalformed = errors.New("secretbox: malformed encrypted value")
	// ErrDecrypt is returned when authentication fails (wrong key or tampering).
	ErrDecrypt = errors.New("secretbox: decryption failed (wrong key or corrupted value)")
)

type key struct {
	id   string
	aead cipher.AEAD
}

// Keyring encrypts with its current key and decrypts with any of its keys.
// A Keyring is immutable and safe for concurrent use. A nil *Keyring is valid
// and returns ErrNoKeyring for any non-empty input.
type Keyring struct {
	current *key
	byID    map[string]*key
}

// ParseKey decodes a 32-byte key given as hex (64 characters) or base64
// (standard or URL alphabet, padded or unpadded).
func ParseKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("key is empty")
	}
	if len(s) == 2*KeySize {
		if b, err := hex.DecodeString(s); err == nil {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
		b, err := enc.DecodeString(s)
		if err != nil {
			continue
		}
		if len(b) != KeySize {
			return nil, fmt.Errorf("key must decode to exactly %d bytes, got %d", KeySize, len(b))
		}
		return b, nil
	}
	return nil, fmt.Errorf("key must be %d bytes encoded as 64 hex characters or base64", KeySize)
}

// KeyID returns the short, stable identifier embedded in values encrypted
// with raw. It reveals nothing useful about the key.
func KeyID(raw []byte) string {
	sum := sha256.Sum256(append([]byte(keyIDContext), raw...))
	return hex.EncodeToString(sum[:4])
}

func newKey(raw []byte) (*key, error) {
	if len(raw) != KeySize {
		return nil, fmt.Errorf("key must be exactly %d bytes, got %d", KeySize, len(raw))
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &key{id: KeyID(raw), aead: aead}, nil
}

// NewKeyring builds a keyring from raw 32-byte keys. current encrypts; old
// keys only decrypt. Duplicates of the same key are ignored.
func NewKeyring(current []byte, old ...[]byte) (*Keyring, error) {
	cur, err := newKey(current)
	if err != nil {
		return nil, fmt.Errorf("current key: %w", err)
	}
	kr := &Keyring{current: cur, byID: map[string]*key{cur.id: cur}}
	raws := map[string][]byte{cur.id: current}
	for i, raw := range old {
		k, err := newKey(raw)
		if err != nil {
			return nil, fmt.Errorf("old key #%d: %w", i+1, err)
		}
		if prev, ok := raws[k.id]; ok {
			if string(prev) != string(raw) {
				return nil, fmt.Errorf("old key #%d: key id %s collides with another key; generate a new key", i+1, k.id)
			}
			continue
		}
		raws[k.id] = raw
		kr.byID[k.id] = k
	}
	return kr, nil
}

// ParseKeyring parses the current key and a comma-separated list of old keys
// (blank entries are ignored), each in a format accepted by ParseKey.
func ParseKeyring(current, oldList string) (*Keyring, error) {
	cur, err := ParseKey(current)
	if err != nil {
		return nil, err
	}
	var old [][]byte
	n := 0
	for _, part := range strings.Split(oldList, ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		n++
		raw, err := ParseKey(part)
		if err != nil {
			return nil, fmt.Errorf("old key #%d: %w", n, err)
		}
		old = append(old, raw)
	}
	return NewKeyring(cur, old...)
}

// CurrentKeyID returns the id of the key used for encryption.
func (k *Keyring) CurrentKeyID() string {
	if k == nil {
		return ""
	}
	return k.current.id
}

// IsEncrypted reports whether value looks like an Encrypt output.
func IsEncrypted(value string) bool { return strings.HasPrefix(value, Prefix) }

// Encrypt seals plaintext with the current key. Empty input returns "".
func (k *Keyring) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	if k == nil || k.current == nil {
		return "", ErrNoKeyring
	}
	nonce := make([]byte, nonceSize, nonceSize+len(plaintext)+k.current.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("secretbox: generate nonce: %w", err)
	}
	sealed := k.current.aead.Seal(nonce, nonce, []byte(plaintext), []byte(aadContext+k.current.id))
	return Prefix + k.current.id + ":" + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Decrypt opens a value produced by Encrypt with the key named in it. Empty
// input returns "". Non-empty input without the enc:v1: prefix is rejected.
func (k *Keyring) Decrypt(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if !IsEncrypted(value) {
		return "", ErrNotEncrypted
	}
	if k == nil || k.current == nil {
		return "", ErrNoKeyring
	}
	id, payload, ok := strings.Cut(strings.TrimPrefix(value, Prefix), ":")
	if !ok || id == "" {
		return "", ErrMalformed
	}
	kk, found := k.byID[id]
	if !found {
		return "", fmt.Errorf("secretbox: value was encrypted with unknown key id %s (add that key to DATA_ENCRYPTION_KEYS_OLD)", id)
	}
	sealed, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil || len(sealed) < nonceSize+kk.aead.Overhead() {
		return "", ErrMalformed
	}
	plain, err := kk.aead.Open(nil, sealed[:nonceSize], sealed[nonceSize:], []byte(aadContext+id))
	if err != nil {
		return "", ErrDecrypt
	}
	return string(plain), nil
}
