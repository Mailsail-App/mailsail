package sso

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/audit"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
	"github.com/mailsail-app/mailsail/internal/events"
	"github.com/mailsail-app/mailsail/internal/mail/directory"
)

// SCIM schema URNs (RFC 7643, 7644).
const (
	schemaUser    = "urn:ietf:params:scim:schemas:core:2.0:User"
	schemaGroup   = "urn:ietf:params:scim:schemas:core:2.0:Group"
	schemaList    = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	schemaError   = "urn:ietf:params:scim:api:messages:2.0:Error"
	schemaPatch   = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
	schemaSPC     = "urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"
	scimMediaType = "application/scim+json"
	tokenPrefix   = "mssc_"
)

// SetDirectory gives provisioning the groups it manages.
func (s *Service) SetDirectory(d *directory.Service) { s.dir = d }

// RotateSCIMToken makes a new provisioning token, replacing any other; it
// is shown only now. Single sign-on must be set up first.
func (s *Service) RotateSCIMToken(ctx context.Context, id *auth.Identity, m auth.Meta) (string, Settings, error) {
	token := tokenPrefix + random()
	sum := sha256.Sum256([]byte(token))
	var out *row
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE sso_settings SET scim_token_hash = $1, scim_token_hint = $2, updated_at = now()`, sum[:], token[len(token)-4:])
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.Conflict("sso_not_set_up", "Set up single sign-on first.")
		}
		if out, err = load(ctx, tx); err != nil {
			return err
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, ActorID: &id.UserID, Action: audit.SCIMToken, IP: m.IP})
	})
	return token, s.view(out), err
}

// RevokeSCIMToken turns provisioning off.
func (s *Service) RevokeSCIMToken(ctx context.Context, id *auth.Identity, m auth.Meta) error {
	return s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE sso_settings SET scim_token_hash = NULL, scim_token_hint = '', updated_at = now() WHERE scim_token_hash IS NOT NULL`)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.ErrNotFound
		}
		return audit.Record(ctx, dbgen.New(tx), audit.Entry{TenantID: id.TenantID, Action: audit.SCIMTokenRevoke, ActorID: &id.UserID, IP: m.IP})
	})
}

// scimError is a SCIM error response.
type scimError struct {
	status   int
	scimType string
	detail   string
}

func (e *scimError) Error() string { return e.detail }

func scimErr(status int, scimType, format string, args ...any) *scimError {
	return &scimError{status: status, scimType: scimType, detail: fmt.Sprintf(format, args...)}
}

func writeSCIM(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", scimMediaType)
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func (s *Service) writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var se *scimError
	var ae *apperr.Error
	switch {
	case errors.As(err, &se):
	case errors.Is(err, apperr.ErrNotFound) || errors.Is(err, pgx.ErrNoRows):
		se = scimErr(http.StatusNotFound, "", "Not found.")
	case errors.As(err, &ae):
		scimType := ""
		if ae.Status == http.StatusConflict {
			scimType = "uniqueness"
		}
		se = scimErr(ae.Status, scimType, "%s", ae.Message)
	default:
		s.logger.ErrorContext(r.Context(), "scim request failed", "path", r.URL.Path, "error", err)
		se = scimErr(http.StatusInternalServerError, "", "Internal error.")
	}
	body := map[string]any{"schemas": []string{schemaError}, "status": strconv.Itoa(se.status), "detail": se.detail}
	if se.scimType != "" {
		body["scimType"] = se.scimType
	}
	writeSCIM(w, se.status, body)
}

// tenantForToken resolves a provisioning token.
func (s *Service) tenantForToken(ctx context.Context, header string) (uuid.UUID, error) {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || !strings.HasPrefix(token, tokenPrefix) || len(token) > 200 {
		return uuid.Nil, scimErr(http.StatusUnauthorized, "", "A provisioning token is required.")
	}
	sum := sha256.Sum256([]byte(token))
	var tenantID uuid.UUID
	err := s.store.Pool().QueryRow(ctx, `SELECT s.tenant_id FROM sso_settings s JOIN tenants t ON t.id = s.tenant_id
		WHERE s.scim_token_hash = $1 AND t.status = 'active'`, sum[:]).Scan(&tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, scimErr(http.StatusUnauthorized, "", "The provisioning token is not valid.")
	}
	return tenantID, err
}

