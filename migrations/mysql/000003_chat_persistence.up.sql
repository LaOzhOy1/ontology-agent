-- Adds tenant-scoped Chat persistence and reliable conversation runs.
-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS chats (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    chat_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    organization_id VARCHAR(64) NOT NULL,
    user_id VARCHAR(64) NOT NULL,
    agent_uid CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    title VARCHAR(256) NOT NULL DEFAULT '',
    status ENUM('active', 'archived') NOT NULL DEFAULT 'active',
    last_run_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NULL,
    last_message_at DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    archived_at DATETIME(6) NULL,
    lock_version BIGINT UNSIGNED NOT NULL DEFAULT 0,
    PRIMARY KEY (id),
    UNIQUE KEY uk_chats_chat_id (chat_id),
    KEY idx_chats_tenant_status (organization_id, user_id, status, updated_at, id),
    KEY idx_chats_tenant_agent (organization_id, user_id, agent_uid),
    CONSTRAINT fk_chats_agent
        FOREIGN KEY (agent_uid) REFERENCES ontofly_agents (agent_uid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
-- +ontofly StatementEnd

-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS conversation_runs (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    run_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    conversation_type ENUM('chat', 'builder') NOT NULL,
    conversation_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    organization_id VARCHAR(64) NOT NULL,
    user_id VARCHAR(64) NOT NULL,
    agent_uid CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    status ENUM(
        'queued',
        'running',
        'waiting_human',
        'completed',
        'failed',
        'interrupted'
    ) NOT NULL DEFAULT 'queued',
    client_request_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    definition_record_id BIGINT UNSIGNED NOT NULL,
    session_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    lease_owner VARCHAR(128) NOT NULL DEFAULT '',
    lease_expires_at DATETIME(6) NULL,
    started_at DATETIME(6) NULL,
    completed_at DATETIME(6) NULL,
    error_code VARCHAR(64) NOT NULL DEFAULT '',
    error_message VARCHAR(1024) NOT NULL DEFAULT '',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uk_conversation_runs_run_id (run_id),
    UNIQUE KEY uk_conversation_runs_idempotency (
        organization_id,
        user_id,
        conversation_type,
        conversation_id,
        client_request_id
    ),
    KEY idx_conversation_runs_active (
        organization_id,
        user_id,
        conversation_type,
        conversation_id,
        status,
        created_at
    ),
    KEY idx_conversation_runs_stale (status, lease_expires_at, updated_at),
    KEY idx_conversation_runs_definition (definition_record_id),
    CONSTRAINT fk_conversation_runs_agent
        FOREIGN KEY (agent_uid) REFERENCES ontofly_agents (agent_uid),
    CONSTRAINT fk_conversation_runs_definition
        FOREIGN KEY (definition_record_id) REFERENCES ontofly_agent_definitions (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
-- +ontofly StatementEnd

-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS chat_messages (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    message_uid CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    chat_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    run_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NULL,
    role ENUM('user', 'assistant', 'system', 'tool') NOT NULL,
    status ENUM(
        'pending',
        'streaming',
        'completed',
        'failed',
        'interrupted'
    ) NOT NULL,
    content MEDIUMTEXT NOT NULL,
    metadata JSON NULL,
    error_code VARCHAR(64) NOT NULL DEFAULT '',
    error_message VARCHAR(1024) NOT NULL DEFAULT '',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uk_chat_messages_uid (message_uid),
    KEY idx_chat_messages_chat_time (chat_id, created_at, id),
    KEY idx_chat_messages_run (run_id),
    CONSTRAINT fk_chat_messages_chat
        FOREIGN KEY (chat_id) REFERENCES chats (chat_id) ON DELETE CASCADE,
    CONSTRAINT fk_chat_messages_run
        FOREIGN KEY (run_id) REFERENCES conversation_runs (run_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
-- +ontofly StatementEnd

-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS run_snapshots (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    run_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    organization_id VARCHAR(64) NOT NULL,
    user_id VARCHAR(64) NOT NULL,
    snapshot_json JSON NOT NULL,
    expires_at DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uk_run_snapshots_run_id (run_id),
    KEY idx_run_snapshots_expiry (expires_at, id),
    KEY idx_run_snapshots_tenant (organization_id, user_id, run_id),
    CONSTRAINT fk_run_snapshots_run
        FOREIGN KEY (run_id) REFERENCES conversation_runs (run_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
-- +ontofly StatementEnd
