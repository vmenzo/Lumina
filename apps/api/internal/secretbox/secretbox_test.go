package secretbox

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func testKey(b byte) []byte { return bytes.Repeat([]byte{b}, KeySize) }

func mustKeyring(t *testing.T, cur []byte, old ...[]byte) *Keyring {
	t.Helper()
	kr, err := NewKeyring(cur, old...)
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}
	return kr
}

func TestRoundTrip(t *testing.T) {
	kr := mustKeyring(t, testKey(1))
	for _, plain := range []string{"x-secret", "smtp-password", "sk-" + strings.Repeat("a", 4000), "密钥 ✓"} {
		enc, err := kr.Encrypt(plain)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(enc, Prefix+kr.CurrentKeyID()+":") {
			t.Fatalf("unexpected format %q", enc)
		}
		if strings.Contains(enc, plain) {
			t.Fatal("ciphertext contains plaintext")
		}
		got, err := kr.Decrypt(enc)
		if err != nil || got != plain {
			t.Fatalf("Decrypt = %q, %v; want %q", got, err, plain)
		}
	}
	a, _ := kr.Encrypt("same")
	b, _ := kr.Encrypt("same")
	if a == b {
		t.Fatal("nonce reuse: identical ciphertexts")
	}
}

func TestEmptyValues(t *testing.T) {
	kr := mustKeyring(t, testKey(1))
	if enc, err := kr.Encrypt(""); err != nil || enc != "" {
		t.Fatalf("Encrypt(\"\") = %q, %v", enc, err)
	}
	if dec, err := kr.Decrypt(""); err != nil || dec != "" {
		t.Fatalf("Decrypt(\"\") = %q, %v", dec, err)
	}
	var nilKR *Keyring
	if _, err := nilKR.Encrypt("x"); !errors.Is(err, ErrNoKeyring) {
		t.Fatalf("nil keyring Encrypt err = %v", err)
	}
	if _, err := nilKR.Decrypt(Prefix + "abcd1234:AAAA"); !errors.Is(err, ErrNoKeyring) {
		t.Fatalf("nil keyring Decrypt err = %v", err)
	}
	if dec, err := nilKR.Decrypt(""); err != nil || dec != "" {
		t.Fatalf("nil keyring Decrypt(\"\") = %q, %v", dec, err)
	}
}

func TestRotation(t *testing.T) {
	oldKR := mustKeyring(t, testKey(1))
	legacy, _ := oldKR.Encrypt("legacy-secret")

	rotated := mustKeyring(t, testKey(2), testKey(1))
	if got, err := rotated.Decrypt(legacy); err != nil || got != "legacy-secret" {
		t.Fatalf("old key decrypt = %q, %v", got, err)
	}
	fresh, _ := rotated.Encrypt("fresh")
	if !strings.HasPrefix(fresh, Prefix+KeyID(testKey(2))+":") {
		t.Fatalf("new values must use the current key: %q", fresh)
	}
	if _, err := oldKR.Decrypt(fresh); err == nil {
		t.Fatal("keyring without the new key must not decrypt")
	}
	// Dropping the old key makes legacy values undecryptable.
	if _, err := mustKeyring(t, testKey(2)).Decrypt(legacy); err == nil || !strings.Contains(err.Error(), "unknown key id") {
		t.Fatalf("expected unknown key id error, got %v", err)
	}
	// Listing the current key among old keys is harmless.
	if _, err := NewKeyring(testKey(2), testKey(2), testKey(1)); err != nil {
		t.Fatal(err)
	}
}

func TestWrongKeyFails(t *testing.T) {
	enc, _ := mustKeyring(t, testKey(1)).Encrypt("secret")
	other := mustKeyring(t, testKey(9))
	// Relabel the value with the other key's id so the wrong key is actually tried.
	_, payload, _ := strings.Cut(strings.TrimPrefix(enc, Prefix), ":")
	forged := Prefix + other.CurrentKeyID() + ":" + payload
	if _, err := other.Decrypt(forged); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong key err = %v", err)
	}
	if _, err := other.Decrypt(enc); err == nil {
		t.Fatal("unknown key id must fail")
	}
}

