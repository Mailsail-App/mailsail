package tenant

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strconv"
	"time"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
)

// BillingLinkTTL is how long a billing link works after it is made.
const BillingLinkTTL = 15 * time.Minute

// SetBilling turns on links to the hosted service's billing page, signed
// with the control-plane key the service already shares with this server.
func (s *Service) SetBilling(pageURL string, key []byte) {
	s.billingURL, s.billingKey = pageURL, key
}

// BillingLink is where an owner pays for the workspace or manages its
// subscription.
type BillingLink struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// BillingSignature signs a billing link: HMAC-SHA256 over
// "billing\n<tenant id>\n<expiry, Unix seconds>", hex-encoded. The billing
// page checks it with the same key.
func BillingSignature(key []byte, tenantID string, expires int64) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("billing\n" + tenantID + "\n" + strconv.FormatInt(expires, 10)))
	return hex.EncodeToString(m.Sum(nil))
}

// BillingLink makes a short-lived link to the billing page for the
// caller's workspace. Only owners may pay or change the subscription.
func (s *Service) BillingLink(_ context.Context, id *auth.Identity, now time.Time) (BillingLink, error) {
	if s.billingURL == "" {
		return BillingLink{}, apperr.New(404, "billing_off", "This server has no billing.")
	}
	if id.Role != auth.RoleOwner {
		return BillingLink{}, errOwnerOnly
	}
	exp := now.Add(BillingLinkTTL).Truncate(time.Second)
	t := id.TenantID.String()
	q := url.Values{"t": {t}, "e": {strconv.FormatInt(exp.Unix(), 10)}, "s": {BillingSignature(s.billingKey, t, exp.Unix())}}
	return BillingLink{URL: s.billingURL + "?" + q.Encode(), ExpiresAt: exp}, nil
}
