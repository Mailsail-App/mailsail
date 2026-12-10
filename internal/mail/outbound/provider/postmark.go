package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// PostmarkConfig is a Postmark server. The account token is optional; it
// lets Mailsail show the domain's DKIM records and status.
type PostmarkConfig struct {
	ServerToken   string `json:"server_token"`
	AccountToken  string `json:"account_token,omitempty"`
	MessageStream string `json:"message_stream,omitempty"`
}

type postmarkSender struct {
	cfg    PostmarkConfig
	base   string
	client *http.Client
}

// NewPostmark returns a sender for Postmark. base overrides the API address
// (tests); leave it empty otherwise.
func NewPostmark(cfg PostmarkConfig, base string, client *http.Client) Sender {
	if base == "" {
		base = "https://api.postmarkapp.com"
	}
	if client == nil {
		client = defaultClient
	}
	return &postmarkSender{cfg: cfg, base: strings.TrimSuffix(base, "/"), client: client}
}

func (s *postmarkSender) SignsWithOwnKey() bool { return false }

func (s *postmarkSender) call(ctx context.Context, method, path, tokenHeader, token string, body, out any) error {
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
	req.Header.Set(tokenHeader, token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return temporary(0, "cannot reach Postmark: "+err.Error())
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			ErrorCode int    `json:"ErrorCode"`
			Message   string `json:"Message"`
		}
		_ = json.Unmarshal(data, &e)
		msg := e.Message
		if e.ErrorCode != 0 {
			msg = fmt.Sprintf("error %d: %s", e.ErrorCode, msg)
		}
		return httpFailure(resp.StatusCode, msg)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (s *postmarkSender) server(ctx context.Context, method, path string, body, out any) error {
	return s.call(ctx, method, path, "X-Postmark-Server-Token", s.cfg.ServerToken, body, out)
}

func (s *postmarkSender) Check(ctx context.Context) error {
	if err := s.server(ctx, http.MethodGet, "/server", nil, nil); err != nil {
		return err
	}
	if s.cfg.AccountToken != "" {
		return s.call(ctx, http.MethodGet, "/domains?count=1&offset=0", "X-Postmark-Account-Token", s.cfg.AccountToken, nil, nil)
	}
	return nil
}

type postmarkHeader struct {
	Name  string `json:"Name"`
	Value string `json:"Value"`
}

type postmarkAttachment struct {
	Name        string `json:"Name"`
	Content     string `json:"Content"`
	ContentType string `json:"ContentType"`
	ContentID   string `json:"ContentID,omitempty"`
}

func (s *postmarkSender) Send(ctx context.Context, m Message) (string, error) {
	f := fieldsOf(m)
	stream := s.cfg.MessageStream
	if stream == "" {
		stream = "outbound"
	}
	req := map[string]any{
		"From":          formatAddress(f.msg.From),
		"To":            strings.Join(f.to, ","),
		"Subject":       f.msg.Subject,
		"TextBody":      f.msg.Text,
		"MessageStream": stream,
	}
	if len(f.cc) > 0 {
		req["Cc"] = strings.Join(f.cc, ",")
	}
	if len(f.bcc) > 0 {
		req["Bcc"] = strings.Join(f.bcc, ",")
	}
	if f.msg.HTML != "" {
		req["HtmlBody"] = f.msg.HTML
	}
	if len(f.msg.ReplyTo) > 0 {
		var rt []string
		for _, a := range f.msg.ReplyTo {
			rt = append(rt, a.Email)
		}
		req["ReplyTo"] = strings.Join(rt, ",")
	}
	var hs []postmarkHeader
	for _, kv := range f.extraHeaders {
		hs = append(hs, postmarkHeader{Name: kv[0], Value: kv[1]})
	}
	if len(hs) > 0 {
		req["Headers"] = hs
	}
	var atts []postmarkAttachment
	for _, a := range f.msg.Attachments {
		cid := ""
		if a.Inline && a.ContentID != "" {
			cid = "cid:" + a.ContentID
		}
		atts = append(atts, postmarkAttachment{Name: a.Filename, Content: base64.StdEncoding.EncodeToString(a.Data), ContentType: a.ContentType, ContentID: cid})
	}
	if len(atts) > 0 {
		req["Attachments"] = atts
	}
	var out struct {
		MessageID string `json:"MessageID"`
		ErrorCode int    `json:"ErrorCode"`
		Message   string `json:"Message"`
	}
	if err := s.server(ctx, http.MethodPost, "/email", req, &out); err != nil {
		return "", err
	}
	if out.ErrorCode != 0 {
		return "", permanent(http.StatusOK, fmt.Sprintf("error %d: %s", out.ErrorCode, out.Message))
	}
	return out.MessageID, nil
}

func (s *postmarkSender) Domain(ctx context.Context, name string) (*DomainStatus, error) {
	if s.cfg.AccountToken == "" {
		return nil, nil
	}
	acct := func(path string, out any) error {
		return s.call(ctx, http.MethodGet, path, "X-Postmark-Account-Token", s.cfg.AccountToken, nil, out)
	}
	var list struct {
		Domains []struct {
			ID   int    `json:"ID"`
			Name string `json:"Name"`
		} `json:"Domains"`
	}
	if err := acct("/domains?count=500&offset=0", &list); err != nil {
		return nil, err
	}
	for _, d := range list.Domains {
		if !strings.EqualFold(d.Name, name) {
			continue
		}
		var det struct {
			DKIMVerified               bool   `json:"DKIMVerified"`
			DKIMHost                   string `json:"DKIMHost"`
			DKIMTextValue              string `json:"DKIMTextValue"`
			DKIMPendingHost            string `json:"DKIMPendingHost"`
			DKIMPendingTextValue       string `json:"DKIMPendingTextValue"`
			ReturnPathDomain           string `json:"ReturnPathDomain"`
			ReturnPathDomainCNAMEValue string `json:"ReturnPathDomainCNAMEValue"`
			ReturnPathDomainVerified   bool   `json:"ReturnPathDomainVerified"`
		}
		if err := acct(fmt.Sprintf("/domains/%d", d.ID), &det); err != nil {
			return nil, err
		}
		host, value := det.DKIMHost, det.DKIMTextValue
		if host == "" {
			host, value = det.DKIMPendingHost, det.DKIMPendingTextValue
		}
		st := &DomainStatus{Name: d.Name, Verified: det.DKIMVerified}
		if host != "" {
			st.Records = append(st.Records, DomainRecord{Type: "TXT", Host: host, Value: value, Verified: det.DKIMVerified})
		}
		if det.ReturnPathDomain != "" {
			st.Records = append(st.Records, DomainRecord{Type: "CNAME", Host: det.ReturnPathDomain, Value: det.ReturnPathDomainCNAMEValue, Verified: det.ReturnPathDomainVerified})
		}
		return st, nil
	}
	return nil, nil
}
