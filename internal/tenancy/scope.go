// Package tenancy defines the authenticated access scope used by services and
// repositories to enforce organization and resource ownership boundaries.
package tenancy

import (
	"context"
	"errors"
	"strings"

	"ontofly/internal/auth"
)

const (
	RoleUser          = "user"
	RoleAdmin         = "admin"
	RolePlatformAdmin = "platform_admin"
)

var (
	ErrUnauthenticated = errors.New("unauthenticated")
	ErrForbidden       = errors.New("forbidden")
	ErrNotFound        = errors.New("resource not found")
	ErrConflict        = errors.New("resource conflict")
)

// AccessScope is the immutable tenant identity used for authorization.
type AccessScope struct {
	UserID         string
	OrganizationID string
	Role           string
}

// ScopeFromContext converts the verified authentication context into a tenant
// scope. User and organization administrators must always belong to an
// organization; platform administrators are global.
func ScopeFromContext(ctx context.Context) (AccessScope, error) {
	user := auth.UserFromContext(ctx)
	if user == nil {
		return AccessScope{}, ErrUnauthenticated
	}
	scope := AccessScope{
		UserID:         strings.TrimSpace(user.UserID),
		OrganizationID: strings.TrimSpace(user.OrganizationID),
		Role:           strings.TrimSpace(user.Role),
	}
	if scope.UserID == "" {
		return AccessScope{}, ErrUnauthenticated
	}
	switch scope.Role {
	case RoleUser, RoleAdmin:
		if scope.OrganizationID == "" {
			return AccessScope{}, ErrUnauthenticated
		}
	case RolePlatformAdmin:
	default:
		return AccessScope{}, ErrForbidden
	}
	return scope, nil
}

// RequireUser accepts every authenticated, supported role.
func RequireUser(ctx context.Context) (AccessScope, error) {
	return ScopeFromContext(ctx)
}

// RequireOrgAdmin accepts organization and platform administrators.
func RequireOrgAdmin(ctx context.Context) (AccessScope, error) {
	scope, err := ScopeFromContext(ctx)
	if err != nil {
		return AccessScope{}, err
	}
	if scope.Role != RoleAdmin && scope.Role != RolePlatformAdmin {
		return AccessScope{}, ErrForbidden
	}
	return scope, nil
}

// RequirePlatformAdmin accepts only the global platform administrator role.
func RequirePlatformAdmin(ctx context.Context) (AccessScope, error) {
	scope, err := ScopeFromContext(ctx)
	if err != nil {
		return AccessScope{}, err
	}
	if scope.Role != RolePlatformAdmin {
		return AccessScope{}, ErrForbidden
	}
	return scope, nil
}

// CanAccessOrganization reports whether scope may administer organizationID.
func (scope AccessScope) CanAccessOrganization(organizationID string) bool {
	organizationID = strings.TrimSpace(organizationID)
	if organizationID == "" {
		return false
	}
	return scope.Role == RolePlatformAdmin ||
		(scope.Role == RoleAdmin && scope.OrganizationID == organizationID)
}
