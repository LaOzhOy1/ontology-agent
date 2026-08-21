package tenancy

import (
	"context"
	"errors"
	"testing"

	"ontofly/internal/auth"
)

func TestScopeFromContext(t *testing.T) {
	tests := []struct {
		name    string
		user    *auth.UserContext
		want    AccessScope
		wantErr error
	}{
		{name: "missing user", wantErr: ErrUnauthenticated},
		{
			name: "user",
			user: &auth.UserContext{UserID: "user-a", OrganizationID: "org-a", Role: RoleUser},
			want: AccessScope{UserID: "user-a", OrganizationID: "org-a", Role: RoleUser},
		},
		{
			name: "organization admin",
			user: &auth.UserContext{UserID: "admin-a", OrganizationID: "org-a", Role: RoleAdmin},
			want: AccessScope{UserID: "admin-a", OrganizationID: "org-a", Role: RoleAdmin},
		},
		{
			name: "platform admin without organization",
			user: &auth.UserContext{UserID: "platform-a", Role: RolePlatformAdmin},
			want: AccessScope{UserID: "platform-a", Role: RolePlatformAdmin},
		},
		{
			name:    "user without organization",
			user:    &auth.UserContext{UserID: "user-a", Role: RoleUser},
			wantErr: ErrUnauthenticated,
		},
		{
			name:    "unknown role",
			user:    &auth.UserContext{UserID: "user-a", OrganizationID: "org-a", Role: "owner"},
			wantErr: ErrForbidden,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.user != nil {
				ctx = auth.ContextWithUser(ctx, tc.user)
			}
			got, err := ScopeFromContext(ctx)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("scope = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestRoleRequirements(t *testing.T) {
	userContext := func(role string) context.Context {
		return auth.ContextWithUser(context.Background(), &auth.UserContext{
			UserID: "actor", OrganizationID: "org-a", Role: role,
		})
	}

	if _, err := RequireOrgAdmin(userContext(RoleUser)); !errors.Is(err, ErrForbidden) {
		t.Fatalf("user org admin error = %v", err)
	}
	if _, err := RequireOrgAdmin(userContext(RoleAdmin)); err != nil {
		t.Fatalf("admin rejected: %v", err)
	}
	if _, err := RequirePlatformAdmin(userContext(RoleAdmin)); !errors.Is(err, ErrForbidden) {
		t.Fatalf("org admin platform error = %v", err)
	}
	if _, err := RequirePlatformAdmin(userContext(RolePlatformAdmin)); err != nil {
		t.Fatalf("platform admin rejected: %v", err)
	}
}

func TestCanAccessOrganization(t *testing.T) {
	admin := AccessScope{OrganizationID: "org-a", Role: RoleAdmin}
	if !admin.CanAccessOrganization("org-a") || admin.CanAccessOrganization("org-b") {
		t.Fatal("organization admin scope mismatch")
	}
	platform := AccessScope{Role: RolePlatformAdmin}
	if !platform.CanAccessOrganization("org-b") {
		t.Fatal("platform admin should access an explicit organization")
	}
	if platform.CanAccessOrganization("") {
		t.Fatal("empty organization must not be accepted")
	}
}
