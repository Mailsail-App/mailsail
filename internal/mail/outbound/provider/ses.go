package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// SESConfig is an Amazon SES account (API v2).
type SESConfig struct {
	Region          string `json:"region"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
	// ConfigurationSet routes bounce and complaint events (optional).
	ConfigurationSet string `json:"configuration_set,omitempty"`
}

type sesSender struct {
	cfg      SESConfig
	endpoint string
	client   *http.Client
	now      func() time.Time
}

// NewSES returns a sender for Amazon SES. endpoint overrides the regional
// API address (tests); leave it empty otherwise.
func NewSES(cfg SESConfig, endpoint string, client *http.Client) Sender {
	if endpoint == "" {
		endpoint = "https://email." + cfg.Region + ".amazonaws.com"
	}
	if client == nil {
		client = defaultClient
	}
	return &sesSender{cfg: cfg, endpoint: strings.TrimSuffix(endpoint, "/"), client: client, now: time.Now}
}

func (s *sesSender) SignsWithOwnKey() bool { return true }

func (s *sesSender) call(ctx context.Context, method, path string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, s.endpoint+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	signV4(req, body, s.cfg.AccessKeyID, s.cfg.SecretAccessKey, s.cfg.Region, "ses", s.now())
	resp, err := s.client.Do(req)
	if err != nil {
		return temporary(0, "cannot reach Amazon SES: "+err.Error())
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return sesFailure(resp, data)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// sesFailure classifies an SES error from its type: throttling, daily
// quota and paused sending are temporary; rejections and bad requests are
// permanent.
func sesFailure(resp *http.Response, data []byte) error {
	var body struct {
		Message  string `json:"message"`
		Message2 string `json:"Message"`
	}
	_ = json.Unmarshal(data, &body)
	msg := body.Message
	if msg == "" {
		msg = body.Message2
	}
	kind := resp.Header.Get("X-Amzn-Errortype")
	kind, _, _ = strings.Cut(kind, ":")
	if kind != "" {
		msg = kind + ": " + msg
	}
	switch kind {
	case "TooManyRequestsException", "LimitExceededException", "SendingPausedException", "ThrottlingException":
		return temporary(resp.StatusCode, msg)
	}
	return httpFailure(resp.StatusCode, msg)
}

func (s *sesSender) Check(ctx context.Context) error {
	var acct struct {
		SendingEnabled bool `json:"SendingEnabled"`
	}
	if err := s.call(ctx, http.MethodGet, "/v2/email/account", nil, &acct); err != nil {
		return err
	}
	if !acct.SendingEnabled {
		return permanent(0, "sending is paused for this Amazon SES account")
	}
	return nil
}

func (s *sesSender) Send(ctx context.Context, m Message) (string, error) {
	req := map[string]any{
		"FromEmailAddress": m.MailFrom,
		// Explicit destinations are the envelope: Bcc recipients included.
		"Destination": map[string]any{"ToAddresses": m.Recipients},
		"Content":     map[string]any{"Raw": map[string]any{"Data": base64.StdEncoding.EncodeToString(m.Raw)}},
	}
	if s.cfg.ConfigurationSet != "" {
		req["ConfigurationSetName"] = s.cfg.ConfigurationSet
	}
	body, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	var out struct {
		MessageID string `json:"MessageId"`
	}
	if err := s.call(ctx, http.MethodPost, "/v2/email/outbound-emails", body, &out); err != nil {
		return "", err
	}
	return out.MessageID, nil
}
