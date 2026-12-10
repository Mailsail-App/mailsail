package pushrelay

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// APNs endpoints.
const (
	APNsProduction = "https://api.push.apple.com"
	APNsSandbox    = "https://api.sandbox.push.apple.com"
)

// APNs sends through Apple's push service with token-based (.p8 key)
// authentication.
type APNs struct {
	TeamID string
	KeyID  string
	Key    *ecdsa.PrivateKey
	// ProductionURL and SandboxURL default to Apple's.
	ProductionURL string
	SandboxURL    string
	// Client must speak HTTP/2 (the default client does over TLS).
	Client *http.Client

	mu     sync.Mutex
	token  string
	issued time.Time
}

// ParseP8 reads an APNs authentication key (.p8, PKCS #8 PEM).
func ParseP8(pemBytes []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("apns: key is not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("apns: %w", err)
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("apns: key is not an ECDSA key")
	}
	return ec, nil
}

// bearer returns the provider token, renewed every 50 minutes (Apple
// accepts them for an hour and refuses renewals more often than every 20).
func (a *APNs) bearer() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token != "" && time.Since(a.issued) < 50*time.Minute {
		return a.token, nil
	}
	now := time.Now()
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{"iss": a.TeamID, "iat": now.Unix()})
	tok.Header["kid"] = a.KeyID
	s, err := tok.SignedString(a.Key)
	if err != nil {
		return "", err
	}
	a.token, a.issued = s, now
	return s, nil
}

type apnsAlert struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

type apnsAps struct {
	Alert          apnsAlert `json:"alert"`
	Sound          string    `json:"sound"`
	MutableContent int       `json:"mutable-content"`
	ThreadID       string    `json:"thread-id,omitempty"`
}

// apnsPayload carries the encrypted preview in "m". The alert text is a
// stand-in the app's Notification Service Extension replaces with the
// decrypted preview; it shows only if decryption cannot run.
type apnsPayload struct {
	Aps apnsAps `json:"aps"`
	M   string  `json:"m"`
}

// Send delivers one push.
func (a *APNs) Send(ctx context.Context, t Target, topic string, m Message) error {
	if topic == "" {
		return fmt.Errorf("apns: no topic for app %q", t.App)
	}
	base := a.ProductionURL
	if base == "" {
		base = APNsProduction
	}
	if t.Environment == "sandbox" {
		base = a.SandboxURL
		if base == "" {
			base = APNsSandbox
		}
	}
	bearer, err := a.bearer()
	if err != nil {
		return err
	}
	body, _ := json.Marshal(apnsPayload{
		Aps: apnsAps{Alert: apnsAlert{Title: "Mailsail", Body: "New mail"}, Sound: "default", MutableContent: 1},
		M:   m.Payload,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/3/device/"+t.Token, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("authorization", "bearer "+bearer)
	req.Header.Set("apns-topic", topic)
	req.Header.Set("apns-push-type", "alert")
	req.Header.Set("apns-priority", "10")
	req.Header.Set("apns-expiration", strconv.FormatInt(time.Now().Add(m.TTL).Unix(), 10))
	if m.CollapseID != "" {
		req.Header.Set("apns-collapse-id", m.CollapseID)
	}
	client := a.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
	if res.StatusCode == http.StatusOK {
		return nil
	}
	var reason struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(raw, &reason)
	switch {
	case res.StatusCode == http.StatusGone,
		reason.Reason == "BadDeviceToken", reason.Reason == "DeviceTokenNotForTopic", reason.Reason == "Unregistered":
		return ErrGone
	case res.StatusCode == http.StatusForbidden && reason.Reason == "ExpiredProviderToken":
		a.mu.Lock()
		a.token = ""
		a.mu.Unlock()
	}
	return fmt.Errorf("apns: %d %s", res.StatusCode, reason.Reason)
}
