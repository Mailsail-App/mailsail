package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/netguard"
)

// Web Push (RFC 8030) for the web app: the server sends straight to the
// browser's push service, with no relay. The payload is encrypted to the
// browser's own keys (RFC 8291, aes128gcm of RFC 8188), so the push service
// cannot read it, and the server identifies itself with VAPID (RFC 8292).

// vapidInfo derives the server's VAPID key from its master key, so the key
// survives restarts and needs no storage of its own.
const vapidInfo = "mailsail web push vapid v1"

// WebSubscription is what a browser sends to receive pushes: its
// PushSubscription, as PushSubscription.toJSON() gives it.
type WebSubscription struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		// P256DH is the browser's P-256 public key, base64url.
		P256DH string `json:"p256dh"`
		// Auth is the browser's 16-byte authentication secret, base64url.
		Auth string `json:"auth"`
	} `json:"keys"`
}

// WebPushInfo tells the web app how to subscribe.
type WebPushInfo struct {
	// Enabled is false when the server sends no web pushes.
	Enabled bool `json:"enabled"`
	// PublicKey is the server's VAPID key (applicationServerKey), base64url.
	PublicKey string `json:"public_key"`
	// Subscribed lists the endpoints this session is subscribed with.
	Subscribed []string `json:"subscribed"`
}

// WebPreview is the plaintext a browser gets: the preview, and the folder
// the message was filed in, to open it there.
type WebPreview struct {
	Preview
	// Folder is the folder's role (inbox, …) or, for the user's own
	// folders, its id.
	Folder string `json:"folder"`
}

// vapid is the server's Web Push identity.
type vapid struct {
	key     *ecdsa.PrivateKey
	public  []byte // uncompressed P-256 point
	subject string // mailto: or https: contact for push services
}

// DeriveVAPIDKey derives the server's P-256 VAPID key from its master key.
func DeriveVAPIDKey(master []byte) (*ecdsa.PrivateKey, error) {
	for i := range 16 {
		info := vapidInfo
		if i > 0 {
			info += " " + strconv.Itoa(i)
		}
		raw, err := hkdf.Key(sha256.New, master, nil, info, 32)
		if err != nil {
			return nil, err
		}
		// Almost every 32-byte string is a valid scalar; try again with
		// the next info string if not.
		if k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw); err == nil {
			return k, nil
		}
	}
	return nil, errors.New("push: cannot derive a VAPID key")
}

// SetWebPush turns Web Push on with the server's VAPID key; subject is how
// push services can reach the server's operator (its public https address
// or a mailto: address).
func (s *Service) SetWebPush(key *ecdsa.PrivateKey, subject string) error {
	pub, err := key.PublicKey.Bytes()
	if err != nil {
		return err
	}
	s.vapid = &vapid{key: key, public: pub, subject: subject}
	if s.webHTTP == nil {
		// Endpoints come from browsers: reach only public addresses.
		s.webHTTP = &http.Client{
			Timeout:   10 * time.Second,
			Transport: &http.Transport{DialContext: netguard.Dialer(5 * time.Second).DialContext, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 5 * time.Second},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return nil
}

// SetWebHTTPClient replaces the client used to reach push services (tests).
func (s *Service) SetWebHTTPClient(c *http.Client) { s.webHTTP = c }

// WebInfo answers the web app's question: may it subscribe, with which key,
// and is it already.
func (s *Service) WebInfo(ctx context.Context, id *auth.Identity) (WebPushInfo, error) {
	info := WebPushInfo{Enabled: s.vapid != nil, Subscribed: []string{}}
	if s.vapid == nil {
		return info, nil
	}
	info.PublicKey = base64.RawURLEncoding.EncodeToString(s.vapid.public)
	if id.SessionID == uuid.Nil {
		return info, nil
	}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT endpoint FROM web_push_subscriptions WHERE session_id = $1 ORDER BY created_at`, id.SessionID)
		if err != nil {
			return err
		}
		info.Subscribed, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return info, err
}

func webSessionOnly(id *auth.Identity) error {
	if id.SessionID == uuid.Nil {
		return apperr.New(http.StatusForbidden, "session_only", "Only the web app, signed in in a browser, receives web pushes.")
	}
	return nil
}

// Subscribe records where to push the calling browser.
func (s *Service) Subscribe(ctx context.Context, id *auth.Identity, in WebSubscription) error {
	if err := webSessionOnly(id); err != nil {
		return err
	}
	if s.vapid == nil {
		return apperr.New(http.StatusConflict, "push_disabled", "Push notifications are turned off on this server.")
	}
	u, err := url.Parse(in.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(in.Endpoint) > 2048 {
		return apperr.Invalid("invalid_endpoint", "The push endpoint must be an https:// address.")
	}
	p256dh, err := decodeB64URL(in.Keys.P256DH)
	if err == nil {
		_, err = ecdh.P256().NewPublicKey(p256dh)
	}
	if err != nil {
		return apperr.Invalid("invalid_public_key", "The p256dh key must be an uncompressed P-256 point, base64url.")
	}
	secret, err := decodeB64URL(in.Keys.Auth)
	if err != nil || len(secret) != 16 {
		return apperr.Invalid("invalid_auth", "The auth secret must be 16 bytes, base64url.")
	}
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO web_push_subscriptions (id, tenant_id, user_id, session_id, endpoint, p256dh, auth)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (session_id, endpoint) DO UPDATE SET p256dh = EXCLUDED.p256dh, auth = EXCLUDED.auth, updated_at = now()`,
			uuid.Must(uuid.NewV7()), id.TenantID, id.UserID, id.SessionID, in.Endpoint, p256dh, secret)
		return err
	})
}

