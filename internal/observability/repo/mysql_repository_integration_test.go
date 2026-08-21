//go:build integration

package repo

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"ontofly/internal/auth"
	"ontofly/internal/observability/model"
	"ontofly/internal/tenancy"
	dbmysql "ontofly/pkg/mysql"
)

func TestMySQLTraceRepositoryTenantAndAdminScopes(t *testing.T) {
	dsn := os.Getenv("ONTOAGENT_MYSQL_DSN")
	if dsn == "" {
		t.Skip("ONTOAGENT_MYSQL_DSN is not configured")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	db, err := dbmysql.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repository := NewMySQLRepository(db)
	runA := "00000000-0000-4000-8000-000000000711"
	runB := "00000000-0000-4000-8000-000000000712"
	runOtherOrg := "00000000-0000-4000-8000-000000000713"
	defer func() {
		cleanup, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanup, "DELETE FROM trace_events WHERE run_id IN (?, ?, ?)", runA, runB, runOtherOrg)
	}()
	for _, event := range []model.Event{
		{RunID: runA, OrganizationID: "trace-org", UserID: "trace-user-a", NodeID: "node-a", NodeType: "agent", Status: model.EventStatusCompleted, Timestamp: time.Now().UTC()},
		{RunID: runB, OrganizationID: "trace-org", UserID: "trace-user-b", NodeID: "node-b", NodeType: "agent", Status: model.EventStatusCompleted, Timestamp: time.Now().UTC()},
		{RunID: runOtherOrg, OrganizationID: "trace-other-org", UserID: "trace-user-c", NodeID: "node-c", NodeType: "agent", Status: model.EventStatusCompleted, Timestamp: time.Now().UTC()},
	} {
		if err := repository.RecordEvent(ctx, event); err != nil {
			t.Fatalf("record event %s: %v", event.RunID, err)
		}
	}

	userA := auth.ContextWithUser(ctx, &auth.UserContext{
		UserID: "trace-user-a", OrganizationID: "trace-org", Role: tenancy.RoleUser,
	})
	events, err := repository.ListTrace(userA, runA, "")
	if err != nil || len(events) != 1 {
		t.Fatalf("user-a own trace = %+v, error = %v", events, err)
	}
	events, err = repository.ListTrace(userA, runB, "")
	if err != nil || len(events) != 0 {
		t.Fatalf("user-a hidden trace = %+v, error = %v", events, err)
	}

	admin := auth.ContextWithUser(ctx, &auth.UserContext{
		UserID: "trace-admin", OrganizationID: "trace-org", Role: tenancy.RoleAdmin,
	})
	events, err = repository.ListTrace(admin, runB, "")
	if err != nil || len(events) != 1 {
		t.Fatalf("organization admin trace = %+v, error = %v", events, err)
	}
	events, err = repository.ListTrace(admin, runOtherOrg, "trace-other-org")
	if err != nil || len(events) != 0 {
		t.Fatalf("organization admin cross-org trace = %+v, error = %v", events, err)
	}

	platform := auth.ContextWithUser(ctx, &auth.UserContext{
		UserID: "trace-platform", Role: tenancy.RolePlatformAdmin,
	})
	if _, err := repository.ListTrace(platform, runA, ""); !errors.Is(err, tenancy.ErrForbidden) {
		t.Fatalf("platform trace without organization error = %v, want forbidden", err)
	}
	events, err = repository.ListTrace(platform, runOtherOrg, "trace-other-org")
	if err != nil || len(events) != 1 {
		t.Fatalf("platform scoped trace = %+v, error = %v", events, err)
	}
}
