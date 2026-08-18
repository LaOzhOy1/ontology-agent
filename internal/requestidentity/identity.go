// Package requestidentity carries authenticated end-user credentials across
// trusted internal HTTP boundaries without exposing them as tool arguments.
package requestidentity

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

const (
	HeaderUsername = "X-Request-Username"
	HeaderToken    = "X-Request-Token"
)

// Identity is the end-user identity required by downstream data services.
// Token is kept in memory only and must never be logged or persisted.
type Identity struct {
	Username string
	Token    string
}

type contextKey struct{}

// WithContext stores identity in ctx.
func WithContext(ctx context.Context, identity Identity) context.Context {
	return context.WithValue(ctx, contextKey{}, identity)
}

// FromContext returns the request identity, if one was attached.
func FromContext(ctx context.Context) (Identity, bool) {
	identity, ok := ctx.Value(contextKey{}).(Identity)
	return identity, ok
}

// FromHeaders extracts the internal request identity. Both headers must be
// present together so callers cannot silently fall back to partial credentials.
func FromHeaders(headers http.Header) (Identity, bool, error) {
	username := strings.TrimSpace(headers.Get(HeaderUsername))
	token := strings.TrimSpace(headers.Get(HeaderToken))
	if username == "" && token == "" {
		return Identity{}, false, nil
	}
	if username == "" || token == "" {
		return Identity{}, false, fmt.Errorf("%s and %s must be provided together", HeaderUsername, HeaderToken)
	}
	return Identity{Username: username, Token: token}, true, nil
}
