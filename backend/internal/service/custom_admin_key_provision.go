package service

import (
	"context"
	"slices"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/authidentity"
	"github.com/Wei-Shaw/sub2api/ent/user"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

const scopedCloakIssuer = "https://auth.cloakai.cc/realms/cloakai"

func scopedProvisionDenied() error {
	return infraerrors.Forbidden("SCOPED_PROVISION_DENIED", "管理密钥只能为自己新建的普通用户办理开户")
}

func scopedCreateAllowed(p *adminaccess.Principal, in *CreateUserInput) bool {
	return p.KeyID != "" && slices.Contains(p.Policy.GlobalPermissions, "users.create") &&
		in.Role == RoleUser && in.Concurrency == 1 && in.Balance == nil && in.RPMLimit == 0 &&
		in.Notes == "" && len(in.AllowedGroups) == 0 && !in.RestrictPublicGroups &&
		len(in.Password) >= 12 && !isReservedEmail(in.Email)
}

func (s *adminServiceImpl) createAdminUserWithScope(ctx context.Context, in *CreateUserInput, u *User) error {
	p := adminaccess.RestrictedFromContext(ctx)
	if p == nil {
		return s.userRepo.Create(ctx, u)
	}
	if !scopedCreateAllowed(p, in) {
		return scopedProvisionDenied()
	}
	registration := AuthService{cfg: s.cfg, userRepo: s.userRepo, entClient: s.entClient, settingService: s.settingService}
	if !registration.IsRegistrationEnabled(ctx) {
		return ErrRegDisabled
	}
	if s.settingService.IsInvitationCodeEnabled(ctx) {
		return ErrInvitationCodeRequired
	}
	if err := registration.validateRegistrationEmailQuota(ctx, u.Email); err != nil {
		return err
	}
	// Reuse the signup transaction for alias protection, personal group and API key.
	u.SignupSource = "oidc"
	return registration.createUserWithRegistrationEmailGuard(ctx, u)
}

func scopedBindAllowed(p *adminaccess.Principal, in AdminBindAuthIdentityInput) bool {
	sub, err := uuid.Parse(in.ProviderSubject)
	return p.KeyID != "" && slices.Contains(p.Policy.GlobalPermissions, "users.oidc.bind_created") &&
		in.ProviderType == "oidc" && in.ProviderKey == scopedCloakIssuer &&
		in.Issuer != nil && *in.Issuer == scopedCloakIssuer && err == nil && sub != uuid.Nil &&
		sub.String() == in.ProviderSubject && in.Channel == nil && in.Metadata == nil
}

// Serialize first binding and retries on the same user. Only the original email
// identity proves creation by this key. A matching email alone grants no rights.
func checkScopedIdentityBinding(ctx context.Context, tx *dbent.Tx, id int64, in AdminBindAuthIdentityInput) error {
	p := adminaccess.RestrictedFromContext(ctx)
	if p == nil {
		return nil
	}
	if !scopedBindAllowed(p, in) {
		return scopedProvisionDenied()
	}
	u, err := tx.User.Query().Where(user.IDEQ(id)).ForUpdate().Only(ctx)
	if err != nil {
		return err
	}
	identities, err := tx.AuthIdentity.Query().Where(authidentity.UserIDEQ(id)).ForUpdate().All(ctx)
	if err != nil {
		return err
	}
	if !scopedBindingTarget(p.KeyID, u, identities, in.ProviderSubject, time.Now()) {
		return scopedProvisionDenied()
	}
	return nil
}

func scopedBindingTarget(key string, u *dbent.User, identities []*dbent.AuthIdentity, sub string, now time.Time) bool {
	if u.Role != RoleUser || u.Status != StatusActive || u.DeletedAt != nil || u.TotpEnabled ||
		u.SignupSource != "oidc" || now.Sub(u.CreatedAt) > 30*time.Minute {
		return false
	}
	created, bound := false, false
	for _, a := range identities {
		switch a.ProviderType {
		case "email":
			if created || a.ProviderKey != "email" || !strings.EqualFold(a.ProviderSubject, u.Email) ||
				a.Metadata["source"] != "user_repo_create" || a.Metadata["scoped_creator_key_id"] != key {
				return false
			}
			created = true
		case "oidc":
			if bound || a.ProviderKey != scopedCloakIssuer || a.Issuer == nil || *a.Issuer != scopedCloakIssuer || a.ProviderSubject != sub {
				return false
			}
			bound = true
		default:
			return false
		}
	}
	return created && (bound || u.LastLoginAt == nil)
}
