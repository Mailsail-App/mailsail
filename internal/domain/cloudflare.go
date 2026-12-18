package domain

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// Cloudflare is an OAuth client registered with Cloudflare, with which an
// admin whose domain's DNS is on Cloudflare can let Mailsail add the
// domain's records in one step.
type Cloudflare struct {
	ClientID     string
	ClientSecret string
	// Scopes are asked for at authorization; empty leaves them to the
	// client's registration.
	Scopes string
	// RedirectURL is where Cloudflare sends the admin back:
	// <public URL>/api/v1/cloudflare/callback.
	RedirectURL string
	// AuthURL, TokenURL and APIURL default to Cloudflare's.
	AuthURL, TokenURL, APIURL string
	// HTTP defaults to a client with a 20-second timeout.
	HTTP *http.Client
}

// CloudflareCallbackPath is where Cloudflare sends the admin back, under
// the public URL.
const CloudflareCallbackPath = "/api/v1/cloudflare/callback"

// DNSHostCloudflare names a domain whose nameservers are Cloudflare's.
const DNSHostCloudflare = "cloudflare"

// Audit action for records added through a DNS host.
const auditDNSSetup = "domain.dns_setup"

// SetCloudflare turns on one-step DNS setup for domains on Cloudflare.
func (s *Service) SetCloudflare(c Cloudflare) {
	if c.AuthURL == "" {
		c.AuthURL = "https://dash.cloudflare.com/oauth2/auth"
	}
	if c.TokenURL == "" {
		c.TokenURL = "https://dash.cloudflare.com/oauth2/token"
	}
	if c.APIURL == "" {
		c.APIURL = "https://api.cloudflare.com/client/v4"
	}
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 20 * time.Second}
	}
	s.cf = &c
}

// NSResolver is a Resolver that can also look up nameservers; the system
// resolver is one.
type NSResolver interface {
	LookupNS(ctx context.Context, name string) ([]*net.NS, error)
}

