-- Adds durable tenant-scoped Builder conversations.
-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS builder_threads (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    thread_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    organization_id VARCHAR(64) NOT NULL,
    user_id VARCHAR(64) NOT NULL,
    target_agent_uid CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NULL,
    title VARCHAR(256) NOT NULL DEFAULT '',
    status ENUM('active', 'archived') NOT NULL DEFAULT 'active',
    last_run_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NULL,
    last_message_at DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    archived_at DATETIME(6) NULL,
    lock_version BIGINT UNSIGNED NOT NULL DEFAULT 0,
    PRIMARY KEY (id),
    UNIQUE KEY uk_builder_threads_thread_id (thread_id),
    KEY idx_builder_threads_tenant_status (
        organization_id, user_id, status, updated_at, id
    ),
    KEY idx_builder_threads_target (
        organization_id, user_id, target_agent_uid
    ),
    CONSTRAINT fk_builder_threads_target_agent
        FOREIGN KEY (target_agent_uid) REFERENCES ontofly_agents (agent_uid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
-- +ontofly StatementEnd

-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS builder_turns (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    turn_uid CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    thread_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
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
    UNIQUE KEY uk_builder_turns_uid (turn_uid),
    KEY idx_builder_turns_thread_time (thread_id, created_at, id),
    KEY idx_builder_turns_run (run_id),
    CONSTRAINT fk_builder_turns_thread
        FOREIGN KEY (thread_id) REFERENCES builder_threads (thread_id) ON DELETE CASCADE,
    CONSTRAINT fk_builder_turns_run
        FOREIGN KEY (run_id) REFERENCES conversation_runs (run_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
-- +ontofly StatementEnd