type scimCtx struct{}

// SCIMHandler serves SCIM 2.0 at the path it is mounted on (/scim/v2).
func (s *Service) SCIMHandler(clientIP func(*http.Request) string) http.Handler {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			tenantID, err := s.tenantForToken(req.Context(), req.Header.Get("Authorization"))
			if err != nil {
				s.writeErr(w, req, err)
				return
			}
			req.Body = http.MaxBytesReader(w, req.Body, 1<<20)
			next.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), scimCtx{}, tenantID)))
		})
	})
	h := func(fn func(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, m auth.Meta) error) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			m := auth.Meta{IP: clientIP(req), UserAgent: req.UserAgent()}
			if err := fn(w, req, req.Context().Value(scimCtx{}).(uuid.UUID), m); err != nil {
				s.writeErr(w, req, err)
			}
		}
	}
	r.Get("/ServiceProviderConfig", h(func(w http.ResponseWriter, _ *http.Request, _ uuid.UUID, _ auth.Meta) error {
		writeSCIM(w, 200, map[string]any{
			"schemas": []string{schemaSPC}, "patch": map[string]bool{"supported": true}, "bulk": map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
			"filter": map[string]any{"supported": true, "maxResults": maxPage}, "changePassword": map[string]bool{"supported": false},
			"sort": map[string]bool{"supported": false}, "etag": map[string]bool{"supported": false},
			"authenticationSchemes": []map[string]any{{"type": "oauthbearertoken", "name": "Bearer token", "description": "The provisioning token from Admin → Single sign-on.", "primary": true}},
		})
		return nil
	}))
	r.Get("/ResourceTypes", h(func(w http.ResponseWriter, _ *http.Request, _ uuid.UUID, _ auth.Meta) error {
		writeSCIM(w, 200, listResponse([]any{
			map[string]any{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, "id": "User", "name": "User", "endpoint": "/Users", "schema": schemaUser},
			map[string]any{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, "id": "Group", "name": "Group", "endpoint": "/Groups", "schema": schemaGroup},
		}, 2, 1))
		return nil
	}))
	r.Get("/Schemas", h(func(w http.ResponseWriter, _ *http.Request, _ uuid.UUID, _ auth.Meta) error {
		writeSCIM(w, 200, listResponse([]any{
			map[string]any{"id": schemaUser, "name": "User"}, map[string]any{"id": schemaGroup, "name": "Group"},
		}, 2, 1))
		return nil
	}))
	r.Get("/Users", h(s.listUsers))
	r.Post("/Users", h(s.createUser))
	r.Get("/Users/{id}", h(s.getUser))
	r.Put("/Users/{id}", h(s.replaceUser))
	r.Patch("/Users/{id}", h(s.patchUser))
	r.Delete("/Users/{id}", h(s.deleteUser))
	r.Get("/Groups", h(s.listGroups))
	r.Post("/Groups", h(s.createGroup))
	r.Get("/Groups/{id}", h(s.getGroup))
	r.Put("/Groups/{id}", h(s.replaceGroup))
	r.Patch("/Groups/{id}", h(s.patchGroup))
	r.Delete("/Groups/{id}", h(s.deleteGroup))
	return r
}

const maxPage = 200

func listResponse(items []any, total, start int) map[string]any {
	if items == nil {
		items = []any{}
	}
	return map[string]any{"schemas": []string{schemaList}, "totalResults": total, "startIndex": start, "itemsPerPage": len(items), "Resources": items}
}

// page reads startIndex (1-based) and count.
func page(r *http.Request) (start, count int) {
	start, _ = strconv.Atoi(r.URL.Query().Get("startIndex"))
	if start < 1 {
		start = 1
	}
	count, err := strconv.Atoi(r.URL.Query().Get("count"))
	if err != nil || count < 0 || count > maxPage {
		count = 100
	}
	return start, count
}

