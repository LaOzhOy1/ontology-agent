package tenancy

import (
	"context"
	"strings"
)

const (
	ConversationTypeChat     = "chat"
	ConversationTypeBuilder  = "builder"
	ConversationTypeWorkflow = "workflow"
)

// RunScope is the immutable ownership attached to one workflow execution.
type RunScope struct {
	OrganizationID   string
	UserID           string
	ConversationType string
	ConversationID   string
	SessionID        string
	RunID            string
	AgentUID         string
}

type runScopeKey struct{}

func ContextWithRunScope(ctx context.Context, scope RunScope) context.Context {
	return context.WithValue(ctx, runScopeKey{}, normalizeRunScope(scope))
}

func RunScopeFromContext(ctx context.Context) (RunScope, bool) {
	scope, ok := ctx.Value(runScopeKey{}).(RunScope)
	if !ok {
		return RunScope{}, false
	}
	scope = normalizeRunScope(scope)
	return scope, scope.OrganizationID != "" && scope.UserID != "" && scope.RunID != ""
}

func RequireRunScope(ctx context.Context) (RunScope, error) {
	scope, ok := RunScopeFromContext(ctx)
	if !ok {
		return RunScope{}, ErrUnauthenticated
	}
	return scope, nil
}

func normalizeRunScope(scope RunScope) RunScope {
	scope.OrganizationID = strings.TrimSpace(scope.OrganizationID)
	scope.UserID = strings.TrimSpace(scope.UserID)
	scope.ConversationType = strings.TrimSpace(scope.ConversationType)
	scope.ConversationID = strings.TrimSpace(scope.ConversationID)
	scope.SessionID = strings.TrimSpace(scope.SessionID)
	scope.RunID = strings.TrimSpace(scope.RunID)
	scope.AgentUID = strings.TrimSpace(scope.AgentUID)
	return scope
}
