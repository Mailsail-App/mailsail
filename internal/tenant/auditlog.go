package tenant

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/auth"
	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// ListAuditLogs returns the newest entries first. before, when set, pages
// backwards from that entry's ID.
func (s *Service) ListAuditLogs(ctx context.Context, id *auth.Identity, before *uuid.UUID, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	out := []AuditEntry{}
	err := s.store.Tenant(ctx, id.TenantID, func(q *dbgen.Queries) error {
		rows, err := q.ListAuditLogs(ctx, dbgen.ListAuditLogsParams{Limit: int32(limit), Before: before})
		if err != nil {
			return err
		}
		for _, r := range rows {
			detail := map[string]any{}
			_ = json.Unmarshal(r.Detail, &detail)
			out = append(out, AuditEntry{
				ID: r.ID, Action: r.Action, ActorEmail: r.ActorEmail, Target: r.Target,
				Detail: detail, IP: r.Ip, CreatedAt: r.CreatedAt,
			})
		}
		return nil
	})
	return out, err
}