// filter reads a filter of the form `attribute eq "value"`, the one
// identity providers use to find a resource before creating it.
func filter(r *http.Request, allowed map[string]string) (column, value string, err error) {
	f := strings.TrimSpace(r.URL.Query().Get("filter"))
	if f == "" {
		return "", "", nil
	}
	parts := strings.SplitN(f, " ", 3)
	if len(parts) != 3 || !strings.EqualFold(parts[1], "eq") {
		return "", "", scimErr(http.StatusBadRequest, "invalidFilter", "Only `attribute eq \"value\"` filters are supported.")
	}
	column, ok := allowed[strings.ToLower(parts[0])]
	if !ok {
		return "", "", scimErr(http.StatusBadRequest, "invalidFilter", "Filtering on %s is not supported.", parts[0])
	}
	v, err := strconv.Unquote(parts[2])
	if err != nil {
		return "", "", scimErr(http.StatusBadRequest, "invalidFilter", "The filter value must be a quoted string.")
	}
	return column, v, nil
}

func decodeSCIM(r *http.Request, v any) error {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return scimErr(http.StatusRequestEntityTooLarge, "", "The request is too large.")
	}
	if err := json.Unmarshal(body, v); err != nil {
		return scimErr(http.StatusBadRequest, "invalidSyntax", "The body is not valid JSON.")
	}
	return nil
}

// --- Users

type scimName struct {
	Formatted  string `json:"formatted,omitempty"`
	GivenName  string `json:"givenName,omitempty"`
	FamilyName string `json:"familyName,omitempty"`
}

type scimEmail struct {
	Value   string `json:"value"`
	Primary bool   `json:"primary,omitempty"`
	Type    string `json:"type,omitempty"`
}

type scimUser struct {
	UserName    string      `json:"userName"`
	ExternalID  string      `json:"externalId"`
	Name        *scimName   `json:"name"`
	DisplayName string      `json:"displayName"`
	Emails      []scimEmail `json:"emails"`
	Active      *bool       `json:"active"`
}

// email is the address the user signs in with: the primary email, else
// userName.
func (u scimUser) email() string {
	for _, e := range u.Emails {
		if e.Primary && e.Value != "" {
			return auth.NormalizeEmail(e.Value)
		}
	}
	if strings.Contains(u.UserName, "@") {
		return auth.NormalizeEmail(u.UserName)
	}
	if len(u.Emails) > 0 {
		return auth.NormalizeEmail(u.Emails[0].Value)
	}
	return ""
}

func (u scimUser) displayName() string {
	if u.DisplayName != "" {
		return u.DisplayName
	}
	if u.Name != nil {
		if u.Name.Formatted != "" {
			return u.Name.Formatted
		}
		return strings.TrimSpace(u.Name.GivenName + " " + u.Name.FamilyName)
	}
	return ""
}

type userRow struct {
	id                       uuid.UUID
	email, name, role, state string
	externalID               *string
	created, updated         time.Time
}

const userCols = `id, email, display_name, role, status, external_id, created_at, updated_at`

func scanUser(r pgx.CollectableRow) (userRow, error) {
	var u userRow
	return u, r.Scan(&u.id, &u.email, &u.name, &u.role, &u.state, &u.externalID, &u.created, &u.updated)
}

func (s *Service) userJSON(u userRow) map[string]any {
	out := map[string]any{
		"schemas": []string{schemaUser}, "id": u.id.String(), "userName": u.email, "displayName": u.name,
		"name":   map[string]string{"formatted": u.name},
		"emails": []scimEmail{{Value: u.email, Primary: true, Type: "work"}},
		"active": u.state == "active",
		"meta": map[string]any{"resourceType": "User", "created": u.created.UTC().Format(time.RFC3339), "lastModified": u.updated.UTC().Format(time.RFC3339),
			"location": s.SCIMURL() + "/Users/" + u.id.String()},
	}
	if u.externalID != nil {
		out["externalId"] = *u.externalID
	}
	return out
}

func userByID(ctx context.Context, tx pgx.Tx, raw string) (userRow, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return userRow{}, apperr.ErrNotFound
	}
	rows, err := tx.Query(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, id)
	if err != nil {
		return userRow{}, err
	}
	u, err := pgx.CollectExactlyOneRow(rows, scanUser)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, apperr.ErrNotFound
	}
	return u, err
}

