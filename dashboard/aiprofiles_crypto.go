package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

// AES-256-GCM secret sealing for AiProfile credentials (docs/designs/ai-profiles.md §3.3).
// Stdlib-only. Plaintext secrets never appear in errors, logs, events, or HTML.

var (
	errAIProfileNoKey   = errors.New("AI profile encryption key is not set (configure GAOS_AI_PROFILES_KEY_FILE or GAOS_AI_PROFILES_KEY with 32 random bytes in base64: openssl rand -base64 32)")
	errAIProfileBadKey  = errors.New("AI profile encryption key is invalid (want 32 random bytes in base64)")
	errAIProfileDecrypt = errors.New("stored AI profile secret could not be decrypted")
)

const sealedPrefix = "v1:"

type aiProfileSealer struct {
	aead cipher.AEAD
}

// loadAIProfileSealer loads the 32-byte key from GAOS_AI_PROFILES_KEY_FILE (preferred) or
// GAOS_AI_PROFILES_KEY. Returns (nil, nil) when neither is set so upgrades remain zero-downtime.
func loadAIProfileSealer() (*aiProfileSealer, error) {
	var raw string
	if p := strings.TrimSpace(os.Getenv("GAOS_AI_PROFILES_KEY_FILE")); p != "" {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("GAOS_AI_PROFILES_KEY_FILE: %w", err)
		}
		raw = strings.TrimSpace(string(b))
	} else if v := strings.TrimSpace(os.Getenv("GAOS_AI_PROFILES_KEY")); v != "" {
		raw = v
	}
	if raw == "" {
		return nil, nil
	}
	return newAIProfileSealerFromBase64(raw)
}

func newAIProfileSealerFromBase64(raw string) (*aiProfileSealer, error) {
	raw = strings.TrimSpace(raw)
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		b, err = base64.RawStdEncoding.DecodeString(raw)
		if err != nil {
			return nil, errAIProfileBadKey
		}
	}
	if len(b) != 32 {
		return nil, errAIProfileBadKey
	}
	blk, err := aes.NewCipher(b)
	if err != nil {
		return nil, errAIProfileBadKey
	}
	aead, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, errAIProfileBadKey
	}
	return &aiProfileSealer{aead: aead}, nil
}

func aiProfileAAD(tenant, profileID, field string) []byte {
	return []byte("gaos:aiprofile:" + tenant + ":" + profileID + ":" + field)
}

func (s *aiProfileSealer) Seal(tenant, profileID, field string, plaintext []byte) (string, error) {
	if s == nil || s.aead == nil {
		return "", errAIProfileNoKey
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", errors.New("ai-profiles: randomness unavailable")
	}
	ct := s.aead.Seal(nonce, nonce, plaintext, aiProfileAAD(tenant, profileID, field))
	return sealedPrefix + base64.StdEncoding.EncodeToString(ct), nil
}

func (s *aiProfileSealer) Open(tenant, profileID, field, blob string) ([]byte, error) {
	if blob == "" {
		return nil, nil
	}
	if s == nil || s.aead == nil {
		return nil, errAIProfileNoKey
	}
	if !strings.HasPrefix(blob, sealedPrefix) {
		return nil, errAIProfileDecrypt
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(blob, sealedPrefix))
	if err != nil || len(raw) < s.aead.NonceSize() {
		return nil, errAIProfileDecrypt
	}
	ns := s.aead.NonceSize()
	plain, err := s.aead.Open(nil, raw[:ns], raw[ns:], aiProfileAAD(tenant, profileID, field))
	if err != nil {
		return nil, errAIProfileDecrypt
	}
	return plain, nil
}
