package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"ontofly/internal/agentrun/model"
	"ontofly/internal/quota"
	"ontofly/internal/tenancy"
)

// SnapshotMySQLRepository persists tenant-scoped HITL snapshots alongside
// their authoritative conversation Runs.
type SnapshotMySQLRepository struct {
	db     *sql.DB
	limits quota.Limits
}

func NewSnapshotMySQLRepository(db *sql.DB) *SnapshotMySQLRepository {
	return &SnapshotMySQLRepository{db: db, limits: quota.DefaultLimits()}
}

func (r *SnapshotMySQLRepository) WithLimits(limits quota.Limits) *SnapshotMySQLRepository {
	r.limits = limits
	return r
}

func (r *SnapshotMySQLRepository) Save(ctx context.Context, snapshot model.RunSnapshot) error {
	scope, err := snapshotScope(ctx)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return fmt.Errorf("encode Run snapshot: %w", err)
	}
	if len(raw) > r.limits.SnapshotBytes {
		return quota.TooLarge(
			"snapshot_bytes", int64(len(raw)), r.limits.SnapshotBytes,
		)
	}
	result, err := r.db.ExecContext(ctx, `
INSERT INTO run_snapshots (
    run_id, organization_id, user_id, snapshot_json, expires_at
)
SELECT
    runs.run_id, runs.organization_id, runs.user_id, ?, DATE_ADD(CURRENT_TIMESTAMP(6), INTERVAL 7 DAY)
FROM conversation_runs AS runs
WHERE runs.run_id = ?
  AND runs.organization_id = ?
  AND runs.user_id = ?
  AND runs.status IN ('running', 'waiting_human')
ON DUPLICATE KEY UPDATE
    snapshot_json = VALUES(snapshot_json),
    expires_at = VALUES(expires_at),
    updated_at = CURRENT_TIMESTAMP(6)`,
		raw, snapshot.RunID, scope.OrganizationID, scope.UserID)
	if err != nil {
		return fmt.Errorf("save Run snapshot: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count saved Run snapshots: %w", err)
	}
	if rows == 0 {
		return tenancy.ErrNotFound
	}
	return nil
}

func (r *SnapshotMySQLRepository) Get(ctx context.Context, runID string) (*model.RunSnapshot, error) {
	scope, err := snapshotScope(ctx)
	if err != nil {
		return nil, err
	}
	var raw []byte
	err = r.db.QueryRowContext(ctx, `
SELECT snapshots.snapshot_json
FROM run_snapshots AS snapshots
JOIN conversation_runs AS runs
  ON runs.run_id = snapshots.run_id
WHERE snapshots.run_id = ?
  AND snapshots.organization_id = ?
  AND snapshots.user_id = ?
  AND runs.organization_id = ?
  AND runs.user_id = ?
  AND (snapshots.expires_at IS NULL OR snapshots.expires_at > CURRENT_TIMESTAMP(6))`,
		runID, scope.OrganizationID, scope.UserID,
		scope.OrganizationID, scope.UserID).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, tenancy.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get Run snapshot: %w", err)
	}
	var snapshot model.RunSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return nil, fmt.Errorf("decode Run snapshot: %w", err)
	}
	return &snapshot, nil
}

func (r *SnapshotMySQLRepository) Delete(ctx context.Context, runID string) error {
	scope, err := snapshotScope(ctx)
	if err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `
DELETE snapshots
FROM run_snapshots AS snapshots
JOIN conversation_runs AS runs
  ON runs.run_id = snapshots.run_id
WHERE snapshots.run_id = ?
  AND snapshots.organization_id = ?
  AND snapshots.user_id = ?
  AND runs.organization_id = ?
  AND runs.user_id = ?`,
		runID, scope.OrganizationID, scope.UserID,
		scope.OrganizationID, scope.UserID)
	if err != nil {
		return fmt.Errorf("delete Run snapshot: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count deleted Run snapshots: %w", err)
	}
	if rows == 0 {
		return tenancy.ErrNotFound
	}
	return nil
}

func snapshotScope(ctx context.Context) (tenancy.AccessScope, error) {
	scope, err := tenancy.RequireUser(ctx)
	if err != nil {
		return tenancy.AccessScope{}, err
	}
	if scope.Role == tenancy.RolePlatformAdmin || scope.OrganizationID == "" {
		return tenancy.AccessScope{}, tenancy.ErrForbidden
	}
	return scope, nil
}
