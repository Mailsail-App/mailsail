package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// Request headers.
const (
	HeaderSignature = "Mailsail-Signature"
	HeaderTimestamp = "Mailsail-Timestamp"
	HeaderEvent     = "Mailsail-Event"
	HeaderEventID   = "Mailsail-Event-Id"
	HeaderDelivery  = "Mailsail-Delivery-Id"
)

// SecretPrefix starts every endpoint secret, so a leaked one is easy to
// recognise.
const SecretPrefix = "mswh_"

// signatureVersion names the scheme: HMAC-SHA256 over "<timestamp>.<body>".
const signatureVersion = "v1"

// Sign returns one signature: "v1=" and the hex HMAC-SHA256, keyed with the
// whole secret string, of the Unix timestamp, a dot and the raw body.
func Sign(secret string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte{'.'})
	mac.Write(body)
	return signatureVersion + "=" + hex.EncodeToString(mac.Sum(nil))
}

// Verify checks a request as a receiver would: the timestamp header must
// be within tolerance of now, and one of the signatures in the signature
// header (several while a secret is being rotated) must match.
func Verify(secret, signatureHeader, timestampHeader string, body []byte, tolerance time.Duration, now time.Time) bool {
	ts, err := strconv.ParseInt(strings.TrimSpace(timestampHeader), 10, 64)
	if err != nil {
		return false
	}
	if d := now.Sub(time.Unix(ts, 0)); d > tolerance || d < -tolerance {
		return false
	}
	want := Sign(secret, ts, body)
	for _, sig := range strings.Split(signatureHeader, ",") {
		if hmac.Equal([]byte(strings.TrimSpace(sig)), []byte(want)) {
			return true
		}
	}
	return false
}
