package quota

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
)

func AcquireMySQLLock(
	ctx context.Context,
	conn *sql.Conn,
	category,
	organizationID,
	userID string,
) (string, error) {
	sum := sha256.Sum256([]byte(category + "\x00" + organizationID + "\x00" + userID))
	name := "ontofly-quota-" + hex.EncodeToString(sum[:16])
	var acquired int
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, 5)", name).Scan(&acquired); err != nil {
		return "", fmt.Errorf("acquire quota lock: %w", err)
	}
	if acquired != 1 {
		return "", ErrTooManyRequests
	}
	return name, nil
}

func ReleaseMySQLLock(ctx context.Context, conn *sql.Conn, name string) {
	if conn == nil || name == "" {
		return
	}
	_, _ = conn.ExecContext(ctx, "SELECT RELEASE_LOCK(?)", name)
}
