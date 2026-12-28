//go:build unit

package service

import (
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

func TestScopedProvisionPermissions(t *testing.T) {
	p := &adminaccess.Principal{KeyID: "test"}
	path := "/api/v1/admin/users"
	allows := func(route string) bool { return adminaccess.RouteAllowed(p.Policy, "POST", path+route) }
	in := CreateUserInput{Role: RoleUser, Email: "test@example.invalid", Password: "only-test-credential", Concurrency: 1}
	issuer := scopedCloakIssuer
	bind := AdminBindAuthIdentityInput{ProviderType: "oidc", ProviderKey: issuer, Issuer: &issuer, ProviderSubject: "4a109b19-0641-49ce-aa76-e05c65c42a8a"}
	p.Policy.GlobalPermissions = []string{"users.read"}
	require.False(t, allows(""))
	require.False(t, allows("/:id/auth-identities"))
	require.False(t, scopedCreateAllowed(p, &in))
	require.False(t, scopedBindAllowed(p, bind))
	p.Policy.GlobalPermissions = append(p.Policy.GlobalPermissions, "users.create")
	require.True(t, allows(""))
	require.True(t, scopedCreateAllowed(p, &in))
	require.False(t, allows("/:id/auth-identities"))
	require.False(t, scopedBindAllowed(p, bind))
	p.Policy.GlobalPermissions = append(p.Policy.GlobalPermissions, "users.oidc.bind_created")
	require.NoError(t, adminaccess.ValidatePolicy(p.Policy))
	require.True(t, allows("/:id/auth-identities"))
	require.True(t, scopedBindAllowed(p, bind))
	require.False(t, allows("/:id/balance"))
	require.False(t, adminaccess.RouteAllowed(p.Policy, "PUT", path+"/:id"))
	require.False(t, adminaccess.RouteAllowed(p.Policy, "DELETE", path+"/:id"))
	for _, edit := range []func(*CreateUserInput){
		func(x *CreateUserInput) { x.Role = RoleAdmin },
		func(x *CreateUserInput) { x.Balance = new(float64) },
		func(x *CreateUserInput) { x.AllowedGroups = []int64{1} },
		func(x *CreateUserInput) { x.Concurrency = 2 },
		func(x *CreateUserInput) { x.RPMLimit = 1 },
		func(x *CreateUserInput) { x.Notes = "override" },
	} {
		x := in
		edit(&x)
		require.False(t, scopedCreateAllowed(p, &x))
	}
	for _, edit := range []func(*AdminBindAuthIdentityInput){
		func(x *AdminBindAuthIdentityInput) { x.Issuer = nil },
		func(x *AdminBindAuthIdentityInput) { x.ProviderKey = "other" },
		func(x *AdminBindAuthIdentityInput) { x.ProviderType = "email" },
		func(x *AdminBindAuthIdentityInput) { x.ProviderSubject = "" },
		func(x *AdminBindAuthIdentityInput) { x.Metadata = map[string]any{"source": "other"} },
		func(x *AdminBindAuthIdentityInput) { x.Channel = &AdminBindAuthIdentityChannelInput{} },
	} {
		x := bind
		edit(&x)
		require.False(t, scopedBindAllowed(p, x))
	}
}

func TestScopedProvisionTarget(t *testing.T) {
	now := time.Now()
	u := dbent.User{Role: RoleUser, Status: StatusActive, Email: "test@example.invalid", CreatedAt: now, SignupSource: "oidc"}
	a := &dbent.AuthIdentity{ProviderType: "email", ProviderKey: "email", ProviderSubject: u.Email, Metadata: map[string]any{"source": "user_repo_create", "scoped_creator_key_id": "key1"}}
	issuer := scopedCloakIssuer
	other := &dbent.AuthIdentity{ProviderType: "oidc", ProviderKey: issuer, Issuer: &issuer, ProviderSubject: "sub"}
	ok := func(x dbent.User, key string, ids ...*dbent.AuthIdentity) bool {
		return scopedBindingTarget(key, &x, ids, "sub", now)
	}
	require.True(t, ok(u, "key1", a))
	require.True(t, ok(u, "key1", a, other))
	require.False(t, ok(u, "key2", a))
	require.False(t, ok(u, "key1"))
	require.False(t, ok(u, "key1", other))
	other.ProviderSubject = "different"
	require.False(t, ok(u, "key1", a, other))
	for _, edit := range []func(*dbent.User){
		func(x *dbent.User) { x.Role = RoleAdmin },
		func(x *dbent.User) { x.Status = "disabled" },
		func(x *dbent.User) { x.CreatedAt = now.Add(-time.Hour) },
		func(x *dbent.User) { x.SignupSource = "email" },
		func(x *dbent.User) { x.Email = "new@example.invalid" },
		func(x *dbent.User) { x.LastLoginAt = &now },
		func(x *dbent.User) { x.DeletedAt = &now },
		func(x *dbent.User) { x.TotpEnabled = true },
	} {
		x := u
		edit(&x)
		require.False(t, ok(x, "key1", a))
	}
	delete(a.Metadata, "scoped_creator_key_id")
	require.False(t, ok(u, "key1", a))
}
