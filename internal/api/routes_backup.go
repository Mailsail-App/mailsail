package api

import (
	"net/http"
	"strings"

	"github.com/mailsail-app/mailsail/internal/apperr"
	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/backup"
)

// maxBackupUpload bounds an uploaded backup archive.
const maxBackupUpload = 1 << 40

type restoreRequest struct {
	// Confirm must be the workspace's name, typed by hand.
	Confirm string `json:"confirm"`
}

// backupOwner allows the whole-install backup only to the owner of a
// self-hosted install. On a hosted one it does not exist: workspace admins
// export their own workspace instead.
func (a *app) backupOwner(r *http.Request, id *auth.Identity) error {
	if a.d.Tenants.IsHosted() {
		return apperr.ErrNotFound
	}
	// A restore replaces every workspace: an install with several is
	// treated as hosted whatever its configuration says.
	if single, err := a.d.Backups.SingleWorkspace(r.Context()); err != nil || !single {
		if err == nil {
			err = apperr.ErrNotFound
		}
		return err
	}
	if id.Role != auth.RoleOwner {
		return apperr.New(http.StatusForbidden, "owner_only", "Only the workspace's owner can manage backups.")
	}
	return nil
}

// backupRoutes make, keep and restore whole-install backups.
func (a *app) backupRoutes() []Route {
	bk := a.d.Backups
	owner := func(fn func(w http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error)) func(w http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
		return func(w http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
			if err := a.backupOwner(r, id); err != nil {
				return nil, err
			}
			return fn(w, r, id)
		}
	}
	return []Route{
		{Method: "GET", Path: "/admin/backups", Summary: "Backups of the whole install, newest first (self-hosted; owner)", Access: Admin, Response: []backup.Backup{},
			Handle: owner(func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				return bk.List(r.Context())
			})},
		{Method: "POST", Path: "/admin/backups", Summary: "Start a backup of the database and stored files, like `mailsail backup` (self-hosted; owner)", Access: Admin, Response: backup.Backup{},
			Handle: owner(func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return bk.Start(r.Context(), id.Email)
			})},
		{Method: "PUT", Path: "/admin/backups/upload", Summary: "Upload a backup archive (the raw .tar.gz as the body) to restore it (self-hosted; owner)", Access: Admin, Response: backup.Backup{},
			MaxBody: maxBackupUpload,
			Handle: owner(func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				return bk.Upload(r.Context(), id.Email, r.Body)
			})},
		{Method: "GET", Path: "/admin/backups/settings", Summary: "The backup schedule (self-hosted; owner)", Access: Admin, Response: backup.Settings{},
			Handle: owner(func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				return bk.Settings(r.Context())
			})},
		{Method: "PUT", Path: "/admin/backups/settings", Summary: "Change the backup schedule and how many scheduled backups to keep (self-hosted; owner)", Access: Admin, Request: backup.SettingsInput{}, Response: backup.Settings{},
			Handle: owner(func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				var in backup.SettingsInput
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				return bk.UpdateSettings(r.Context(), in)
			})},
		{Method: "GET", Path: "/admin/backups/restore", Summary: "The latest restore and how it went (self-hosted; owner)", Access: Admin, Response: backup.RestoreState{},
			Handle: owner(func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				return bk.LastRestore(r.Context())
			})},
		{Method: "GET", Path: "/admin/backups/{id}/download", Summary: "Download a backup (.tar.gz) (self-hosted; owner)", Access: Admin,
			Handle: owner(func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				backupID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				if err := bk.Serve(w, r, backupID); err != nil {
					return nil, err
				}
				return responded{}, nil
			})},
		{Method: "DELETE", Path: "/admin/backups/{id}", Summary: "Delete a backup (self-hosted; owner)", Access: Admin,
			Handle: owner(func(_ http.ResponseWriter, r *http.Request, _ *auth.Identity) (any, error) {
				backupID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				return nil, bk.Delete(r.Context(), backupID)
			})},
		{Method: "POST", Path: "/admin/backups/{id}/restore", Summary: "Replace everything in the install with this backup; confirm with the workspace's name (self-hosted; owner)", Access: Admin,
			Request: restoreRequest{}, Response: backup.RestoreRun{},
			Handle: owner(func(_ http.ResponseWriter, r *http.Request, id *auth.Identity) (any, error) {
				backupID, err := pathID(r, "id")
				if err != nil {
					return nil, err
				}
				var in restoreRequest
				if err := decode(r, &in); err != nil {
					return nil, err
				}
				if strings.TrimSpace(in.Confirm) != id.TenantName {
					return nil, apperr.Invalid("confirmation_mismatch", "Type the workspace's name to confirm.")
				}
				return bk.StartRestore(r.Context(), id.Email, backupID)
			})},
	}
}
