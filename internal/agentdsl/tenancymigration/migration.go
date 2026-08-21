// Package tenancymigration audits and backfills legacy Agent definitions into
// the tenant-owned Agent resource model.
package tenancymigration

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// OwnerMapping assigns one legacy Agent key to a tenant owner.
type OwnerMapping struct {
	AgentKey       string `json:"agent_key"`
	OrganizationID string `json:"organization_id"`
	OwnerID        string `json:"owner_id"`
}

// MappingFile is the JSON contract accepted by the migration command.
type MappingFile struct {
	Agents []OwnerMapping `json:"agents"`
}

// AgentReport describes one legacy Agent's migration disposition.
type AgentReport struct {
	AgentKey       string
	Disposition    string
	OrganizationID string
	OwnerID        string
	Drafts         int
	Published      int
	Archived       int
}

// Report is safe to print because it never includes DSL content or credentials.
type Report struct {
	Agents             []AgentReport
	UnknownSystemSeeds []string
	Unresolved         []string
	Conflicts          []string
}

// Ready reports whether a formal backfill can proceed.
func (r Report) Ready() bool {
	return len(r.Unresolved) == 0 && len(r.Conflicts) == 0
}

type definitionGroup struct {
	AgentKey  string
	Drafts    int
	Published int
	Archived  int
	UIDCount  int
}

type resource struct {
	UID            string
	AgentKey       string
	ScopeKey       string
	OwnerType      string
	OwnerID        string
	OrganizationID string
}

// Inspect audits the current database without modifying it.
func Inspect(ctx context.Context, db *sql.DB, systemKeys []string, mappings []OwnerMapping) (Report, error) {
	if db == nil {
		return Report{}, errors.New("database is required")
	}
	groups, err := loadDefinitionGroups(ctx, db)
	if err != nil {
		return Report{}, err
	}
	resources, err := loadResources(ctx, db)
	if err != nil {
		return Report{}, err
	}
	return buildReport(groups, resources, systemKeys, mappings), nil
}

