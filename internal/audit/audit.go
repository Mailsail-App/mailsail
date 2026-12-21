// Package audit records administrative actions and security events.
package audit

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/db/dbgen"
)

// Actions.
const (
	TenantSetup       = "tenant.setup"
	UserCreate        = "user.create"
	UserUpdate        = "user.update"
	UserRoleChange    = "user.role_change"
	UserEmailChange   = "user.email_change"
	UserDelete        = "user.delete"
	LoginSuccess      = "auth.login"
	LoginFailure      = "auth.login_failed"
	PasswordChange    = "auth.password_change"
	TOTPEnable        = "auth.totp_enable"
	TOTPDisable       = "auth.totp_disable"
	PasskeyAdd        = "auth.passkey_add"
	PasskeyDelete     = "auth.passkey_delete"
	AppPasswordCreate = "auth.app_password_create"
	AppPasswordDelete = "auth.app_password_delete"
	APIKeyCreate      = "auth.api_key_create"
	APIKeyDelete      = "auth.api_key_delete"
	OAuthApprove      = "auth.oauth_approve"
	OAuthRevoke       = "auth.oauth_revoke"
	DeviceSignIn      = "auth.device_sign_in"
	DeviceRevoke      = "auth.device_revoke"
	DevicePairing     = "auth.device_pairing"
	AccountDelete     = "user.delete_self"
	DomainAdd         = "domain.add"
	DomainDelete      = "domain.delete"
	DomainVerified    = "domain.verified"
	MailboxCreate     = "mailbox.create"
	MailboxUpdate     = "mailbox.update"
	MailboxDelete     = "mailbox.delete"
	MailboxMemberSet  = "mailbox.member_set"
	MailboxMemberDel  = "mailbox.member_remove"
	AliasCreate       = "alias.create"
	AliasDelete       = "alias.delete"
	RelayCreate       = "relay.create"
	RelayDelete       = "relay.delete"
	RelayDefault      = "relay.default"
	SuppressionAdd    = "suppression.add"
	SuppressionRemove = "suppression.remove"
	SendingLimit      = "sending.limit"
	SendingPaused     = "sending.paused"
	SendingResumed    = "sending.resumed"
	OperatorPlan      = "operator.plan"
	OperatorStatus    = "operator.status"
	OperatorBilling   = "operator.billing"
	WorkspaceRename   = "workspace.rename"
	WorkspaceAddress  = "workspace.address"
	WorkspaceDelete   = "workspace.delete"
	WorkspaceRestore  = "workspace.restore"
	ExportStart       = "workspace.export"
	RecoverySet       = "auth.recovery_set"
	RecoveryVerified  = "auth.recovery_verified"
	PasswordReset     = "auth.password_reset"
	RuleForward       = "mail.rule_forward"
	MailForwarded     = "mail.forwarded"
	AISettingsChange  = "ai.settings_change"
	AISettingsRemove  = "ai.settings_remove"
	WebhookCreate     = "webhook.create"
	WebhookUpdate     = "webhook.update"
	WebhookDelete     = "webhook.delete"
	WebhookRotate     = "webhook.rotate_secret"
	WebhookDisabled   = "webhook.disabled"
	GroupCreate       = "group.create"
	GroupUpdate       = "group.update"
	GroupDelete       = "group.delete"
	GroupMemberSet    = "group.member_set"
	GroupMemberDel    = "group.member_remove"
	GroupPostRefused  = "group.post_refused"
	DriveShare        = "drive.share"
	DriveUnshare      = "drive.unshare"
	MailboxDelegate   = "mailbox.delegate"
	MailboxUndelegate = "mailbox.undelegate"
	SSOChange         = "sso.change"
	SSORemove         = "sso.remove"
	SCIMToken         = "sso.scim_token"
	SCIMTokenRevoke   = "sso.scim_token_revoke"
	RetentionSet      = "retention.set"
	RetentionRemove   = "retention.remove"
	RetentionApplied  = "retention.applied"
	HoldCreate        = "legal_hold.create"
	HoldRelease       = "legal_hold.release"
	HoldExport        = "legal_hold.export"
	PolicyChange      = "policy.change"
	RoomCreate        = "room.create"
	RoomUpdate        = "room.update"
	RoomDelete        = "room.delete"
	PolicyBlocked     = "policy.message_blocked"
	UserSignOut       = "user.sign_out"
)

// Entry is one audit record. Detail must never hold secrets.
type Entry struct {
	TenantID uuid.UUID
	ActorID  *uuid.UUID
	Action   string
	Target   string
	Detail   map[string]any
	IP       string
}

// Record writes e inside the caller's transaction, so the action and its
// audit record commit or roll back together.
func Record(ctx context.Context, q *dbgen.Queries, e Entry) error {
	detail := []byte("{}")
	if len(e.Detail) > 0 {
		b, err := json.Marshal(e.Detail)
		if err != nil {
			return err
		}
		detail = b
	}
	return q.CreateAuditLog(ctx, dbgen.CreateAuditLogParams{
		ID:       uuid.Must(uuid.NewV7()),
		TenantID: e.TenantID,
		ActorID:  e.ActorID,
		Action:   e.Action,
		Target:   e.Target,
		Detail:   detail,
		Ip:       e.IP,
	})
}