// Unsubscribe stops pushes to the calling browser: to one endpoint, or to
// every one of the session's when endpoint is empty.
func (s *Service) Unsubscribe(ctx context.Context, id *auth.Identity, endpoint string) error {
	if err := webSessionOnly(id); err != nil {
		return err
	}
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM web_push_subscriptions WHERE session_id = $1 AND ($2 = '' OR endpoint = $2)`, id.SessionID, endpoint)
		return err
	})
}

type webTarget struct {
	id       uuid.UUID
	endpoint string
	p256dh   []byte
	auth     []byte
}

// sendWeb encrypts plain to the browser and posts it to its push service.
func (s *Service) sendWeb(ctx context.Context, t webTarget, plain []byte, messageID uuid.UUID) error {
	body, err := EncryptWebPush(t.p256dh, t.auth, plain)
	if err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}
	u, err := url.Parse(t.endpoint)
	if err != nil {
		return errGone
	}
	jwt, err := s.vapid.token(u.Scheme+"://"+u.Host, s.now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, bytes.NewReader(body))
	if err != nil {
		return errGone
	}
	h := req.Header
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Encoding", "aes128gcm")
	h.Set("TTL", strconv.Itoa(24*3600))
	h.Set("Urgency", "high")
	// A newer push with the same topic replaces one still waiting.
	h.Set("Topic", strings.ReplaceAll(messageID.String(), "-", ""))
	h.Set("Authorization", "vapid t="+jwt+", k="+base64.RawURLEncoding.EncodeToString(s.vapid.public))
	res, err := s.webHTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	switch {
	case res.StatusCode == http.StatusGone || res.StatusCode == http.StatusNotFound:
		return errGone
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return nil
	case res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusUnauthorized:
		// The subscription was made for another VAPID key (the master key
		// changed): the browser must subscribe again.
		return errGone
	default:
		return fmt.Errorf("push service answered %d", res.StatusCode)
	}
}

// token is a VAPID JWT (RFC 8292) for one push service.
func (v *vapid) token(audience string, now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": audience, "exp": now.Add(12 * time.Hour).Unix(), "sub": v.subject})
	signing := header + "." + enc.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	r, sv, err := ecdsa.Sign(rand.Reader, v.key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	sv.FillBytes(sig[32:])
	return signing + "." + enc.EncodeToString(sig), nil
}

// webRecordSize is the record size the payload is encrypted with; one
// record holds every payload the server sends.
const webRecordSize = 4096

// EncryptWebPush encrypts plain for a browser (RFC 8291) as one aes128gcm
// record (RFC 8188).
func EncryptWebPush(p256dh, authSecret, plain []byte) ([]byte, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	local, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return encryptWebPush(p256dh, authSecret, plain, salt, local)
}

func encryptWebPush(p256dh, authSecret, plain, salt []byte, local *ecdh.PrivateKey) ([]byte, error) {
	if len(plain)+1+16 > webRecordSize {
		return nil, errors.New("payload too large")
	}
	ua, err := ecdh.P256().NewPublicKey(p256dh)
	if err != nil {
		return nil, err
	}
	shared, err := local.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := local.PublicKey().Bytes()
	gcm, nonce, err := webPushKeys(shared, authSecret, p256dh, asPublic, salt)
	if err != nil {
		return nil, err
	}
	// The last (and only) record ends with the delimiter 0x02.
	record := append(append([]byte{}, plain...), 0x02)
	out := make([]byte, 0, 16+4+1+len(asPublic)+len(record)+gcm.Overhead())
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, webRecordSize)
	out = append(out, byte(len(asPublic)))
	out = append(out, asPublic...)
	return gcm.Seal(out, nonce, record, nil), nil
}

// OpenWebPush decrypts what EncryptWebPush made, as the browser does
// (tests).
func OpenWebPush(priv *ecdh.PrivateKey, authSecret, body []byte) ([]byte, error) {
	if len(body) < 21 {
		return nil, errors.New("too short")
	}
	salt, idLen := body[:16], int(body[20])
	if len(body) < 21+idLen {
		return nil, errors.New("too short")
	}
	asPublic, ct := body[21:21+idLen], body[21+idLen:]
	as, err := ecdh.P256().NewPublicKey(asPublic)
	if err != nil {
		return nil, err
	}
	shared, err := priv.ECDH(as)
	if err != nil {
		return nil, err
	}
	gcm, nonce, err := webPushKeys(shared, authSecret, priv.PublicKey().Bytes(), asPublic, salt)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, err
	}
	i := bytes.LastIndexByte(plain, 0x02)
	if i < 0 || bytes.ContainsFunc(plain[i+1:], func(r rune) bool { return r != 0 }) {
		return nil, errors.New("no record delimiter")
	}
	return plain[:i], nil
}

// webPushKeys derives the content key and nonce (RFC 8291 section 3.4).
func webPushKeys(shared, authSecret, uaPublic, asPublic, salt []byte) (cipher.AEAD, []byte, error) {
	keyInfo := append(append([]byte("WebPush: info\x00"), uaPublic...), asPublic...)
	ikm, err := hkdf.Key(sha256.New, shared, authSecret, string(keyInfo), 32)
	if err != nil {
		return nil, nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	return gcm, nonce, err
}

func decodeB64URL(s string) ([]byte, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "=")
	s = strings.NewReplacer("+", "-", "/", "_").Replace(s)
	return base64.RawURLEncoding.DecodeString(s)
}
