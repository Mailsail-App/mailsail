package relay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// svixKey decodes a "whsec_..." webhook signing secret.
func svixKey(secret string) ([]byte, error) {
	rest, ok := strings.CutPrefix(secret, "whsec_")
	if !ok {
		return nil, errors.New("relay: webhook secret must start with whsec_")
	}
	key, err := base64.StdEncoding.DecodeString(rest)
	if err != nil || len(key) < 16 {
		return nil, errors.New("relay: malformed webhook secret")
	}
	return key, nil
}

// svixTolerance is how far a webhook's timestamp may be from now.
const svixTolerance = 5 * time.Minute

// verifySvix checks a Svix-style signature (used by Resend): HMAC-SHA256
// over "{id}.{timestamp}.{body}", any of several space-separated "v1,"
// signatures may match.
func verifySvix(secret string, h http.Header, body []byte, now time.Time) error {
	key, err := svixKey(secret)
	if err != nil {
		return err
	}
	id, ts, sigs := h.Get("svix-id"), h.Get("svix-timestamp"), h.Get("svix-signature")
	if id == "" || ts == "" || sigs == "" {
		return errBadSignature
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return errBadSignature
	}
	if d := now.Sub(time.Unix(sec, 0)); d > svixTolerance || d < -svixTolerance {
		return errBadSignature
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, s := range strings.Fields(sigs) {
		v, sig, ok := strings.Cut(s, ",")
		if !ok || v != "v1" {
			continue
		}
		got, err := base64.StdEncoding.DecodeString(sig)
		if err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return errBadSignature
}

// resendEvent is a Resend webhook payload.
type resendEvent struct {
	Type      string `json:"type"`
	CreatedAt string `json:"created_at"`
	Data      struct {
		EmailID     string   `json:"email_id"`
		From        string   `json:"from"`
		To          []string `json:"to"`
		Cc          []string `json:"cc"`
		Bcc         []string `json:"bcc"`
		ReceivedFor []string `json:"received_for"`
		Bounce      *struct {
			Type    string `json:"type"`
			SubType string `json:"subType"`
			Message string `json:"message"`
		} `json:"bounce"`
	} `json:"data"`
}

// resendEmail is the received-email resource.
type resendEmail struct {
	ID   string `json:"id"`
	From string `json:"from"`
	Raw  struct {
		DownloadURL string `json:"download_url"`
	} `json:"raw"`
	Authentication struct {
		SPF   string `json:"spf"`
		DKIM  string `json:"dkim"`
		DMARC string `json:"dmarc"`
	} `json:"authentication"`
}

// fetchResend downloads a received email's metadata and raw MIME.
func (s *Service) fetchResend(ctx context.Context, apiKey, emailID string, maxBytes int64) (*resendEmail, []byte, error) {
	endpoint := strings.TrimSuffix(s.resendAPI, "/") + "/emails/receiving/" + url.PathEscape(emailID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("relay: fetch Resend email: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("relay: fetch Resend email: HTTP %d", resp.StatusCode)
	}
	var email resendEmail
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&email); err != nil {
		return nil, nil, fmt.Errorf("relay: decode Resend email: %w", err)
	}
	u, err := url.Parse(email.Raw.DownloadURL)
	if err != nil || (u.Scheme != "https" && !s.allowHTTPDownload) {
		return nil, nil, errors.New("relay: Resend email has no usable download URL")
	}
	dl, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	raw, err := s.client.Do(dl)
	if err != nil {
		return nil, nil, fmt.Errorf("relay: download Resend message: %w", err)
	}
	defer raw.Body.Close()
	if raw.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("relay: download Resend message: HTTP %d", raw.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(raw.Body, maxBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, nil, errTooLarge
	}
	return &email, data, nil
}

var errTooLarge = errors.New("relay: message too large")