func (s *Service) listUsers(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, _ auth.Meta) error {
	col, val, err := filter(r, map[string]string{"username": "email", "emails.value": "email", "emails": "email", "externalid": "external_id"})
	if err != nil {
		return err
	}
	start, count := page(r)
	var items []any
	var total int
	err = s.store.TenantTx(r.Context(), tenantID, func(tx pgx.Tx) error {
		where, args := "true", []any{}
		if col == "email" {
			where, args = "email = $1", []any{auth.NormalizeEmail(val)}
		} else if col != "" {
			where, args = col+" = $1", []any{val}
		}
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM users WHERE `+where, args...).Scan(&total); err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), fmt.Sprintf(`SELECT `+userCols+` FROM users WHERE %s ORDER BY created_at, id OFFSET %d LIMIT %d`, where, start-1, count), args...)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, scanUser)
		for _, u := range list {
			items = append(items, s.userJSON(u))
		}
		return err
	})
	if err != nil {
		return err
	}
	writeSCIM(w, 200, listResponse(items, total, start))
	return nil
}

func (s *Service) getUser(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, _ auth.Meta) error {
	var u userRow
	err := s.store.TenantTx(r.Context(), tenantID, func(tx pgx.Tx) (err error) {
		u, err = userByID(r.Context(), tx, chi.URLParam(r, "id"))
		return err
	})
	if err != nil {
		return err
	}
	writeSCIM(w, 200, s.userJSON(u))
	return nil
}

func (s *Service) createUser(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, m auth.Meta) error {
	var in scimUser
	if err := decodeSCIM(r, &in); err != nil {
		return err
	}
	email := in.email()
	if !strings.Contains(email, "@") || len(email) > 254 {
		return scimErr(http.StatusBadRequest, "invalidValue", "userName or a primary email must be an email address.")
	}
	var out userRow
	err := s.store.TenantTx(r.Context(), tenantID, func(tx pgx.Tx) error {
		u, err := createUser(r.Context(), tx, tenantID, email, in.displayName(), in.ExternalID, "scim", m)
		if err != nil {
			return err
		}
		if in.Active != nil && !*in.Active {
			if _, err := tx.Exec(r.Context(), `UPDATE users SET status = 'suspended' WHERE id = $1`, u.ID); err != nil {
				return err
			}
		}
		out, err = userByID(r.Context(), tx, u.ID.String())
		return err
	})
	if apperr.IsUniqueViolation(err, "users_email_key") || apperr.IsUniqueViolation(err, "users_external_id_key") {
		return scimErr(http.StatusConflict, "uniqueness", "A user with that userName already exists.")
	}
	if errors.Is(err, errUserLimit) {
		return scimErr(http.StatusForbidden, "", "This workspace's plan has no room for more users.")
	}
	if err != nil {
		return err
	}
	events.Emit(r.Context(), s.events, tenantID, events.Event{Type: events.UserCreated, Data: map[string]any{"user_id": out.id, "email": out.email, "role": out.role}})
	w.Header().Set("Location", s.SCIMURL()+"/Users/"+out.id.String())
	writeSCIM(w, http.StatusCreated, s.userJSON(out))
	return nil
}

// userChange is what a PUT or PATCH changes; nil fields stay.
type userChange struct {
	email, name, externalID *string
	active                  *bool
}

// applyUser changes a user. Owners are managed in Mailsail, not by the
// directory: it cannot suspend them or change their address.
func (s *Service) applyUser(ctx context.Context, tenantID uuid.UUID, rawID string, c userChange, m auth.Meta) (userRow, error) {
	var out userRow
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		u, err := userByID(ctx, tx, rawID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, u.id); err != nil {
			return err
		}
		email, name, state, ext := u.email, u.name, u.state, u.externalID
		if c.email != nil && *c.email != "" {
			email = auth.NormalizeEmail(*c.email)
			if !strings.Contains(email, "@") {
				return scimErr(http.StatusBadRequest, "invalidValue", "userName must be an email address.")
			}
		}
		if c.name != nil {
			name = strings.TrimSpace(*c.name)
		}
		if c.active != nil {
			state = "suspended"
			if *c.active {
				state = "active"
			}
		}
		if c.externalID != nil {
			ext = c.externalID
		}
		if u.role == auth.RoleOwner && (state != u.state || email != u.email) {
			return scimErr(http.StatusForbidden, "mutability", "Owners are managed in Mailsail, not by the directory.")
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET email = $2, display_name = $3, status = $4, external_id = $5, updated_at = now() WHERE id = $1`,
			u.id, email, name, state, ext); err != nil {
			return err
		}
		q := dbgen.New(tx)
		if state == "suspended" && u.state != "suspended" {
			if err := q.DeleteUserSessions(ctx, u.id); err != nil {
				return err
			}
		}
		if email != u.email {
			if err := audit.Record(ctx, q, audit.Entry{TenantID: tenantID, Action: audit.UserEmailChange, Target: email,
				Detail: map[string]any{"from": u.email, "source": "scim"}, IP: m.IP}); err != nil {
				return err
			}
		}
		if state != u.state || name != u.name {
			if err := audit.Record(ctx, q, audit.Entry{TenantID: tenantID, Action: audit.UserUpdate, Target: email,
				Detail: map[string]any{"status": state, "source": "scim"}, IP: m.IP}); err != nil {
				return err
			}
		}
		out, err = userByID(ctx, tx, rawID)
		return err
	})
	if apperr.IsUniqueViolation(err, "users_email_key") || apperr.IsUniqueViolation(err, "users_external_id_key") {
		return out, scimErr(http.StatusConflict, "uniqueness", "Another user has that userName.")
	}
	return out, err
}

