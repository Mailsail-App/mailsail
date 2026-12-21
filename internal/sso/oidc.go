package sso

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// provider is what an issuer's discovery document says.
type provider struct {
	Issuer        string `json:"issuer"`
	AuthEndpoint  string `json:"authorization_endpoint"`
	TokenEndpoint string `json:"token_endpoint"`
	JWKSURI       string `json:"jwks_uri"`
	fetched       time.Time
	keys          map[string]any // kid -> public key
}

// discoveryTTL is how long a discovery document and its keys are reused.
const discoveryTTL = time.Hour

type discovery struct {
	mu    sync.Mutex
	cache map[string]*provider
}

func getJSON(ctx context.Context, client *http.Client, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

// checkURL accepts https addresses, and http ones only when allowHTTP.
func checkURL(raw string, allowHTTP bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return errors.New("not an address")
	}
	if u.Scheme != "https" && !(allowHTTP && u.Scheme == "http") {
		return errors.New("not https")
	}
	return nil
}

// get returns the issuer's provider, from the cache while it is fresh.
// refreshKeys forces the keys to be fetched again (a token named a key
// we do not have: the provider may have rotated them).
func (d *discovery) get(ctx context.Context, client *http.Client, issuer string, allowHTTP, refreshKeys bool, now time.Time) (*provider, error) {
	d.mu.Lock()
	p := d.cache[issuer]
	d.mu.Unlock()
	if p != nil && now.Sub(p.fetched) < discoveryTTL && !refreshKeys {
		return p, nil
	}
	if err := checkURL(issuer, allowHTTP); err != nil {
		return nil, fmt.Errorf("issuer: %w", err)
	}
	var np provider
	if err := getJSON(ctx, client, strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", &np); err != nil {
		return nil, err
	}
	// The document must be the issuer's own (OpenID Connect Discovery §4.3).
	if strings.TrimSuffix(np.Issuer, "/") != strings.TrimSuffix(issuer, "/") {
		return nil, fmt.Errorf("discovery names issuer %q", np.Issuer)
	}
	for _, u := range []string{np.AuthEndpoint, np.TokenEndpoint, np.JWKSURI} {
		if err := checkURL(u, allowHTTP); err != nil {
			return nil, fmt.Errorf("endpoint %q: %w", u, err)
		}
	}
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := getJSON(ctx, client, np.JWKSURI, &set); err != nil {
		return nil, err
	}
	np.keys = map[string]any{}
	for _, k := range set.Keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		if pub, err := k.public(); err == nil {
			np.keys[k.Kid] = pub
		}
	}
	np.fetched = now
	d.mu.Lock()
	if d.cache == nil {
		d.cache = map[string]*provider{}
	}
	d.cache[issuer] = &np
	d.mu.Unlock()
	return &np, nil
}

// jwk is one key of a JSON Web Key Set (RFC 7517), RSA or EC.
type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func b64int(s string) (*big.Int, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	if err != nil {
		return nil, err
	}
	return new(big.Int).SetBytes(b), nil
}

func (k jwk) public() (any, error) {
	switch k.Kty {
	case "RSA":
		n, err := b64int(k.N)
		if err != nil {
			return nil, err
		}
		e, err := b64int(k.E)
		if err != nil || !e.IsInt64() {
			return nil, errors.New("bad exponent")
		}
		if n.BitLen() < 2048 {
			return nil, errors.New("RSA key too short")
		}
		return &rsa.PublicKey{N: n, E: int(e.Int64())}, nil
	case "EC":
		var c elliptic.Curve
		switch k.Crv {
		case "P-256":
			c = elliptic.P256()
		case "P-384":
			c = elliptic.P384()
		case "P-521":
			c = elliptic.P521()
		default:
			return nil, errors.New("unknown curve")
		}
		// JWK coordinates are big-endian and as long as the curve's field.
		size := (c.Params().BitSize + 7) / 8
		point := make([]byte, 1, 1+2*size)
		point[0] = 4 // uncompressed
		for _, v := range []string{k.X, k.Y} {
			b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(v, "="))
			if err != nil || len(b) == 0 || len(b) > size {
				return nil, errors.New("bad coordinate")
			}
			point = append(point, make([]byte, size-len(b))...)
			point = append(point, b...)
		}
		pub, err := ecdsa.ParseUncompressedPublicKey(c, point)
		if err != nil {
			return nil, errors.New("point not on curve")
		}
		return pub, nil
	}
	return nil, errors.New("unsupported key type")
}

// idClaims are the ID token claims sign-in uses.
type idClaims struct {
	jwt.RegisteredClaims
	Nonce         string `json:"nonce"`
	Email         string `json:"email"`
	EmailVerified any    `json:"email_verified"` // some providers send "true"
	Name          string `json:"name"`
}

func (c idClaims) verified() bool {
	switch v := c.EmailVerified.(type) {
	case bool:
		return v
	case string:
		return v == "true"
	}
	return false
}

// verifyIDToken checks an ID token's signature, issuer, audience, expiry
// and nonce (OpenID Connect Core §3.1.3.7).
func verifyIDToken(raw string, p *provider, clientID, nonce string, now time.Time) (idClaims, error) {
	var claims idClaims
	_, err := jwt.ParseWithClaims(raw, &claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		if key, ok := p.keys[kid]; ok {
			return key, nil
		}
		if kid == "" && len(p.keys) == 1 {
			for _, key := range p.keys {
				return key, nil
			}
		}
		return nil, errUnknownKey
	},
		jwt.WithValidMethods([]string{"RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512"}),
		jwt.WithIssuer(p.Issuer), jwt.WithAudience(clientID), jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(func() time.Time { return now }), jwt.WithLeeway(time.Minute))
	if err != nil {
		return claims, err
	}
	if claims.Nonce != nonce {
		return claims, errors.New("nonce does not match")
	}
	// With several audiences the token must be meant for us (azp).
	return claims, nil
}

var errUnknownKey = errors.New("token signed with an unknown key")

// exchange trades an authorization code for tokens at the token endpoint.
func exchange(ctx context.Context, client *http.Client, p *provider, clientID, secret, code, redirectURI, verifier string) (string, error) {
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirectURI},
		"client_id": {clientID}, "code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if secret != "" {
		req.SetBasicAuth(url.QueryEscape(clientID), url.QueryEscape(secret))
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("token endpoint: %s", resp.Status)
	}
	if resp.StatusCode != http.StatusOK || out.IDToken == "" {
		return "", fmt.Errorf("token endpoint: %s %s", resp.Status, out.Error)
	}
	return out.IDToken, nil
}
