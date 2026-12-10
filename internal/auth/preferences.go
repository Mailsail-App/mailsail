package auth

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mailsail-app/mailsail/internal/apperr"
)

// Preferences are a user's personal settings.
type Preferences struct {
	// Theme is system, light or dark.
	Theme string `json:"theme"`
	// TimeZone is an IANA zone name; empty follows the browser.
	TimeZone string `json:"time_zone"`
	// UndoSendSeconds holds sent mail back for undo: 0, 5, 10, 20 or 30.
	UndoSendSeconds int `json:"undo_send_seconds"`
	// KeyboardShortcuts turns the mail shortcuts (j/k, e, r, …) on.
	KeyboardShortcuts bool `json:"keyboard_shortcuts"`
	// ConversationView groups mail by thread in the message list.
	ConversationView bool `json:"conversation_view"`
}

// DefaultPreferences are used for settings never changed.
func DefaultPreferences() Preferences {
	return Preferences{Theme: "system", UndoSendSeconds: 10, KeyboardShortcuts: true, ConversationView: true}
}

// GetPreferences returns the caller's preferences.
func (s *Service) GetPreferences(ctx context.Context, id *Identity) (Preferences, error) {
	p := DefaultPreferences()
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		var raw []byte
		if err := tx.QueryRow(ctx, `SELECT preferences FROM users WHERE id = $1`, id.UserID).Scan(&raw); err != nil {
			return err
		}
		return json.Unmarshal(raw, &p)
	})
	return p, err
}

// SetPreferences replaces the caller's preferences.
func (s *Service) SetPreferences(ctx context.Context, id *Identity, p Preferences) (Preferences, error) {
	if !slices.Contains([]string{"system", "light", "dark"}, p.Theme) {
		return p, apperr.Invalid("invalid_theme", "Choose system, light or dark.")
	}
	if !slices.Contains([]int{0, 5, 10, 20, 30}, p.UndoSendSeconds) {
		return p, apperr.Invalid("invalid_undo_send", "Undo send can wait 0, 5, 10, 20 or 30 seconds.")
	}
	if p.TimeZone != "" {
		if _, err := time.LoadLocation(p.TimeZone); err != nil || len(p.TimeZone) > 64 {
			return p, apperr.Invalid("invalid_time_zone", "%q is not a time zone.", p.TimeZone)
		}
	}
	raw, _ := json.Marshal(p)
	err := s.store.TenantTx(ctx, id.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE users SET preferences = $2 WHERE id = $1`, id.UserID, raw)
		return err
	})
	return p, err
}
