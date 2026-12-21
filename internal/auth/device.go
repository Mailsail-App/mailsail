package auth

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// DeviceKeyPrefix marks the keys phone and desktop apps sign in with.
const DeviceKeyPrefix = "msdk_"

// PairingTTL is how long a sign-in QR code works.
const PairingTTL = 5 * time.Minute

// Device platforms.
var devicePlatforms = []string{"ios", "android", "macos"}

// ErrInvalidPairing is returned for unknown, used and expired codes alike.
var ErrInvalidPairing = apperr.New(http.StatusUnauthorized, "invalid_pairing_code", "This code has expired or was already used. Show a new one in the web app.")

// DeviceInput describes the app signing in.
type DeviceInput struct {
	Name       string `json:"name"`
	Platform   string `json:"platform"`
	Model      string `json:"model"`
	AppVersion string `json:"app_version"`
}

// Device is a signed-in app.
type Device struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Platform   string     `json:"platform"`
	Model      string     `json:"model"`
	AppVersion string     `json:"app_version"`
	Push       bool       `json:"push"`
	Current    bool       `json:"current,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

type deviceData struct {
	Platform   string `json:"platform"`
	Model      string `json:"model,omitempty"`
	AppVersion string `json:"app_version,omitempty"`
}

// DeviceSignIn is what a device gets on signing in: its key (shown once)
// and who it signed in as.
type DeviceSignIn struct {
	Token  string `json:"token"`
	Device Device `json:"device"`
	UserID uuid.UUID
	Email  string
}

func (in *DeviceInput) clean() error {
	in.Platform = strings.ToLower(strings.TrimSpace(in.Platform))
	ok := false
	for _, p := range devicePlatforms {
		ok = ok || in.Platform == p
	}
	if !ok {
		return apperr.Invalid("invalid_platform", "The platform must be ios, android or macos.")
	}
	in.Model = strings.TrimSpace(in.Model)
	in.AppVersion = strings.TrimSpace(in.AppVersion)
	if utf8.RuneCountInString(in.Model) > 100 || utf8.RuneCountInString(in.AppVersion) > 40 {
		return apperr.Invalid("invalid_device", "The device model or app version is too long.")
	}
	fallback := in.Model
	if fallback == "" {
		fallback = in.Platform
	}
	name, err := cleanName(in.Name, fallback)
	if err != nil {
		return err
	}
	in.Name = name
	return nil
}

// newDeviceKey returns a 256-bit random device key.
func newDeviceKey() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return DeviceKeyPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

// newPairingCode returns a 160-bit random code, short enough for a QR code.
func newPairingCode() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)), nil
}

// LoginDevice signs an app in with a password (and TOTP code, when the
// account uses one) and returns a device key.
func (s *Service) LoginDevice(ctx context.Context, email, password, code string, in DeviceInput, m Meta) (DeviceSignIn, error) {
	if err := in.clean(); err != nil {
		return DeviceSignIn{}, err
	}
	user, counter, err := s.checkLogin(ctx, email, password, code, m)
	if err != nil {
		return DeviceSignIn{}, err
	}
	// The app could do nothing with the key until two-step sign-in is set
	// up, so say so now.
	if err := s.CheckSecondFactor(ctx, &Identity{UserID: user.ID, TenantID: user.TenantID, Email: user.Email,
		Role: user.Role, TOTPEnabled: user.TotpEnabledAt != nil}); err != nil {
		return DeviceSignIn{}, err
	}
	var out DeviceSignIn
	err = s.store.Tenant(ctx, user.TenantID, func(q *dbgen.Queries) error {
		if err := advanceTOTP(ctx, q, user.ID, counter); err != nil {
			return err
		}
		var err error
		out, err = s.createDevice(ctx, q, user, in, m, "password")
		return err
	})
	if errors.Is(err, errTOTPReplay) {
		return DeviceSignIn{}, s.loginFailed(ctx, user, m, "totp_replay")
	}
	return out, err
}

func (s *Service) createDevice(ctx context.Context, q *dbgen.Queries, user dbgen.User, in DeviceInput, m Meta, method string) (DeviceSignIn, error) {
	secret, err := newDeviceKey()
	if err != nil {
		return DeviceSignIn{}, err
	}
	data, _ := json.Marshal(deviceData{Platform: in.Platform, Model: in.Model, AppVersion: in.AppVersion})
	row, err := q.CreateCredential(ctx, dbgen.CreateCredentialParams{
		ID: uuid.Must(uuid.NewV7()), TenantID: user.TenantID, UserID: user.ID,
		Kind: KindDeviceKey, Name: in.Name, SecretHash: hashToken(secret), Scopes: []string{}, Data: data,
	})
	if err != nil {
		return DeviceSignIn{}, err
	}
	if err := audit.Record(ctx, q, audit.Entry{
		TenantID: user.TenantID, ActorID: &user.ID, Action: audit.DeviceSignIn, Target: row.ID.String(),
		Detail: map[string]any{"name": in.Name, "platform": in.Platform, "method": method}, IP: m.IP,
	}); err != nil {
		return DeviceSignIn{}, err
	}
	return DeviceSignIn{Token: secret, Device: deviceOf(row, false), UserID: user.ID, Email: user.Email}, nil
}

func deviceOf(c dbgen.Credential, push bool) Device {
	var d deviceData
	_ = json.Unmarshal(c.Data, &d)
	return Device{ID: c.ID, Name: c.Name, Platform: d.Platform, Model: d.Model, AppVersion: d.AppVersion,
		Push: push, CreatedAt: c.CreatedAt, LastUsedAt: c.LastUsedAt}
}

// CreatePairing makes a one-time code that signs a device in as the caller
// without a password; the web client shows it as a QR code.
func (s *Service) CreatePairing(ctx context.Context, id *Identity, m Meta) (code string, expires time.Time, err error) {
	if id.ViaKey() || id.DeviceID != uuid.Nil {
		return "", time.Time{}, apperr.ErrForbidden
	}
	code, err = newPairingCode()
	if err != nil {
		return "", time.Time{}, err
	}
	expires = s.now().Add(PairingTTL)
	err = s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		// One live code per user: a new QR code replaces the last.
		if _, err := tx.Exec(ctx, `DELETE FROM device_pairings WHERE user_id = $1`, id.UserID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO device_pairings (id, tenant_id, user_id, code_hash, expires_at) VALUES ($1, $2, $3, $4, $5)`,
			uuid.Must(uuid.NewV7()), id.TenantID, id.UserID, hashToken(code), expires); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.DevicePairing, IP: m.IP,
		})
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return code, expires, nil
}

