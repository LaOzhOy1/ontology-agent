//go:build integration

package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"ontofly/internal/agentdsl/model"
	"ontofly/internal/tenancy"
	dbmysql "ontofly/pkg/mysql"
)

func TestMySQLRepositoryTenantIsolationAndConcurrentPublish(t *testing.T) {
	dsn := os.Getenv("ONTOAGENT_MYSQL_DSN")
	if dsn == "" {
		t.Skip("ONTOAGENT_MYSQL_DSN is not configured")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	db, err := dbmysql.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open MySQL: %v", err)
	}
	defer db.Close()
	repository := NewMySQLRepository(db)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	agentKey := "tenant-integration-" + suffix
	orgA := "integration-org-a-" + suffix
	orgB := "integration-org-b-" + suffix
	userA := tenancy.AccessScope{UserID: "user-a", OrganizationID: orgA, Role: tenancy.RoleUser}
	userB := tenancy.AccessScope{UserID: "user-b", OrganizationID: orgA, Role: tenancy.RoleUser}
	adminA := tenancy.AccessScope{UserID: "admin-a", OrganizationID: orgA, Role: tenancy.RoleAdmin}
	adminB := tenancy.AccessScope{UserID: "admin-b", OrganizationID: orgB, Role: tenancy.RoleAdmin}
	definition := model.AgentDefinition{
		ID: agentKey,
		Nodes: []model.Node{
			{ID: "trigger", Type: model.NodeTypeTrigger},
			{ID: "end", Type: model.NodeTypeEnd},
		},
		Edges: []model.Edge{{From: "trigger", To: "end"}},
	}

	if err := repository.UpdateDraftForScope(ctx, userA, agentKey, definition); err != nil {
		t.Fatalf("create user-a Agent: %v", err)
	}
	if err := repository.UpdateDraftForScope(ctx, userB, agentKey, definition); err != nil {
		t.Fatalf("create user-b Agent with the same key: %v", err)
	}
	uidA := findAgentUID(t, ctx, repository, userA, agentKey)
	uidB := findAgentUID(t, ctx, repository, userB, agentKey)
	systemUID := seedSystemAgent(t, ctx, db, agentKey, definition)
	if uidA == uidB {
		t.Fatalf("tenant Agents share UID %q", uidA)
	}
	defer cleanupTenantAgents(t, db, uidA, uidB, systemUID)

	if _, err := repository.GetDraftForScope(ctx, userB, uidA); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("user-b reading user-a Agent error = %v, want not found", err)
	}
	if _, err := repository.GetDraftForScope(ctx, adminA, uidA); err != nil {
		t.Fatalf("org-a admin reading user-a Agent: %v", err)
	}
	if _, err := repository.GetDraftForScope(ctx, adminB, uidA); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("org-b admin reading org-a Agent error = %v, want not found", err)
	}
	if _, err := repository.GetDraftForScope(ctx, adminA, agentKey); !errors.Is(err, tenancy.ErrConflict) {
		t.Fatalf("admin resolving ambiguous legacy key error = %v, want conflict", err)
	}
	if err := repository.UpdateDraftForScope(ctx, userA, "agent-builder", definition); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("user creating reserved Agent key error = %v, want not found", err)
	}

	var wait sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, publishErr := repository.PublishForScope(ctx, userA, uidA)
			errs <- publishErr
		}()
	}
	wait.Wait()
	close(errs)
	for publishErr := range errs {
		if publishErr != nil {
			t.Fatalf("concurrent publish: %v", publishErr)
		}
	}

	var current, archived int
	if err := db.QueryRowContext(ctx, `
SELECT
    SUM(state = 'published'),
    SUM(state = 'archived')
FROM ontofly_agent_definitions
WHERE agent_uid = ?`, uidA).Scan(&current, &archived); err != nil {
		t.Fatalf("inspect publish states: %v", err)
	}
	if current != 1 || archived != 1 {
		t.Fatalf("publish states current=%d archived=%d, want 1/1", current, archived)
	}
	var archivedRecordID uint64
	if err := db.QueryRowContext(ctx, `
SELECT id
FROM ontofly_agent_definitions
WHERE agent_uid = ?
  AND state = 'archived'
ORDER BY id
LIMIT 1`, uidA).Scan(&archivedRecordID); err != nil {
		t.Fatalf("find archived definition record: %v", err)
	}
	pinned, err := repository.GetDefinitionRecordForScope(ctx, userA, uidA, archivedRecordID)
	if err != nil || pinned.ID != agentKey {
		t.Fatalf("load pinned archived definition = %+v, error = %v", pinned, err)
	}
	if _, err := repository.GetDefinitionRecordForScope(ctx, userB, uidA, archivedRecordID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-tenant pinned definition error = %v, want not found", err)
	}

	var auditCount, metadataCount int
	if err := db.QueryRowContext(ctx, `
SELECT COUNT(*), SUM(metadata IS NOT NULL)
FROM audit_events
WHERE resource_type = 'agent'
  AND resource_id = ?
  AND actor_user_id = ?
  AND organization_id = ?`, uidA, userA.UserID, userA.OrganizationID).Scan(&auditCount, &metadataCount); err != nil {
		t.Fatalf("inspect Agent audit events: %v", err)
	}
	if auditCount != 3 || metadataCount != 0 {
		t.Fatalf("audit count=%d metadata_count=%d, want 3/0", auditCount, metadataCount)
	}

	if err := repository.ArchiveForScope(ctx, userB, uidB); err != nil {
		t.Fatalf("archive user-b Agent: %v", err)
	}
	if _, err := repository.GetDraftForScope(ctx, userB, uidB); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("read archived Agent error = %v, want not found", err)
	}

	platform := tenancy.AccessScope{UserID: "platform-admin", Role: tenancy.RolePlatformAdmin}
	if err := repository.UpdateSystemDraft(ctx, adminA, systemUID, definition); !errors.Is(err, tenancy.ErrForbidden) {
		t.Fatalf("org admin updating system Agent error = %v, want forbidden", err)
	}
	systemDraft, err := repository.GetSystemDraft(ctx, agentKey)
	if err != nil {
		t.Fatalf("get system Agent among same-key user Agents: %v", err)
	}
	if systemDraft.ID != agentKey {
		t.Fatalf("system draft id = %q, want %q", systemDraft.ID, agentKey)
	}
	systemDraft.ID = "must-not-be-persisted"
	if err := repository.UpdateSystemDraft(ctx, platform, systemUID, *systemDraft); err != nil {
		t.Fatalf("platform update system Agent by UID: %v", err)
	}
	systemDraft, err = repository.GetSystemDraft(ctx, systemUID)
	if err != nil {
		t.Fatalf("reload system Agent by UID: %v", err)
	}
	if systemDraft.ID != agentKey {
		t.Fatalf("canonical system draft id = %q, want %q", systemDraft.ID, agentKey)
	}
	if _, err := repository.PublishSystem(ctx, platform, systemUID); err != nil {
		t.Fatalf("platform publish system Agent: %v", err)
	}
	var systemAuditCount int
	if err := db.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM audit_events