// dnsHost names the service hosting name's DNS, as far as Mailsail can set
// records there ("" otherwise). The zone may be a parent of name.
func (s *Service) dnsHost(ctx context.Context, name string) string {
	r, ok := s.resolver.(NSResolver)
	if !ok {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for n := name; strings.Contains(n, "."); n = n[strings.Index(n, ".")+1:] {
		ns, err := r.LookupNS(ctx, n)
		if err != nil || len(ns) == 0 {
			continue
		}
		for _, x := range ns {
			if strings.HasSuffix(strings.TrimSuffix(strings.ToLower(x.Host), "."), ".ns.cloudflare.com") {
				return DNSHostCloudflare
			}
		}
		return ""
	}
	return ""
}

// cfState travels through Cloudflare in the state parameter, sealed, so
// the callback needs no stored session: it names who started, for which
// domain, the PKCE verifier and where to send the admin back.
type cfState struct {
	Tenant   uuid.UUID `json:"t"`
	User     uuid.UUID `json:"u"`
	Domain   uuid.UUID `json:"d"`
	Verifier string    `json:"v"`
	Return   string    `json:"r"`
	Expires  int64     `json:"e"`
	// Replace removes records of the same kind with other values, such as
	// another provider's MX, so that Mailsail's take their place.
	Replace bool `json:"x,omitempty"`
}

const cfStatePurpose = "cloudflare-oauth-state"

// ErrCloudflareOff answers when no Cloudflare client is configured.
var ErrCloudflareOff = apperr.New(http.StatusNotFound, "cloudflare_not_configured", "Setting up DNS through Cloudflare is not configured on this server.")

// CloudflareStart returns the address that asks the admin to let Mailsail
// edit DNS on Cloudflare; returnTo is the page to come back to afterwards.
// With replace, records of the same kind with other values are removed for
// Mailsail's, which moves the domain's mail to Mailsail.
func (s *Service) CloudflareStart(ctx context.Context, id *auth.Identity, domainID uuid.UUID, returnTo string, replace bool) (string, error) {
	// Another workspace's domain is not found, whatever is configured.
	if _, err := s.Get(ctx, id, domainID); err != nil {
		return "", err
	}
	if s.cf == nil {
		return "", ErrCloudflareOff
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	verifier := base64.RawURLEncoding.EncodeToString(b)
	raw, _ := json.Marshal(cfState{Tenant: id.TenantID, User: id.UserID, Domain: domainID, Verifier: verifier,
		Return: returnTo, Expires: time.Now().Add(15 * time.Minute).Unix(), Replace: replace})
	sealed, err := s.box.Seal(raw, cfStatePurpose)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {s.cf.ClientID},
		"redirect_uri":          {s.cf.RedirectURL},
		"state":                 {base64.RawURLEncoding.EncodeToString(sealed)},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	if s.cf.Scopes != "" {
		q.Set("scope", s.cf.Scopes)
	}
	return s.cf.AuthURL + "?" + q.Encode(), nil
}

// SetupItem is what happened to one record.
type SetupItem struct {
	Type    string `json:"type"` // MX, TXT, CNAME, SRV
	Host    string `json:"host"`
	Content string `json:"content"`
	// Outcome is added, present (already right), kept (another value is
	// there and was left alone), replaced (another value was removed for
	// it) or failed.
	Outcome  string `json:"outcome"`
	Existing string `json:"existing,omitempty"`
	Error    string `json:"error,omitempty"`
}

// SetupResult is the outcome of a one-step DNS setup.
type SetupResult struct {
	Domain uuid.UUID   `json:"domain"`
	Items  []SetupItem `json:"items"`
	// Return is the page the admin started from.
	Return string `json:"-"`
}

// Count returns how many items had the outcome.
func (r SetupResult) Count(outcome string) int {
	n := 0
	for _, it := range r.Items {
		if it.Outcome == outcome {
			n++
		}
	}
	return n
}

// CloudflareFinish completes the authorization and adds the domain's
// missing records. The access token is used for this alone and not kept.
// The returned result carries the page to go back to even on error, when
// the state could be read.
func (s *Service) CloudflareFinish(ctx context.Context, state, code string, m auth.Meta) (SetupResult, error) {
	var out SetupResult
	if s.cf == nil {
		return out, ErrCloudflareOff
	}
	raw, err := base64.RawURLEncoding.DecodeString(state)
	if err != nil {
		return out, errBadState
	}
	plain, err := s.box.Open(raw, cfStatePurpose)
	if err != nil {
		return out, errBadState
	}
	var st cfState
	if json.Unmarshal(plain, &st) != nil {
		return out, errBadState
	}
	out.Domain, out.Return = st.Domain, st.Return
	if time.Now().Unix() > st.Expires {
		return out, apperr.Invalid("cloudflare_expired", "That took too long. Start again from the domain's page.")
	}
	if code == "" {
		return out, apperr.Invalid("cloudflare_denied", "Cloudflare access was not granted.")
	}

	// The admin must still be an active admin of the workspace.
	var u dbgen.User
	if err := s.store.Tenant(ctx, st.Tenant, func(q *dbgen.Queries) (err error) {
		u, err = q.GetUser(ctx, st.User)
		return apperr.From(err)
	}); err != nil {
		return out, err
	}
	id := &auth.Identity{TenantID: st.Tenant, UserID: u.ID, Email: u.Email, Role: u.Role}
	if u.Status != "active" || !id.IsAdmin() {
		return out, apperr.ErrForbidden
	}
	v, err := s.Get(ctx, id, st.Domain)
	if err != nil {
		return out, err
	}

	token, err := s.cfToken(ctx, code, st.Verifier)
	if err != nil {
		return out, err
	}
	zone, err := s.cfZone(ctx, token, v.Name)
	if err != nil {
		return out, err
	}
	for _, want := range wantedRecords(v) {
		out.Items = append(out.Items, s.cfEnsure(ctx, token, zone, want, st.Replace))
	}

	if err := s.store.Tenant(ctx, st.Tenant, func(q *dbgen.Queries) error {
		return audit.Record(ctx, q, audit.Entry{TenantID: st.Tenant, ActorID: &u.ID, Action: auditDNSSetup, Target: v.Name, IP: m.IP,
			Detail: map[string]any{"host": DNSHostCloudflare, "added": out.Count("added"), "kept": out.Count("kept"), "replaced": out.Count("replaced"), "failed": out.Count("failed")}})
	}); err != nil {
		s.logger.WarnContext(ctx, "domain: audit dns setup", "error", err)
	}
	// New records usually resolve within seconds on Cloudflare.
	if _, err := s.Check(ctx, st.Tenant, st.Domain); err != nil {
		s.logger.WarnContext(ctx, "domain: check after dns setup", "domain_id", st.Domain, "error", err)
	}
	return out, nil
}

var errBadState = apperr.Invalid("cloudflare_state", "That link is not valid. Start again from the domain's page.")

// errCloudflare is any answer from Cloudflare we cannot use.
func errCloudflare(format string, a ...any) error {
	return apperr.New(http.StatusBadGateway, "cloudflare_error", "%s", "Cloudflare: "+fmt.Sprintf(format, a...))
}

func (s *Service) cfToken(ctx context.Context, code, verifier string) (string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {s.cf.RedirectURL},
		"code_verifier": {verifier},
		"client_id":     {s.cf.ClientID},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cf.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.SetBasicAuth(url.QueryEscape(s.cf.ClientID), url.QueryEscape(s.cf.ClientSecret))
	res, err := s.cf.HTTP.Do(req)
	if err != nil {
		return "", errCloudflare("could not reach the sign-in service")
	}
	defer res.Body.Close()
	var body struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body)
	if res.StatusCode != http.StatusOK || body.AccessToken == "" {
		return "", errCloudflare("the authorization was refused (%s)", strings.TrimSpace(body.Error+" "+body.Description))
	}
	return body.AccessToken, nil
}

// cfRecord is a DNS record in Cloudflare's API.
type cfRecord struct {
	ID       string `json:"id,omitempty"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Content  string `json:"content,omitempty"`
	Priority *int   `json:"priority,omitempty"`
	TTL      int    `json:"ttl,omitempty"`
	Proxied  *bool  `json:"proxied,omitempty"`
	// Data holds an SRV record's fields when adding one; Cloudflare lists
	// it back with Content "weight port target" and Priority.
	Data *cfSRV `json:"data,omitempty"`
}

type cfSRV struct {
	Priority int    `json:"priority"`
	Weight   int    `json:"weight"`
	Port     int    `json:"port"`
	Target   string `json:"target"`
}

func (s *Service) cfDo(ctx context.Context, token, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, err := http.NewRequestWithContext(ctx, method, s.cf.APIURL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := s.cf.HTTP.Do(req)
	if err != nil {
		return errCloudflare("could not reach the API")
	}
	defer res.Body.Close()
	var env struct {
		Success bool                       `json:"success"`
		Errors  []struct{ Message string } `json:"errors"`
		Result  json.RawMessage            `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&env); err != nil {
		return errCloudflare("unexpected answer (HTTP %d)", res.StatusCode)
	}
	if !env.Success {
		msgs := []string{}
		for _, e := range env.Errors {
			msgs = append(msgs, e.Message)
		}
		if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
			return apperr.New(http.StatusBadGateway, "cloudflare_forbidden", "%s", "Cloudflare did not allow editing this domain's DNS: "+strings.Join(msgs, "; "))
		}
		return errCloudflare("%s", strings.Join(msgs, "; "))
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

// cfZone finds the zone holding name: name itself or a parent.
func (s *Service) cfZone(ctx context.Context, token, name string) (string, error) {
	for n := name; strings.Contains(n, "."); n = n[strings.Index(n, ".")+1:] {
		var zones []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := s.cfDo(ctx, token, http.MethodGet, "/zones?name="+url.QueryEscape(n), nil, &zones); err != nil {
			return "", err
		}
		for _, z := range zones {
			if strings.EqualFold(z.Name, n) {
				return z.ID, nil
			}
		}
	}
	return "", apperr.New(http.StatusBadGateway, "cloudflare_no_zone",
		"%s is not in a Cloudflare account you allowed Mailsail to use.", name)
}

// wantedRecords are the records a domain needs: Mailsail's and, when the
// sending relay keeps its own, the relay's.
func wantedRecords(v View) []cfRecord {
	var out []cfRecord
	all := append(append(append([]RecordView{}, v.Records...), v.Reporting...), v.MailApps...)
	for _, r := range all {
		switch r.DNSType {
		case "SRV":
			var d cfSRV
			if _, err := fmt.Sscanf(r.Expected, "%d %d %d %s", &d.Priority, &d.Weight, &d.Port, &d.Target); err != nil {
				continue
			}
			prio := d.Priority
			out = append(out, cfRecord{Type: "SRV", Name: r.Host, Content: fmt.Sprintf("%d %d %s", d.Weight, d.Port, d.Target), Priority: &prio, Data: &d})
		case "CNAME":
			out = append(out, cfRecord{Type: "CNAME", Name: r.Host, Content: r.Expected})
		case "MX":
			prio, host := 10, r.Expected
			if p, h, ok := strings.Cut(r.Expected, " "); ok {
				fmt.Sscan(p, &prio)
				host = h
			}
			out = append(out, cfRecord{Type: "MX", Name: r.Host, Content: host, Priority: &prio})
		case "TXT":
			if r.Type == TypeDKIM && !r.Required {
				continue // the relay signs with its own key
			}
			out = append(out, cfRecord{Type: "TXT", Name: r.Host, Content: r.Expected})
		}
	}
	if v.Relay != nil {
		for _, r := range v.Relay.Records {
			rec := cfRecord{Type: strings.ToUpper(r.Type), Name: r.Host, Content: r.Value}
			if rec.Type == "MX" {
				p := r.Priority
				rec.Priority = &p
			}
			if !strings.Contains(rec.Name, ".") || !strings.HasSuffix(strings.ToLower(rec.Name), strings.ToLower(v.Name)) {
				rec.Name = strings.TrimSuffix(rec.Name, ".") + "." + v.Name // relays give hosts relative to the domain
			}
			out = append(out, rec)
		}
	}
	return out
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) && len(s) >= 2 {
		s = strings.ReplaceAll(s[1:len(s)-1], `" "`, "")
	}
	return s
}

