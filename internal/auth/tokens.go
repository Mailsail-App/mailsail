package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"strings"
)

// AppPasswordPrefix marks app passwords so they are recognisable in configs
// and by secret scanners.
const AppPasswordPrefix = "msap_"

// APIKeyPrefix marks API keys.
const APIKeyPrefix = "msak_"

// newSessionToken returns a 256-bit random token for the session cookie.
func newSessionToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// newAppPassword returns a 160-bit random app password.
func newAppPassword() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return AppPasswordPrefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)), nil
}

// hashToken is how high-entropy tokens are stored. They are random, so a
// plain SHA-256 is enough; only user-chosen passwords need Argon2.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// newAPIKey returns a 256-bit random API key.
func newAPIKey() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return APIKeyPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}
