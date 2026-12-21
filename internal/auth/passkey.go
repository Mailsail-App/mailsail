package auth

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// Passkey ceremonies have two steps. The server keeps no state between them:
// Begin* returns the ceremony state sealed under the master key, the client
// holds it (in an HttpOnly cookie) and hands it back to Finish*.

const (
	ceremonyTTL       = 5 * time.Minute
	purposePasskeyReg = "webauthn:register:"
	purposePasskeyIn  = "webauthn:login"
)

var errPasskey = apperr.Invalid("passkey_failed", "The passkey could not be verified. Try again.")

type waUser struct {
	id    uuid.UUID
	email string
	name  string
	creds []webauthn.Credential
}

func (u *waUser) WebAuthnID() []byte   { return u.id[:] }
func (u *waUser) WebAuthnName() string { return u.email }
func (u *waUser) WebAuthnDisplayName() string {
	if u.name != "" {
		return u.name
	}
	return u.email
}
func (u *waUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

type ceremony struct {
	Session webauthn.SessionData `json:"s"`
	Expires time.Time            `json:"e"`
}

func (s *Service) sealCeremony(session *webauthn.SessionData, purpose string) ([]byte, error) {
	raw, err := json.Marshal(ceremony{Session: *session, Expires: s.now().Add(ceremonyTTL)})
	if err != nil {
		return nil, err
	}
	return s.box.Seal(raw, purpose)
}

func (s *Service) openCeremony(state []byte, purpose string) (*webauthn.SessionData, error) {
	raw, err := s.box.Open(state, purpose)
	if err != nil {
		return nil, errPasskey
	}
	var c ceremony
	if err := json.Unmarshal(raw, &c); err != nil || s.now().After(c.Expires) {
		return nil, errPasskey
	}
	return &c.Session, nil
}

func passkeysOf(rows []dbgen.Credential) ([]webauthn.Credential, error) {
	out := make([]webauthn.Credential, 0, len(rows))
	for _, r := range rows {
		var c webauthn.Credential
		if err := json.Unmarshal(r.Data, &c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// BeginPasskeyRegistration starts adding a passkey to the caller's account.
func (s *Service) BeginPasskeyRegistration(ctx context.Context, id *Identity) (*protocol.CredentialCreation, []byte, error) {
	var rows []dbgen.Credential
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) (err error) {
		rows, err = q.ListUserCredentials(ctx, dbgen.ListUserCredentialsParams{UserID: id.UserID, Kind: KindPasskey})
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	creds, err := passkeysOf(rows)
	if err != nil {
		return nil, nil, err
	}
	user := &waUser{id: id.UserID, email: id.Email, name: id.DisplayName, creds: creds}
	exclude := make([]protocol.CredentialDescriptor, 0, len(creds))
	for _, c := range creds {
		exclude = append(exclude, c.Descriptor())
	}
	options, session, err := s.wa.BeginRegistration(user, webauthn.WithExclusions(exclude))
	if err != nil {
		return nil, nil, err
	}
	state, err := s.sealCeremony(session, purposePasskeyReg+id.UserID.String())
	if err != nil {
		return nil, nil, err
	}
	return options, state, nil
}

// FinishPasskeyRegistration verifies the browser's response and stores the
// new passkey.
func (s *Service) FinishPasskeyRegistration(ctx context.Context, id *Identity, state []byte, name string, response []byte, m Meta) (CredentialInfo, error) {
	var info CredentialInfo
	name, err := cleanName(name, "Passkey")
	if err != nil {
		return info, err
	}
	session, err := s.openCeremony(state, purposePasskeyReg+id.UserID.String())
	if err != nil {
		return info, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return info, errPasskey
	}
	cred, err := s.wa.CreateCredential(&waUser{id: id.UserID, email: id.Email, name: id.DisplayName}, *session, parsed)
	if err != nil {
		return info, errPasskey
	}
	data, err := json.Marshal(cred)
	if err != nil {
		return info, err
	}
	err = s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		row, err := q.CreateCredential(ctx, dbgen.CreateCredentialParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: id.TenantID, UserID: id.UserID,
			Kind: KindPasskey, Name: name, Scopes: []string{}, ExternalID: cred.ID, Data: data,
		})
		if err != nil {
			if apperr.IsUniqueViolation(err) {
				return apperr.Conflict("passkey_exists", "This passkey is already registered.")
			}
			return err
		}
		info = credentialInfos([]dbgen.Credential{row})[0]
		return audit.Record(ctx, q, audit.Entry{
			TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.PasskeyAdd,
			Target: row.ID.String(), Detail: map[string]any{"name": name}, IP: m.IP,
		})
	})
	return info, err
}

// BeginPasskeyLogin starts a sign-in with a discoverable passkey: the user
// does not type an email, the authenticator names the account.
func (s *Service) BeginPasskeyLogin(_ context.Context) (*protocol.CredentialAssertion, []byte, error) {
	options, session, err := s.wa.BeginDiscoverableLogin()
	if err != nil {
		return nil, nil, err
	}
	state, err := s.sealCeremony(session, purposePasskeyIn)
	if err != nil {
		return nil, nil, err
	}
	return options, state, nil
}

// FinishPasskeyLogin verifies the assertion and returns a new session token.
// A passkey with user verification is two factors in one, so no TOTP code is
// asked for.
func (s *Service) FinishPasskeyLogin(ctx context.Context, state, response []byte, m Meta) (string, error) {
	if s.failures.Exceeded(m.IP) {
		return "", ErrRateLimited
	}
	token, err := s.finishPasskeyLogin(ctx, state, response, m)
	if errors.Is(err, ErrInvalidCredentials) {
		s.failures.Add(m.IP)
	}
	return token, err
}

func (s *Service) finishPasskeyLogin(ctx context.Context, state, response []byte, m Meta) (string, error) {
	session, err := s.openCeremony(state, purposePasskeyIn)
	if err != nil {
		return "", ErrInvalidCredentials
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return "", ErrInvalidCredentials
	}

	var user dbgen.User
	var row dbgen.Credential
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		userID, err := uuid.FromBytes(userHandle)
		if err != nil {
			return nil, err
		}
		err = s.store.System(ctx, func(q *dbgen.Queries) (err error) {
			if row, err = q.GetCredentialByExternalID(ctx, rawID); err != nil {
				return err
			}
			if row.UserID != userID {
				return pgx.ErrNoRows
			}
			user, err = q.GetUser(ctx, userID)
			return err
		})
		if err != nil {
			return nil, err
		}
		creds, err := passkeysOf([]dbgen.Credential{row})
		if err != nil {
			return nil, err
		}
		return &waUser{id: user.ID, email: user.Email, name: user.DisplayName, creds: creds}, nil
	}
	_, cred, err := s.wa.ValidatePasskeyLogin(handler, *session, parsed)
	if err != nil {
		return "", ErrInvalidCredentials
	}
	if cred.Authenticator.CloneWarning {
		// The signature counter went backwards: the passkey may have been copied.
		return "", ErrInvalidCredentials
	}
	if err := s.mustUseSSO(ctx, user); err != nil {
		return "", err
	}
	if user.Status != "active" {
		return "", ErrSuspended
	}
	data, err := json.Marshal(cred)
	if err != nil {
		return "", err
	}
	var token string
	err = s.store.Tenant(ctx, user.TenantID, func(q *dbgen.Queries) error {
		if err := q.UpdateCredentialData(ctx, dbgen.UpdateCredentialDataParams{ID: row.ID, Data: data}); err != nil {
			return err
		}
		token, err = s.createSession(ctx, q, user.TenantID, user.ID, m, "passkey")
		return err
	})
	return token, err
}