func sameContent(a, b cfRecord) bool {
	if !strings.EqualFold(a.Type, b.Type) {
		return false
	}
	ca, cb := unquote(a.Content), unquote(b.Content)
	if a.Type == "MX" || a.Type == "CNAME" || strings.EqualFold(a.Type, "SRV") {
		ca, cb = strings.TrimSuffix(strings.ToLower(ca), "."), strings.TrimSuffix(strings.ToLower(cb), ".")
	}
	return ca == cb
}

// family is what makes two TXT records the same kind, so that one would
// replace the other: SPF, DKIM, DMARC, MTA-STS or TLS-RPT.
func family(txt string) string {
	t := strings.ToLower(unquote(txt))
	for _, p := range []string{"v=spf1", "v=dkim1", "v=dmarc1", "v=stsv1", "v=tlsrptv1"} {
		if strings.HasPrefix(t, p) {
			return p
		}
	}
	return ""
}

// cfEnsure adds want unless it, or another record of its kind, is there.
// Records of its kind with other values are removed with replace, and
// otherwise left alone, except an SPF record whose every term is in
// Mailsail's; nothing else is changed.
func (s *Service) cfEnsure(ctx context.Context, token, zone string, want cfRecord, replace bool) SetupItem {
	it := SetupItem{Type: want.Type, Host: want.Name, Content: want.Content}
	if want.Priority != nil && (want.Type == "MX" || want.Type == "SRV") {
		it.Content = fmt.Sprintf("%d %s", *want.Priority, want.Content)
	}
	var existing []cfRecord
	err := s.cfDo(ctx, token, http.MethodGet, "/zones/"+url.PathEscape(zone)+"/dns_records?type="+want.Type+"&name="+url.QueryEscape(want.Name)+"&per_page=100", nil, &existing)
	if err != nil {
		it.Outcome, it.Error = "failed", errText(err)
		return it
	}
	for _, e := range existing {
		if sameContent(e, want) {
			it.Outcome = "present"
			return it
		}
	}
	var conflicts []cfRecord
	for _, e := range existing {
		switch want.Type {
		case "MX", "CNAME", "SRV":
			conflicts = append(conflicts, e)
		case "TXT":
			if family(want.Content) != "" && family(e.Content) == family(want.Content) {
				conflicts = append(conflicts, e)
			}
		}
	}
	if len(conflicts) > 0 {
		var old []string
		for _, e := range conflicts {
			old = append(old, unquote(e.Content))
		}
		it.Existing = strings.Join(old, ", ")
		// An SPF record that Mailsail's contains, such as the one it asked
		// for before the sending relay changed, loses nothing by it.
		outdated := len(conflicts) == 1 && family(want.Content) == "v=spf1" && spfWithin(old[0], want.Content)
		if !replace && !outdated {
			it.Outcome = "kept"
			return it
		}
	}
	f := false
	want.TTL, want.Proxied = 1, nil
	if want.Type == "SRV" {
		// Cloudflare takes an SRV record's fields in data, not content.
		want.Content, want.Priority = "", nil
	}
	if want.Type == "CNAME" {
		want.Proxied = &f // mail records must not go through Cloudflare's proxy
	}
	if err := s.cfDo(ctx, token, http.MethodPost, "/zones/"+url.PathEscape(zone)+"/dns_records", want, nil); err != nil {
		it.Outcome, it.Error = "failed", errText(err)
		return it
	}
	it.Outcome = "added"
	// The old ones go once the new one is in, so mail always has a route.
	for _, e := range conflicts {
		if err := s.cfDo(ctx, token, http.MethodDelete, "/zones/"+url.PathEscape(zone)+"/dns_records/"+url.PathEscape(e.ID), nil, nil); err != nil {
			it.Outcome, it.Error = "failed", errText(err)
			return it
		}
		it.Outcome = "replaced"
	}
	return it
}

// IsCloudflareError reports whether err came from talking to Cloudflare.
func IsCloudflareError(err error) bool {
	var e *apperr.Error
	return errors.As(err, &e) && strings.HasPrefix(e.Code, "cloudflare_")
}

// errText is an error as the admin should read it.
func errText(err error) string {
	var e *apperr.Error
	if errors.As(err, &e) {
		return e.Message
	}
	return err.Error()
}
