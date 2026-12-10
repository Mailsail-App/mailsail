package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// ResendConfig is a Resend account.
type ResendConfig struct {
	APIKey string `json:"api_key"`
}

type resendSender struct {
	cfg    ResendConfig
	base   string
	client *http.Client
}

// NewResend returns a sender for Resend. base overrides the API address
// (tests); leave it empty otherwise.
func NewResend(cfg ResendConfig, base string, client *http.Client) Sender {
	if base == "" {
		base = "https://api.resend.com"
	}
	if client == nil {
		client = defaultClient
	}
	return &resendSender{cfg: cfg, base: strings.TrimSuffix(base, "/"), client: client}
}

func (s *resendSender) SignsWithOwnKey() bool { return false }

func (s *resendSender) call(ctx context.Context, method, path string, body any, header http.Header, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, rd)
	if err != nil {
		return err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.APIKey)
	req.Header.Set("User-Agent", "mailsail")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return temporary(0, "cannot reach Resend: "+err.Error())
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Name    string `json:"name"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		msg := e.Message
		if e.Name != "" {
			msg = e.Name + ": " + msg
		}
		return httpFailure(resp.StatusCode, msg)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (s *resendSender) Check(ctx context.Context) error {
	// Listing domains needs a full-access key, which receiving needs too.
	return s.call(ctx, http.MethodGet, "/domains", nil, nil, nil)
}

type resendAttachment struct {
	Filename    string `json:"filename"`
	Content     string `json:"content"`
	ContentType string `json:"content_type,omitempty"`
	ContentID   string `json:"content_id,omitempty"`
}

func (s *resendSender) Send(ctx context.Context, m Message) (string, error) {
	f := fieldsOf(m)
	req := map[string]any{
		"from":    formatAddress(f.msg.From),
		"to":      nonEmpty(f.to),
		"subject": f.msg.Subject,
		"text":    f.msg.Text,
	}
	if len(f.cc) > 0 {
		req["cc"] = f.cc
	}
	if len(f.bcc) > 0 {
		req["bcc"] = f.bcc
	}
	if f.msg.HTML != "" {
		req["html"] = f.msg.HTML
	}
	if len(f.msg.ReplyTo) > 0 {
		var rt []string
		for _, a := range f.msg.ReplyTo {
			rt = append(rt, a.Email)
		}
		req["reply_to"] = rt
	}
	if len(f.extraHeaders) > 0 {
		h := map[string]string{}
		for _, kv := range f.extraHeaders {
			h[kv[0]] = kv[1]
		}
		req["headers"] = h
	}
	var atts []resendAttachment
	for _, a := range f.msg.Attachments {
		atts = append(atts, resendAttachment{Filename: a.Filename, Content: base64.StdEncoding.EncodeToString(a.Data), ContentType: a.ContentType, ContentID: a.ContentID})
	}
	if len(atts) > 0 {
		req["attachments"] = atts
	}
	h := http.Header{}
	if m.IdempotencyKey != "" {
		h.Set("Idempotency-Key", m.IdempotencyKey)
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := s.call(ctx, http.MethodPost, "/emails", req, h, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

func (s *resendSender) Domain(ctx context.Context, name string) (*DomainStatus, error) {
	var list struct {
		Data []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := s.call(ctx, http.MethodGet, "/domains", nil, nil, &list); err != nil {
		return nil, err
	}
	for _, d := range list.Data {
		if !strings.EqualFold(d.Name, name) {
			continue
		}
		var detail struct {
			Status  string `json:"status"`
			Records []struct {
				Type     string `json:"type"`
				Name     string `json:"name"`
				Value    string `json:"value"`
				Priority int    `json:"priority"`
				Status   string `json:"status"`
			} `json:"records"`
		}
		if err := s.call(ctx, http.MethodGet, "/domains/"+d.ID, nil, nil, &detail); err != nil {
			return nil, err
		}
		st := &DomainStatus{Name: d.Name, Verified: detail.Status == "verified"}
		for _, r := range detail.Records {
			host := r.Name
			if host != "" && !strings.HasSuffix(strings.ToLower(host), strings.ToLower(d.Name)) {
				host += "." + d.Name // Resend gives names relative to the domain
			}
			st.Records = append(st.Records, DomainRecord{Type: r.Type, Host: host, Value: r.Value, Priority: r.Priority, Verified: r.Status == "verified"})
		}
		return st, nil
	}
	return nil, nil
}

func nonEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