// Apply creates missing resources and links legacy definitions. It repeats the
// audit while holding row locks and refuses to write unless every Agent has an
// unambiguous owner.
func Apply(ctx context.Context, db *sql.DB, systemKeys []string, mappings []OwnerMapping) (Report, error) {
	if db == nil {
		return Report{}, errors.New("database is required")
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return Report{}, fmt.Errorf("begin tenant migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	groups, err := loadDefinitionGroupsTx(ctx, tx, true)
	if err != nil {
		return Report{}, err
	}
	resources, err := loadResourcesTx(ctx, tx, true)
	if err != nil {
		return Report{}, err
	}
	report := buildReport(groups, resources, systemKeys, mappings)
	if !report.Ready() {
		return report, errors.New("tenant migration has unresolved agents or conflicts")
	}

	resourceByKey := make(map[string]resource, len(resources))
	for _, current := range resources {
		resourceByKey[current.AgentKey] = current
	}
	for _, agent := range report.Agents {
		current, exists := resourceByKey[agent.AgentKey]
		if !exists {
			uid, err := newUUID()
			if err != nil {
				return report, err
			}
			ownerType := "user"
			scopeKey := userScopeKey(agent.OrganizationID, agent.OwnerID)
			if agent.Disposition == "system" {
				ownerType = "system"
				scopeKey = "system"
			}
			_, err = tx.ExecContext(ctx, `
INSERT INTO ontofly_agents (
    agent_uid, agent_key, scope_key, owner_type, owner_id,
    organization_id, status, created_by
) VALUES (?, ?, ?, ?, ?, ?, 'active', 'agent-tenancy-migrate')`,
				uid, agent.AgentKey, scopeKey, ownerType, agent.OwnerID, agent.OrganizationID)
			if err != nil {
				return report, fmt.Errorf("create Agent resource %q: %w", agent.AgentKey, err)
			}
			current = resource{UID: uid, AgentKey: agent.AgentKey}
		}
		result, err := tx.ExecContext(ctx, `
UPDATE ontofly_agent_definitions
SET agent_uid = ?
WHERE agent_id = ?
  AND agent_uid IS NULL`, current.UID, agent.AgentKey)
		if err != nil {
			return report, fmt.Errorf("link Agent definitions %q: %w", agent.AgentKey, err)
		}
		if _, err := result.RowsAffected(); err != nil {
			return report, fmt.Errorf("count linked Agent definitions %q: %w", agent.AgentKey, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return report, fmt.Errorf("commit tenant migration: %w", err)
	}
	return report, nil
}

func loadDefinitionGroups(ctx context.Context, db *sql.DB) ([]definitionGroup, error) {
	return queryDefinitionGroups(ctx, db, false)
}

func loadDefinitionGroupsTx(ctx context.Context, tx *sql.Tx, lock bool) ([]definitionGroup, error) {
	return queryDefinitionGroups(ctx, tx, lock)
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func queryDefinitionGroups(ctx context.Context, db queryer, lock bool) ([]definitionGroup, error) {
	query := `
SELECT
    agent_id,
    SUM(state = 'draft'),
    SUM(state = 'published'),
    SUM(state = 'archived'),
    COUNT(DISTINCT agent_uid)
FROM ontofly_agent_definitions
GROUP BY agent_id
ORDER BY agent_id`
	if lock {
		query += " FOR UPDATE"
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("inspect Agent definitions: %w", err)
	}
	defer rows.Close()
	var groups []definitionGroup
	for rows.Next() {
		var group definitionGroup
		if err := rows.Scan(&group.AgentKey, &group.Drafts, &group.Published, &group.Archived, &group.UIDCount); err != nil {
			return nil, fmt.Errorf("scan Agent definition audit: %w", err)
		}
		groups = append(groups, group)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Agent definition audit: %w", err)
	}
	return groups, nil
}

func loadResources(ctx context.Context, db *sql.DB) ([]resource, error) {
	return queryResources(ctx, db, false)
}

func loadResourcesTx(ctx context.Context, tx *sql.Tx, lock bool) ([]resource, error) {
	return queryResources(ctx, tx, lock)
}

func queryResources(ctx context.Context, db queryer, lock bool) ([]resource, error) {
	query := `
SELECT agent_uid, agent_key, scope_key, owner_type, owner_id, organization_id
FROM ontofly_agents
ORDER BY agent_key`
	if lock {
		query += " FOR UPDATE"
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("inspect Agent resources: %w", err)
	}
	defer rows.Close()
	var resources []resource
	for rows.Next() {
		var current resource
		if err := rows.Scan(
			&current.UID,
			&current.AgentKey,
			&current.ScopeKey,
			&current.OwnerType,
			&current.OwnerID,
			&current.OrganizationID,
		); err != nil {
			return nil, fmt.Errorf("scan Agent resource audit: %w", err)
		}
		resources = append(resources, current)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Agent resource audit: %w", err)
	}
	return resources, nil
}

func buildReport(groups []definitionGroup, resources []resource, systemKeys []string, mappings []OwnerMapping) Report {
	report := Report{}
	system := normalizeSystemKeys(systemKeys)
	owners, ownerConflicts := normalizeMappings(mappings)
	report.Conflicts = append(report.Conflicts, ownerConflicts...)

	groupByKey := make(map[string]definitionGroup, len(groups))
	for _, group := range groups {
		groupByKey[group.AgentKey] = group
	}
	for key := range system {
		if _, exists := groupByKey[key]; !exists {
			report.UnknownSystemSeeds = append(report.UnknownSystemSeeds, key)
		}
	}

	resourceByKey := make(map[string]resource, len(resources))
	for _, current := range resources {
		if previous, exists := resourceByKey[current.AgentKey]; exists && previous.UID != current.UID {
			report.Conflicts = append(report.Conflicts, fmt.Sprintf("agent %q has multiple resource rows", current.AgentKey))
			continue
		}
		resourceByKey[current.AgentKey] = current
	}

	for _, group := range groups {
		item := AgentReport{
			AgentKey: group.AgentKey, Drafts: group.Drafts,
			Published: group.Published, Archived: group.Archived,
		}
		if group.Drafts > 1 {
			report.Conflicts = append(report.Conflicts, fmt.Sprintf("agent %q has %d drafts", group.AgentKey, group.Drafts))
		}
		if group.Published > 1 {
			report.Conflicts = append(report.Conflicts, fmt.Sprintf("agent %q has %d current published definitions", group.AgentKey, group.Published))
		}
		if group.UIDCount > 1 {
			report.Conflicts = append(report.Conflicts, fmt.Sprintf("agent %q references multiple resource UIDs", group.AgentKey))
		}

		if current, exists := resourceByKey[group.AgentKey]; exists {
			item.Disposition = current.OwnerType
			item.OrganizationID = current.OrganizationID
			item.OwnerID = current.OwnerID
			if err := validateResource(current); err != nil {
				report.Conflicts = append(report.Conflicts, err.Error())
			}
		} else if _, exists := system[group.AgentKey]; exists {
			item.Disposition = "system"
		} else if owner, exists := owners[group.AgentKey]; exists {
			item.Disposition = "user"
			item.OrganizationID = owner.OrganizationID
			item.OwnerID = owner.OwnerID
		} else {
			item.Disposition = "unresolved"
			report.Unresolved = append(report.Unresolved, group.AgentKey)
		}
		report.Agents = append(report.Agents, item)
	}
	sort.Strings(report.UnknownSystemSeeds)
	sort.Strings(report.Unresolved)
	sort.Strings(report.Conflicts)
	return report
}

func normalizeSystemKeys(keys []string) map[string]struct{} {
	result := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		if key = strings.TrimSpace(key); key != "" {
			result[key] = struct{}{}
		}
	}
	return result
}

func normalizeMappings(mappings []OwnerMapping) (map[string]OwnerMapping, []string) {
	result := make(map[string]OwnerMapping, len(mappings))
	scopeKeys := map[string]string{}
	var conflicts []string
	for _, mapping := range mappings {
		mapping.AgentKey = strings.TrimSpace(mapping.AgentKey)
		mapping.OrganizationID = strings.TrimSpace(mapping.OrganizationID)
		mapping.OwnerID = strings.TrimSpace(mapping.OwnerID)
		switch {
		case mapping.AgentKey == "":
			conflicts = append(conflicts, "owner mapping has an empty agent_key")
			continue
		case mapping.OrganizationID == "":
			conflicts = append(conflicts, fmt.Sprintf("agent %q mapping has an empty organization_id", mapping.AgentKey))
			continue
		case mapping.OwnerID == "":
			conflicts = append(conflicts, fmt.Sprintf("agent %q mapping has an empty owner_id", mapping.AgentKey))
			continue
		}
		if _, exists := result[mapping.AgentKey]; exists {
			conflicts = append(conflicts, fmt.Sprintf("agent %q has duplicate owner mappings", mapping.AgentKey))
			continue
		}
		scopeKey := userScopeKey(mapping.OrganizationID, mapping.OwnerID) + "\x00" + mapping.AgentKey
		if previous, exists := scopeKeys[scopeKey]; exists {
			conflicts = append(conflicts, fmt.Sprintf("agents %q and %q map to the same scoped key", previous, mapping.AgentKey))
			continue
		}
		result[mapping.AgentKey] = mapping
		scopeKeys[scopeKey] = mapping.AgentKey
	}
	return result, conflicts
}

func validateResource(current resource) error {
	switch current.OwnerType {
	case "system":
		if current.ScopeKey != "system" || current.OwnerID != "" || current.OrganizationID != "" {
			return fmt.Errorf("system agent %q has invalid ownership fields", current.AgentKey)
		}
	case "user":
		if current.OwnerID == "" || current.OrganizationID == "" ||
			current.ScopeKey != userScopeKey(current.OrganizationID, current.OwnerID) {
			return fmt.Errorf("user agent %q has invalid ownership fields", current.AgentKey)
		}
	default:
		return fmt.Errorf("agent %q has unsupported owner_type %q", current.AgentKey, current.OwnerType)
	}
	return nil
}

func userScopeKey(organizationID, ownerID string) string {
	return "org:" + organizationID + ":user:" + ownerID
}

func newUUID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate Agent UID: %w", err)
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(raw[:])
	return encoded[0:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" +
		encoded[16:20] + "-" + encoded[20:32], nil
}
