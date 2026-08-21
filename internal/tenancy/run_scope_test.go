package tenancy

import (
	"context"
	"errors"
	"testing"
)

func TestRunScopeContextRoundTripNormalizesValues(t *testing.T) {
	ctx := ContextWithRunScope(context.Background(), RunScope{
		OrganizationID:   " org-a ",
		UserID:           " user-a ",
		ConversationType: " chat ",
		ConversationID:   " chat-a ",
		SessionID:        " session-a ",
		RunID:            " run-a ",
		AgentUID:         " agent-a ",
	})

	scope, err := RequireRunScope(ctx)
	if err != nil {
		t.Fatalf("RequireRunScope() error = %v", err)
	}
	want := RunScope{
		OrganizationID:   "org-a",
		UserID:           "user-a",
		ConversationType: "chat",
		ConversationID:   "chat-a",
		SessionID:        "session-a",
		RunID:            "run-a",
		AgentUID:         "agent-a",
	}
	if scope != want {
		t.Fatalf("scope = %#v, want %#v", scope, want)
	}
}

func TestRequireRunScopeRejectsMissingIdentity(t *testing.T) {
	tests := []struct {
		name  string
		scope *RunScope
	}{
		{name: "missing context"},
		{name: "missing organization", scope: &RunScope{UserID: "user-a", RunID: "run-a"}},
		{name: "missing user", scope: &RunScope{OrganizationID: "org-a", RunID: "run-a"}},
		{name: "missing run", scope: &RunScope{OrganizationID: "org-a", UserID: "user-a"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.scope != nil {
				ctx = ContextWithRunScope(ctx, *tc.scope)
			}
			if _, err := RequireRunScope(ctx); !errors.Is(err, ErrUnauthenticated) {
				t.Fatalf("RequireRunScope() error = %v, want ErrUnauthenticated", err)
			}
		})
	}
}
