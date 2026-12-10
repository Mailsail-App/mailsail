package pushrelay

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// FCM endpoints.
const (
	FCMSendURL  = "https://fcm.googleapis.com"
	FCMTokenURL = "https://oauth2.googleapis.com/token"
	fcmScope    = "https://www.googleapis.com/auth/firebase.messaging"
)

// FCM sends through Firebase Cloud Messaging (HTTP v1 API) as a service
// account.
type FCM struct {
	ProjectID   string
	ClientEmail string
	Key         *rsa.PrivateKey
	// SendURL and TokenURL default to Google's.
	SendURL  string
	TokenURL string
	Client   *http.Client

	mu      sync.Mutex
	token   string
	expires time.Time
}

// ServiceAccount is the JSON key file Google issues for a service account.
type ServiceAccount struct {
	ProjectID   string `json:"project_id"`
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

// FCMFromServiceAccount builds a sender from a service account key file.
func FCMFromServiceAccount(raw []byte) (*FCM, error) {
	var sa ServiceAccount
	if err := json.Unmarshal(raw, &sa); err != nil {
		return nil, fmt.Errorf("fcm: service account: %w", err)
	}
	block, _ := pem.Decode([]byte(sa.PrivateKey))
	if block == nil || sa.ProjectID == "" || sa.ClientEmail == "" {
		return nil, errors.New("fcm: the service account file lacks project_id, client_email or private_key")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("fcm: %w", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("fcm: the service account key is not RSA")
	}
	return &FCM{ProjectID: sa.ProjectID, ClientEmail: sa.ClientEmail, Key: rk, TokenURL: sa.TokenURI}, nil
}

func (f *FCM) client() *http.Client {
	if f.Client != nil {
		return f.Client
	}
	return http.DefaultClient
}

// accessToken exchanges a signed assertion for an OAuth access token
// (RFC 7523), cached until shortly before it expires.
func (f *FCM) accessToken(ctx context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.token != "" && time.Now().Before(f.expires) {
		return f.token, nil
	}
	tokenURL := f.TokenURL
	if tokenURL == "" {
		tokenURL = FCMTokenURL
	}
	now := time.Now()
	assertion, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": f.ClientEmail, "scope": fcmScope, "aud": tokenURL,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	}).SignedString(f.Key)
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := f.client().Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&tok); err != nil || res.StatusCode != http.StatusOK || tok.AccessToken == "" {
		return "", fmt.Errorf("fcm: token exchange failed (%d)", res.StatusCode)
	}
	f.token = tok.AccessToken
	f.expires = now.Add(time.Duration(tok.ExpiresIn)*time.Second - time.Minute)
	return f.token, nil
}

type fcmMessage struct {
	Message struct {
		Token   string            `json:"token"`
		Data    map[string]string `json:"data"`
		Android struct {
			Priority    string `json:"priority"`
			TTL         string `json:"ttl"`
			CollapseKey string `json:"collapse_key,omitempty"`
		} `json:"android"`
	} `json:"message"`
}

// Send delivers one push as a data message: the app decrypts the preview
// and shows the notification itself.
func (f *FCM) Send(ctx context.Context, t Target, m Message) error {
	token, err := f.accessToken(ctx)
	if err != nil {
		return err
	}
	var msg fcmMessage
	msg.Message.Token = t.Token
	msg.Message.Data = map[string]string{"m": m.Payload}
	msg.Message.Android.Priority = "HIGH"
	msg.Message.Android.TTL = strconv.Itoa(int(m.TTL.Seconds())) + "s"
	msg.Message.Android.CollapseKey = m.CollapseID
	body, _ := json.Marshal(msg)
	base := f.SendURL
	if base == "" {
		base = FCMSendURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/projects/"+url.PathEscape(f.ProjectID)+"/messages:send", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := f.client().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 16<<10))
	if res.StatusCode == http.StatusOK {
		return nil
	}
	var e struct {
		Error struct {
			Status  string `json:"status"`
			Details []struct {
				ErrorCode string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	code := e.Error.Status
	for _, d := range e.Error.Details {
		if d.ErrorCode != "" {
			code = d.ErrorCode
		}
	}
	if res.StatusCode == http.StatusNotFound || code == "UNREGISTERED" {
		return ErrGone
	}
	if res.StatusCode == http.StatusUnauthorized {
		f.mu.Lock()
		f.token = ""
		f.mu.Unlock()
	}
	return fmt.Errorf("fcm: %d %s", res.StatusCode, code)
}
