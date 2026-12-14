// Package secrets seals small values (provider credentials, stream URLs) at
// rest with a key derived from RISKWATCH_SECRET_KEY.
//
// Sealed values are "v1:" + base64(nonce || AES-256-GCM ciphertext). The key
// is SHA-256 of a fixed context string and the configured secret, so any
// string works as a secret, though 32 random bytes are recommended.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
)

// ErrNoKey is returned when no secret key is configured.
var ErrNoKey = errors.New("RISKWATCH_SECRET_KEY is not set; it is required to store provider credentials")

// ErrDecrypt is returned when a sealed value cannot be opened, usually
// because RISKWATCH_SECRET_KEY changed since it was sealed.
var ErrDecrypt = errors.New("cannot decrypt stored credentials; was RISKWATCH_SECRET_KEY changed?")

const prefix = "v1:"

// Box seals and opens values. The zero value has no key: Seal and Open fail
// with ErrNoKey.
type Box struct {
	aead   cipher.AEAD
	macKey []byte
}

// New returns a Box for secret. An empty secret gives a Box without a key.
func New(secret string) (*Box, error) {
	if secret == "" {
		return &Box{}, nil
	}
	encKey := sha256.Sum256([]byte("riskwatch/v1/encrypt\x00" + secret))
	macKey := sha256.Sum256([]byte("riskwatch/v1/mac\x00" + secret))
	block, err := aes.NewCipher(encKey[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead, macKey: macKey[:]}, nil
}

// HasKey reports whether a secret key is configured.
func (b *Box) HasKey() bool { return b != nil && b.aead != nil }

// Seal encrypts plaintext.
func (b *Box) Seal(plaintext string) (string, error) {
	if !b.HasKey() {
		return "", ErrNoKey
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := b.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return prefix + base64.RawStdEncoding.EncodeToString(out), nil
}

// Open decrypts a value produced by Seal. Open("") returns "".
func (b *Box) Open(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if !b.HasKey() {
		return "", ErrNoKey
	}
	raw, ok := strings.CutPrefix(sealed, prefix)
	if !ok {
		return "", ErrDecrypt
	}
	data, err := base64.RawStdEncoding.DecodeString(raw)
	if err != nil || len(data) < b.aead.NonceSize() {
		return "", ErrDecrypt
	}
	n := b.aead.NonceSize()
	pt, err := b.aead.Open(nil, data[:n], data[n:], nil)
	if err != nil {
		return "", ErrDecrypt
	}
	return string(pt), nil
}

// MAC returns a hex HMAC-SHA256 of the parts, joined unambiguously. It is
// used for fingerprints that must not reveal the secrets they cover. Without
// a key it falls back to a plain hash (only used when nothing is sealed).
func (b *Box) MAC(parts ...string) string {
	key := []byte(nil)
	if b != nil {
		key = b.macKey
	}
	h := hmac.New(sha256.New, key)
	for _, p := range parts {
		h.Write([]byte(strconv.Itoa(len(p)) + ":" + p))
	}
	return hex.EncodeToString(h.Sum(nil))
}