func (s *Service) replaceUser(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, m auth.Meta) error {
	var in scimUser
	if err := decodeSCIM(r, &in); err != nil {
		return err
	}
	email, name := in.email(), in.displayName()
	c := userChange{email: &email, name: &name, active: in.Active, externalID: &in.ExternalID}
	if in.ExternalID == "" {
		c.externalID = nil
	}
	u, err := s.applyUser(r.Context(), tenantID, chi.URLParam(r, "id"), c, m)
	if err != nil {
		return err
	}
	writeSCIM(w, 200, s.userJSON(u))
	return nil
}

type patchOp struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

type patchBody struct {
	Operations []patchOp `json:"Operations"`
}

// boolValue reads true or false, also as the strings some providers send.
func boolValue(raw json.RawMessage) (bool, error) {
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return b, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && (strings.EqualFold(s, "true") || strings.EqualFold(s, "false")) {
		return strings.EqualFold(s, "true"), nil
	}
	return false, scimErr(http.StatusBadRequest, "invalidValue", "active must be true or false.")
}

func stringValue(raw json.RawMessage) (string, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", scimErr(http.StatusBadRequest, "invalidValue", "Expected a string.")
	}
	return s, nil
}

func (s *Service) patchUser(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, m auth.Meta) error {
	var in patchBody
	if err := decodeSCIM(r, &in); err != nil {
		return err
	}
	var c userChange
	set := func(path string, raw json.RawMessage) error {
		switch strings.ToLower(path) {
		case "active":
			b, err := boolValue(raw)
			c.active = &b
			return err
		case "username", `emails[type eq "work"].value`, "emails[primary eq true].value":
			v, err := stringValue(raw)
			c.email = &v
			return err
		case "displayname", "name.formatted":
			v, err := stringValue(raw)
			c.name = &v
			return err
		case "externalid":
			v, err := stringValue(raw)
			c.externalID = &v
			return err
		}
		return nil // attributes Mailsail does not keep are ignored
	}
	for _, op := range in.Operations {
		switch strings.ToLower(op.Op) {
		case "replace", "add":
		default:
			continue
		}
		if op.Path != "" {
			if err := set(op.Path, op.Value); err != nil {
				return err
			}
			continue
		}
		var values map[string]json.RawMessage
		if err := json.Unmarshal(op.Value, &values); err != nil {
			return scimErr(http.StatusBadRequest, "invalidValue", "A patch without a path needs an object value.")
		}
		for k, v := range values {
			if err := set(k, v); err != nil {
				return err
			}
		}
	}
	u, err := s.applyUser(r.Context(), tenantID, chi.URLParam(r, "id"), c, m)
	if err != nil {
		return err
	}
	writeSCIM(w, 200, s.userJSON(u))
	return nil
}