// Pair signs a device in with a code from CreatePairing. Each code works
// once.
func (s *Service) Pair(ctx context.Context, code string, in DeviceInput, m Meta) (DeviceSignIn, error) {
	if s.failures.Exceeded(m.IP) {
		return DeviceSignIn{}, ErrRateLimited
	}
	if err := in.clean(); err != nil {
		return DeviceSignIn{}, err
	}
	var tenantID, userID uuid.UUID
	var expires time.Time
	// Looked up across tenants: the code is all the caller has.
	err := s.store.Pool().QueryRow(ctx, `DELETE FROM device_pairings WHERE code_hash = $1 RETURNING tenant_id, user_id, expires_at`,
		hashToken(strings.ToLower(strings.TrimSpace(code)))).Scan(&tenantID, &userID, &expires)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !s.now().Before(expires)) {
		s.failures.Add(m.IP)
		return DeviceSignIn{}, ErrInvalidPairing
	}
	if err != nil {
		return DeviceSignIn{}, err
	}
	var user dbgen.User
	err = s.store.System(ctx, func(q *dbgen.Queries) error {
		var err error
		if user, err = q.GetUser(ctx, userID); err != nil {
			return err
		}
		tenant, err := q.GetTenant(ctx, tenantID)
		if err != nil {
			return err
		}
		if user.Status != "active" || !TenantOpen(tenant.Status) {
			return ErrSuspended
		}
		return nil
	})
	var out DeviceSignIn
	if err == nil {
		err = s.store.Tenant(ctx, tenantID, func(q *dbgen.Queries) error {
			var err error
			out, err = s.createDevice(ctx, q, user, in, m, "pairing")
			return err
		})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return DeviceSignIn{}, ErrInvalidPairing
	}
	return out, err
}

// ListDevices lists the caller's signed-in apps.
func (s *Service) ListDevices(ctx context.Context, id *Identity) ([]Device, error) {
	out := []Device{}
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT c.id, c.name, c.data, c.created_at, c.last_used_at, p.id IS NOT NULL
			FROM credentials c LEFT JOIN push_registrations p ON p.credential_id = c.id
			WHERE c.user_id = $1 AND c.kind = $2
			ORDER BY c.created_at DESC`, id.UserID, KindDeviceKey)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c dbgen.Credential
			var push bool
			if err := rows.Scan(&c.ID, &c.Name, &c.Data, &c.CreatedAt, &c.LastUsedAt, &push); err != nil {
				return err
			}
			d := deviceOf(c, push)
			d.Current = c.ID == id.DeviceID
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

// RevokeDevice signs one of the caller's devices out: its key stops working
// at once and its push registration goes with it.
func (s *Service) RevokeDevice(ctx context.Context, id *Identity, deviceID uuid.UUID, m Meta) error {
	return s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		n, err := q.DeleteUserCredential(ctx, dbgen.DeleteUserCredentialParams{ID: deviceID, UserID: id.UserID, Kind: KindDeviceKey})
		if err != nil {
			return err
		}
		if n == 0 {
			return apperr.ErrNotFound
		}
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.DeviceRevoke, Target: deviceID.String(), IP: m.IP,
		})
	})
}