func TestTamperFails(t *testing.T) {
	kr := mustKeyring(t, testKey(1))
	enc, _ := kr.Encrypt("secret-value")
	id, payload, _ := strings.Cut(strings.TrimPrefix(enc, Prefix), ":")
	raw, _ := base64.RawURLEncoding.DecodeString(payload)
	for i := range raw {
		mod := append([]byte(nil), raw...)
		mod[i] ^= 0x01
		if _, err := kr.Decrypt(Prefix + id + ":" + base64.RawURLEncoding.EncodeToString(mod)); !errors.Is(err, ErrDecrypt) {
			t.Fatalf("byte %d flip: err = %v", i, err)
		}
	}
	for _, bad := range []string{
		Prefix + id,
		Prefix + id + ":",
		Prefix + ":" + payload,
		Prefix + id + ":" + payload[:10],
		Prefix + id + ":" + payload + "!",
		enc[:len(enc)-2],
	} {
		if _, err := kr.Decrypt(bad); err == nil {
			t.Fatalf("Decrypt(%q) succeeded", bad)
		}
	}
}

func TestNonPrefixedFails(t *testing.T) {
	kr := mustKeyring(t, testKey(1))
	enc, _ := kr.Encrypt("x")
	for _, v := range []string{"plaintext-password", "enc:v2:" + strings.TrimPrefix(enc, Prefix), " " + enc, "ENC:V1:abc:def"} {
		if _, err := kr.Decrypt(v); !errors.Is(err, ErrNotEncrypted) {
			t.Fatalf("Decrypt(%q) err = %v, want ErrNotEncrypted", v, err)
		}
	}
}

func TestParseKey(t *testing.T) {
	raw := make([]byte, KeySize)
	for i := range raw {
		raw[i] = byte(i*7 + 0xf0) // includes bytes that need + / and - _ in base64
	}
	for name, s := range map[string]string{
		"hex":        hex.EncodeToString(raw),
		"HEX":        strings.ToUpper(hex.EncodeToString(raw)),
		"std":        base64.StdEncoding.EncodeToString(raw),
		"url":        base64.URLEncoding.EncodeToString(raw),
		"raw std":    base64.RawStdEncoding.EncodeToString(raw),
		"raw url":    base64.RawURLEncoding.EncodeToString(raw),
		"whitespace": "  " + hex.EncodeToString(raw) + "\n",
	} {
		got, err := ParseKey(s)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("%s: ParseKey(%q) = %x, %v", name, s, got, err)
		}
	}
	for name, s := range map[string]string{
		"empty":        "",
		"short hex":    hex.EncodeToString(raw[:16]),
		"long hex":     hex.EncodeToString(append(raw, 0)),
		"short base64": base64.StdEncoding.EncodeToString(raw[:31]),
		"long base64":  base64.StdEncoding.EncodeToString(append(raw, 1)),
		"garbage":      "not a key!",
		"passphrase":   "correct horse battery staple correct horse battery",
	} {
		if _, err := ParseKey(s); err == nil {
			t.Fatalf("%s: ParseKey(%q) succeeded", name, s)
		}
	}
}

func TestParseKeyring(t *testing.T) {
	k1, k2, k3 := testKey(1), testKey(2), testKey(3)
	cur := base64.StdEncoding.EncodeToString(k3)
	old := hex.EncodeToString(k1) + " , ," + base64.RawURLEncoding.EncodeToString(k2)
	kr, err := ParseKeyring(cur, old)
	if err != nil {
		t.Fatal(err)
	}
	if kr.CurrentKeyID() != KeyID(k3) || len(kr.byID) != 3 {
		t.Fatalf("unexpected keyring: current=%s keys=%d", kr.CurrentKeyID(), len(kr.byID))
	}
	if _, err := ParseKeyring("", ""); err == nil {
		t.Fatal("missing current key must fail")
	}
	if _, err := ParseKeyring(cur, "bogus"); err == nil || !strings.Contains(err.Error(), "old key #1") {
		t.Fatalf("invalid old key err = %v", err)
	}
}

func TestKeyIDStable(t *testing.T) {
	id := KeyID(testKey(1))
	if len(id) != 8 || id != KeyID(testKey(1)) || id == KeyID(testKey(2)) {
		t.Fatalf("unexpected key id %q", id)
	}
}