// UserDeletion deletes a user for provisioning, applying the workspace's
// rules (an owner, or someone on legal hold, is not deleted).
type UserDeletion func(ctx context.Context, tenantID, userID uuid.UUID, m auth.Meta) error

// SetUserDeletion sets how provisioning deletes users.
func (s *Service) SetUserDeletion(f UserDeletion) { s.deleteUserFn = f }

func (s *Service) deleteUser(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, m auth.Meta) error {
	var u userRow
	err := s.store.TenantTx(r.Context(), tenantID, func(tx pgx.Tx) (err error) {
		u, err = userByID(r.Context(), tx, chi.URLParam(r, "id"))
		return err
	})
	if err != nil {
		return err
	}
	if u.role == auth.RoleOwner {
		return scimErr(http.StatusForbidden, "mutability", "Owners are managed in Mailsail, not by the directory.")
	}
	if s.deleteUserFn != nil {
		err = s.deleteUserFn(r.Context(), tenantID, u.id, m)
	} else {
		err = s.store.TenantTx(r.Context(), tenantID, func(tx pgx.Tx) error {
			q := dbgen.New(tx)
			if _, err := q.DeleteUser(r.Context(), u.id); err != nil {
				return err
			}
			return audit.Record(r.Context(), q, audit.Entry{TenantID: tenantID, Action: audit.UserDelete, Target: u.email,
				Detail: map[string]any{"source": "scim"}, IP: m.IP})
		})
	}
	if err != nil {
		return err
	}
	events.Emit(r.Context(), s.events, tenantID, events.Event{Type: events.UserDeleted, Data: map[string]any{"user_id": u.id, "email": u.email, "role": u.role}})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- Groups

type scimMember struct {
	Value   string `json:"value"`
	Display string `json:"display,omitempty"`
}

type scimGroup struct {
	DisplayName string       `json:"displayName"`
	ExternalID  string       `json:"externalId"`
	Members     []scimMember `json:"members"`
}

func (s *Service) groupJSON(g directory.GroupView, ext *string, excludeMembers bool) map[string]any {
	out := map[string]any{
		"schemas": []string{schemaGroup}, "id": g.ID.String(), "displayName": g.Name,
		"meta": map[string]any{"resourceType": "Group", "created": g.CreatedAt.UTC().Format(time.RFC3339), "location": s.SCIMURL() + "/Groups/" + g.ID.String()},
	}
	if !excludeMembers {
		members := []scimMember{}
		for _, m := range g.Members {
			members = append(members, scimMember{Value: m.UserID.String(), Display: m.Email})
		}
		out["members"] = members
	}
	if ext != nil {
		out["externalId"] = *ext
	}
	return out
}

func (s *Service) loadGroup(ctx context.Context, tenantID uuid.UUID, raw string) (directory.GroupView, *string, error) {
	gid, err := uuid.Parse(raw)
	if err != nil {
		return directory.GroupView{}, nil, apperr.ErrNotFound
	}
	g, err := s.dir.Group(ctx, &auth.Identity{TenantID: tenantID}, gid)
	if err != nil {
		return g, nil, err
	}
	var ext *string
	err = s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT external_id FROM groups WHERE id = $1`, gid).Scan(&ext)
	})
	return g, ext, err
}

func memberIDs(ctx context.Context, s *Service, tenantID uuid.UUID, members []scimMember) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for _, m := range members {
		id, err := uuid.Parse(m.Value)
		if err != nil {
			return nil, scimErr(http.StatusBadRequest, "invalidValue", "Member %q is not a user id.", m.Value)
		}
		out = append(out, id)
	}
	// Only the workspace's own users.
	var n int
	err := s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE id = ANY($1)`, out).Scan(&n)
	})
	if err == nil && n != len(uniq(out)) {
		return nil, scimErr(http.StatusBadRequest, "invalidValue", "A member is not a user of this workspace.")
	}
	return out, err
}

func uniq(ids []uuid.UUID) map[uuid.UUID]bool {
	m := map[uuid.UUID]bool{}
	for _, id := range ids {
		m[id] = true
	}
	return m
}

