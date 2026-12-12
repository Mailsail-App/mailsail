package api

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/mailsail-app/mailsail/internal/apperr"
)

type mtaSTSModeBody struct {
	Mode string `json:"mode"`
}

type cloudflareStartRequest struct {
	// Replace removes records of the same kind with other values, moving
	// the domain's mail to Mailsail.
	Replace bool `json:"replace,omitempty"`
}

type cloudflareStart struct {
	// URL is where to send the admin's browser.
	URL string `json:"url"`
}

// pageURL is a page of the web app at the address the request came to:
// the public one, or a workspace's own on a hosted install.
func (a *app) pageURL(r *http.Request, path string) string {
	base := a.d.PublicURL.Scheme + "://" + a.d.PublicURL.Host
	if r.Host != a.d.PublicURL.Host && a.d.Tenants != nil && a.d.Tenants.IsWorkspaceHost(r.Host) {
		base = a.d.PublicURL.Scheme + "://" + r.Host
	}
	return base + path
}

// cloudflareCallback is where Cloudflare sends the admin back. It adds the
// records and returns to the domain's page with what happened in the query:
// cloudflare=done&added=N&present=N&kept=N&replaced=N&failed=N, or
// cloudflare_error=code.
func (a *app) cloudflareCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	code := q.Get("code")
	if e := q.Get("error"); e != "" {
		code = "" // denied at Cloudflare
	}
	res, err := a.d.Domains.CloudflareFinish(r.Context(), q.Get("state"), code, a.meta(r))
	back := res.Return
	if back == "" {
		back = a.d.PublicURL.Scheme + "://" + a.d.PublicURL.Host + "/admin/domains"
	}
	v := url.Values{}
	if err != nil {
		a.d.Logger.WarnContext(r.Context(), "cloudflare setup", "domain_id", res.Domain, "error", err)
		c := apperr.CodeOf(err)
		if c == "" {
			c = "cloudflare_error"
		}
		v.Set("cloudflare_error", c)
	} else {
		v.Set("cloudflare", "done")
		for _, k := range []string{"added", "present", "kept", "replaced", "failed"} {
			v.Set(k, strconv.Itoa(res.Count(k)))
		}
	}
	http.Redirect(w, r, back+"?"+v.Encode(), http.StatusFound)
}