WHERE resource_id = ?
  AND actor_user_id = 'platform-admin'
  AND action IN ('system_agent.update_draft', 'system_agent.publish')
  AND metadata IS NULL`, systemUID).Scan(&systemAuditCount); err != nil {
		t.Fatalf("inspect system Agent audit events: %v", err)
	}
	if systemAuditCount != 2 {
		t.Fatalf("system Agent audit count = %d, want 2", systemAuditCount)
	}
}

func findAgentUID(
	t *testing.T,
	ctx context.Context,
	repository *MySQLRepository,
	scope tenancy.AccessScope,
	agentKey string,
) string {
	t.Helper()
	agents, err := repository.ListAgentsForScope(ctx, scope)
	if err != nil {
		t.Fatalf("list scoped Agents: %v", err)
	}
	for _, agent := range agents {
		if agent.AgentID == agentKey {
			return agent.AgentUID
		}
	}
	t.Fatalf("Agent %q not found in scoped list", agentKey)
	return ""
}

func cleanupTenantAgents(t *testing.T, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, uids ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, uid := range uids {
		if _, err := db.ExecContext(ctx, "DELETE FROM audit_events WHERE resource_type = 'agent' AND resource_id = ?", uid); err != nil {
			t.Errorf("cleanup Agent audit events: %v", err)
		}
		if _, err := db.ExecContext(ctx, "DELETE FROM ontofly_agent_definitions WHERE agent_uid = ?", uid); err != nil {
			t.Errorf("cleanup Agent definitions: %v", err)
		}
		if _, err := db.ExecContext(ctx, "DELETE FROM ontofly_agents WHERE agent_uid = ?", uid); err != nil {
			t.Errorf("cleanup Agent resource: %v", err)
		}
	}
}

func seedSystemAgent(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	agentKey string,
	definition model.AgentDefinition,
) string {
	t.Helper()
	var uid string
	if err := db.QueryRowContext(ctx, "SELECT UUID()").Scan(&uid); err != nil {
		t.Fatalf("generate system Agent UID: %v", err)
	}
	content, err := json.Marshal(definition)
	if err != nil {
		t.Fatalf("marshal system Agent definition: %v", err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin system Agent seed: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO ontofly_agents (
    agent_uid, agent_key, scope_key, owner_type, owner_id,
    organization_id, status, created_by
) VALUES (?, ?, 'system', 'system', '', '', 'active', 'integration-test')`, uid, agentKey); err != nil {
		t.Fatalf("insert system Agent resource: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO ontofly_agent_definitions (
    agent_uid, agent_id, state, dsl_content
) VALUES (?, ?, 'draft', ?)`, uid, agentKey, content); err != nil {
		t.Fatalf("insert system Agent draft: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit system Agent seed: %v", err)
	}
	return uid
}