func (s *Service) listGroups(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, _ auth.Meta) error {
	col, val, err := filter(r, map[string]string{"displayname": "name", "externalid": "external_id"})
	if err != nil {
		return err
	}
	excludeMembers := strings.Contains(r.URL.Query().Get("excludedAttributes"), "members")
	start, count := page(r)
	all, err := s.dir.Groups(r.Context(), &auth.Identity{TenantID: tenantID})
	if err != nil {
		return err
	}
	ext := map[uuid.UUID]*string{}
	err = s.store.TenantTx(r.Context(), tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT id, external_id FROM groups`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			var e *string
			if err := rows.Scan(&id, &e); err != nil {
				return err
			}
			ext[id] = e
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	var matched []directory.GroupView
	for _, g := range all {
		switch col {
		case "name":
			if g.Name != val {
				continue
			}
		case "external_id":
			if e := ext[g.ID]; e == nil || *e != val {
				continue
			}
		}
		matched = append(matched, g)
	}
	var items []any
	for i := start - 1; i < len(matched) && len(items) < count; i++ {
		items = append(items, s.groupJSON(matched[i], ext[matched[i].ID], excludeMembers))
	}
	writeSCIM(w, 200, listResponse(items, len(matched), start))
	return nil
}

func (s *Service) getGroup(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, _ auth.Meta) error {
	g, ext, err := s.loadGroup(r.Context(), tenantID, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	writeSCIM(w, 200, s.groupJSON(g, ext, false))
	return nil
}

func (s *Service) setExternalID(ctx context.Context, tenantID, groupID uuid.UUID, ext string) error {
	return s.store.TenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var v *string
		if ext != "" {
			v = &ext
		}
		_, err := tx.Exec(ctx, `UPDATE groups SET external_id = $2 WHERE id = $1`, groupID, v)
		if apperr.IsUniqueViolation(err, "groups_external_id_key") {
			return scimErr(http.StatusConflict, "uniqueness", "Another group has that externalId.")
		}
		return err
	})
}

func (s *Service) createGroup(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, m auth.Meta) error {
	var in scimGroup
	if err := decodeSCIM(r, &in); err != nil {
		return err
	}
	members, err := memberIDs(r.Context(), s, tenantID, in.Members)
	if err != nil {
		return err
	}
	g, err := s.dir.CreateGroup(r.Context(), tenantID, nil, directory.GroupInput{Name: in.DisplayName, WhoCanPost: directory.PostWorkspace}, m)
	if err != nil {
		return err
	}
	if in.ExternalID != "" {
		if err := s.setExternalID(r.Context(), tenantID, g.ID, in.ExternalID); err != nil {
			return err
		}
	}
	if err := s.dir.ReplaceGroupMembers(r.Context(), tenantID, g.ID, members, m); err != nil {
		return err
	}
	g, ext, err := s.loadGroup(r.Context(), tenantID, g.ID.String())
	if err != nil {
		return err
	}
	w.Header().Set("Location", s.SCIMURL()+"/Groups/"+g.ID.String())
	writeSCIM(w, http.StatusCreated, s.groupJSON(g, ext, false))
	return nil
}

// rename changes only a group's name, keeping its address and settings.
func (s *Service) rename(ctx context.Context, tenantID uuid.UUID, g directory.GroupView, name string, m auth.Meta) error {
	if name == "" || name == g.Name {
		return nil
	}
	addr := ""
	if g.Address != nil {
		addr = *g.Address
	}
	_, err := s.dir.UpdateGroup(ctx, tenantID, nil, g.ID, directory.GroupInput{Name: name, Description: g.Description, Address: addr,
		WhoCanPost: g.WhoCanPost, MembersSend: g.MembersSend}, m)
	return err
}

func (s *Service) replaceGroup(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, m auth.Meta) error {
	var in scimGroup
	if err := decodeSCIM(r, &in); err != nil {
		return err
	}
	g, _, err := s.loadGroup(r.Context(), tenantID, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	members, err := memberIDs(r.Context(), s, tenantID, in.Members)
	if err != nil {
		return err
	}
	if err := s.rename(r.Context(), tenantID, g, in.DisplayName, m); err != nil {
		return err
	}
	if in.ExternalID != "" {
		if err := s.setExternalID(r.Context(), tenantID, g.ID, in.ExternalID); err != nil {
			return err
		}
	}
	if err := s.dir.ReplaceGroupMembers(r.Context(), tenantID, g.ID, members, m); err != nil {
		return err
	}
	g, ext, err := s.loadGroup(r.Context(), tenantID, g.ID.String())
	if err != nil {
		return err
	}
	writeSCIM(w, 200, s.groupJSON(g, ext, false))
	return nil
}

// memberPath reads `members[value eq "id"]`, the path Azure AD removes a
// member with.
func memberPath(path string) (string, bool) {
	inner, ok := strings.CutPrefix(path, "members[")
	if !ok || !strings.HasSuffix(inner, "]") {
		return "", false
	}
	parts := strings.SplitN(strings.TrimSuffix(inner, "]"), " ", 3)
	if len(parts) != 3 || !strings.EqualFold(parts[0], "value") || !strings.EqualFold(parts[1], "eq") {
		return "", false
	}
	v, err := strconv.Unquote(parts[2])
	return v, err == nil
}

func (s *Service) patchGroup(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, m auth.Meta) error {
	var in patchBody
	if err := decodeSCIM(r, &in); err != nil {
		return err
	}
	g, _, err := s.loadGroup(r.Context(), tenantID, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	ctx := r.Context()
	for _, op := range in.Operations {
		path := strings.ToLower(op.Path)
		kind := strings.ToLower(op.Op)
		var members []scimMember
		if v, ok := memberPath(op.Path); ok {
			members, path = []scimMember{{Value: v}}, "members"
		} else if path == "members" && len(op.Value) > 0 {
			if err := json.Unmarshal(op.Value, &members); err != nil {
				return scimErr(http.StatusBadRequest, "invalidValue", "members must be a list.")
			}
		}
		switch {
		case path == "members":
			ids, err := memberIDs(ctx, s, tenantID, members)
			if err != nil {
				return err
			}
			switch kind {
			case "add":
				err = s.dir.AddGroupMembers(ctx, tenantID, g.ID, ids, m)
			case "remove":
				if len(op.Value) == 0 && len(members) == 0 {
					err = s.dir.ReplaceGroupMembers(ctx, tenantID, g.ID, nil, m)
				} else {
					err = s.dir.RemoveGroupMembers(ctx, tenantID, g.ID, ids, m)
				}
			case "replace":
				err = s.dir.ReplaceGroupMembers(ctx, tenantID, g.ID, ids, m)
			}
			if err != nil {
				return err
			}
		case path == "displayname" && (kind == "replace" || kind == "add"):
			name, err := stringValue(op.Value)
			if err != nil {
				return err
			}
			if err := s.rename(ctx, tenantID, g, name, m); err != nil {
				return err
			}
		case path == "externalid" && (kind == "replace" || kind == "add"):
			v, err := stringValue(op.Value)
			if err != nil {
				return err
			}
			if err := s.setExternalID(ctx, tenantID, g.ID, v); err != nil {
				return err
			}
		case path == "" && (kind == "replace" || kind == "add"):
			var values struct {
				DisplayName *string `json:"displayName"`
				ExternalID  *string `json:"externalId"`
			}
			if err := json.Unmarshal(op.Value, &values); err != nil {
				return scimErr(http.StatusBadRequest, "invalidValue", "A patch without a path needs an object value.")
			}
			if values.DisplayName != nil {
				if err := s.rename(ctx, tenantID, g, *values.DisplayName, m); err != nil {
					return err
				}
			}
			if values.ExternalID != nil {
				if err := s.setExternalID(ctx, tenantID, g.ID, *values.ExternalID); err != nil {
					return err
				}
			}
		}
		if g, _, err = s.loadGroup(ctx, tenantID, g.ID.String()); err != nil {
			return err
		}
	}
	g, ext, err := s.loadGroup(ctx, tenantID, g.ID.String())
	if err != nil {
		return err
	}
	writeSCIM(w, 200, s.groupJSON(g, ext, false))
	return nil
}

func (s *Service) deleteGroup(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, m auth.Meta) error {
	gid, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return apperr.ErrNotFound
	}
	if err := s.dir.DeleteGroup(r.Context(), tenantID, nil, gid, m); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
