package auth

import (
	"context"
	"time"
)

// UserContext carries the authenticated AlitaSense user identity through the
// request lifecycle. The raw token is kept only in memory for downstream
// calls (Teiid, LLM RPC) and is never persisted.
type UserContext struct {
	UserID         string // sub
	Username       string // preferred_username
	OrganizationID string
	Role           string // "user" | "admin" | "platform_admin"
	RawToken       string
	ExpiresAt      time.Time // token expiry, for downstream TTL checks
}

type userContextKey struct{}

// ContextWithUser stores the user context in ctx.
func ContextWithUser(ctx context.Context, user *UserContext) context.Context {
	return context.WithValue(ctx, userContextKey{}, user)
}

// UserFromContext extracts the authenticated user from ctx, or nil when the
// request was not authenticated by the JWT middleware.
func UserFromContext(ctx context.Context) *UserContext {
	user, _ := ctx.Value(userContextKey{}).(*UserContext)
	return user
}
