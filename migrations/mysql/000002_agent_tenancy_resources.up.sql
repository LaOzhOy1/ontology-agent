-- Adds the tenant-owned Agent resource layer without removing legacy agent_id access.
-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS ontofly_agents (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    agent_uid CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    agent_key VARCHAR(128) NOT NULL,
    scope_key VARCHAR(191) NOT NULL,
    owner_type ENUM('user', 'system') NOT NULL,
    owner_id VARCHAR(64) NOT NULL DEFAULT '',
    organization_id VARCHAR(64) NOT NULL DEFAULT '',
    status ENUM('active', 'archived') NOT NULL DEFAULT 'active',
    created_by VARCHAR(64) NOT NULL DEFAULT '',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    deleted_at DATETIME(6) NULL,
    lock_version BIGINT UNSIGNED NOT NULL DEFAULT 0,
    PRIMARY KEY (id),
    UNIQUE KEY uk_ontofly_agents_uid (agent_uid),
    UNIQUE KEY uk_ontofly_agents_scope_key (scope_key, agent_key),
    KEY idx_ontofly_agents_org_owner (organization_id, owner_id, status),
    KEY idx_ontofly_agents_status_updated (status, updated_at, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
-- +ontofly StatementEnd

-- +ontofly StatementBegin
ALTER TABLE ontofly_agent_definitions
    ADD COLUMN agent_uid CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NULL AFTER id,
    ADD KEY idx_agent_uid_state (agent_uid, state)
-- +ontofly StatementEnd

-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS audit_events (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    event_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    organization_id VARCHAR(64) NOT NULL DEFAULT '',
    actor_user_id VARCHAR(64) NOT NULL,
    actor_role VARCHAR(32) NOT NULL,
    action VARCHAR(64) NOT NULL,
    resource_type VARCHAR(64) NOT NULL,
    resource_id VARCHAR(128) NOT NULL,
    result VARCHAR(32) NOT NULL,
    request_id VARCHAR(128) NOT NULL DEFAULT '',
    metadata JSON NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uk_audit_events_event_id (event_id),
    KEY idx_audit_events_org_created (organization_id, created_at, id),
    KEY idx_audit_events_resource (resource_type, resource_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
-- +ontofly StatementEnd

-- +ontofly StatementBegin
INSERT INTO ontofly_agents (
    agent_uid,
    agent_key,
    scope_key,
    owner_type,
    owner_id,
    organization_id,
    status,
    created_by
)
SELECT
    UUID(),
    definitions.agent_id,
    'system',
    'system',
    '',
    '',
    'active',
    'round1-migration'
FROM (
    SELECT DISTINCT agent_id
    FROM ontofly_agent_definitions
    WHERE agent_id IN ('agent-builder', 'default-data-query-agent')
) AS definitions
LEFT JOIN ontofly_agents AS resources
    ON resources.scope_key = 'system'
   AND resources.agent_key = definitions.agent_id
WHERE resources.id IS NULL
-- +ontofly StatementEnd

-- +ontofly StatementBegin
UPDATE ontofly_agent_definitions AS definitions
JOIN ontofly_agents AS resources
  ON resources.scope_key = 'system'
 AND resources.agent_key = definitions.agent_id
SET definitions.agent_uid = resources.agent_uid
WHERE definitions.agent_uid IS NULL
  AND definitions.agent_id IN ('agent-builder', 'default-data-query-agent')
-- +ontofly StatementEnd
