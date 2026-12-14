package provider

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// DomainRegistrar is implemented by relays that send only for domains
// registered with them, while the mail carries Mailsail's own DKIM
// signature (Amazon SES). Mailsail registers each verified domain with the
// key it already publishes, so the relay finds the record in place and the
// workspace adds nothing for it.
type DomainRegistrar interface {
	// RegisterDomain makes sure the relay knows the domain and reports
	// whether it may send from it. A domain the relay already knows is
	// left as it is, unless the relay gave up verifying the key Mailsail
	// registered: then the key is handed over again so it tries anew.
	// created is true when this call added the domain.
	RegisterDomain(ctx context.Context, name, selector string, pkcs8Key []byte) (st *DomainStatus, created bool, err error)
	// RemoveDomain removes a domain this server registered; a domain the
	// relay does not know is not an error.
	RemoveDomain(ctx context.Context, name string) error
}

// ErrNoDomainAccess means the relay's credentials may send but not manage
// domains: the domains are then set up at the relay by hand.
var ErrNoDomainAccess = errors.New("the relay's credentials cannot manage domains")

type sesIdentity struct {
	VerifiedForSendingStatus bool `json:"VerifiedForSendingStatus"`
	DkimAttributes           struct {
		Status                  string   `json:"Status"`
		SigningAttributesOrigin string   `json:"SigningAttributesOrigin"`
		Tokens                  []string `json:"Tokens"`
	} `json:"DkimAttributes"`
}

func (s *sesSender) identityPath(name string) string {
	return "/v2/email/identities/" + url.PathEscape(name)
}

func (s *sesSender) RegisterDomain(ctx context.Context, name, selector string, pkcs8Key []byte) (*DomainStatus, bool, error) {
	var id sesIdentity
	err := s.call(ctx, http.MethodGet, s.identityPath(name), nil, &id)
	switch {
	case isSESKind(err, "NotFoundException"):
		key, kerr := sesKey(pkcs8Key)
		if kerr != nil {
			return nil, false, kerr
		}
		body, _ := json.Marshal(map[string]any{
			"EmailIdentity": name,
			"DkimSigningAttributes": map[string]string{
				"DomainSigningSelector": selector, "DomainSigningPrivateKey": key,
			},
		})
		var created sesIdentity
		if err := s.call(ctx, http.MethodPost, "/v2/email/identities", body, &created); err != nil {
			return nil, false, sesDomainError(err)
		}
		return sesStatus(name, created), true, nil
	case err != nil:
		return nil, false, sesDomainError(err)
	}
	// Ours (signed with this key) but given up on: SES stops checking
	// after 72 hours, so hand the key over again once the record is back.
	ours := id.DkimAttributes.SigningAttributesOrigin == "EXTERNAL" && slices.Contains(id.DkimAttributes.Tokens, selector)
	if !id.VerifiedForSendingStatus && ours && id.DkimAttributes.Status == "FAILED" {
		key, kerr := sesKey(pkcs8Key)
		if kerr != nil {
			return nil, false, kerr
		}
		body, _ := json.Marshal(map[string]any{
			"SigningAttributesOrigin": "EXTERNAL",
			"SigningAttributes": map[string]string{
				"DomainSigningSelector": selector, "DomainSigningPrivateKey": key,
			},
		})
		if err := s.call(ctx, http.MethodPut, s.identityPath(name)+"/dkim/signing", body, nil); err != nil {
			return nil, false, sesDomainError(err)
		}
		id.DkimAttributes.Status = "PENDING"
	}
	return sesStatus(name, id), false, nil
}

func (s *sesSender) RemoveDomain(ctx context.Context, name string) error {
	err := s.call(ctx, http.MethodDelete, s.identityPath(name), nil, nil)
	if err == nil || isSESKind(err, "NotFoundException") {
		return nil
	}
	return sesDomainError(err)
}

// sesStatus has no records: the workspace publishes only Mailsail's own.
func sesStatus(name string, id sesIdentity) *DomainStatus {
	return &DomainStatus{Name: name, Verified: id.VerifiedForSendingStatus, Records: []DomainRecord{}}
}

// sesKey is the key as SES takes it: base64 PKCS #1, no PEM armour.
func sesKey(pkcs8 []byte) (string, error) {
	k, err := x509.ParsePKCS8PrivateKey(pkcs8)
	if err != nil {
		return "", err
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return "", errors.New("the domain's DKIM key is not RSA")
	}
	return base64.StdEncoding.EncodeToString(x509.MarshalPKCS1PrivateKey(rk)), nil
}

// isSESKind reports whether err is the SES error of that type.
func isSESKind(err error, kind string) bool {
	var e *Error
	return errors.As(err, &e) && strings.HasPrefix(e.Message, kind+":")
}

func sesDomainError(err error) error {
	if isSESKind(err, "AccessDeniedException") {
		return ErrNoDomainAccess
	}
	return err
}
