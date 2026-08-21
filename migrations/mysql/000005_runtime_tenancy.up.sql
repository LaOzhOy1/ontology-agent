-- Adds tenant-scoped runtime context and trace persistence.
-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS session_messages (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    session_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    organization_id VARCHAR(64) NOT NULL,
    user_id VARCHAR(64) NOT NULL,
    conversation_type VARCHAR(32) NOT NULL,
    conversation_id VARCHAR(64) NOT NULL,
    run_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    agent_uid VARCHAR(128) NOT NULL,
    role ENUM('user', 'assistant') NOT NULL,
    content MEDIUMTEXT NOT NULL,
    tool_calls MEDIUMTEXT NOT NULL,
    expires_at DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    KEY idx_session_messages_scope (
        organization_id, user_id, session_id, created_at, id
    ),
    KEY idx_session_messages_expiry (expires_at, id),
    KEY idx_session_messages_run (run_id, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
-- +ontofly StatementEnd

-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS chat_variables (
    organization_id VARCHAR(64) NOT NULL,
    user_id VARCHAR(64) NOT NULL,
    conversation_type VARCHAR(32) NOT NULL,
    conversation_id VARCHAR(64) NOT NULL,
    session_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    name VARCHAR(128) NOT NULL,
    value JSON NOT NULL,
    expires_at DATETIME(6) NULL,
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)
        ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (organization_id, user_id, session_id, name),
    KEY idx_chat_variables_conversation (
        organization_id, user_id, conversation_type, conversation_id
    ),
    KEY idx_chat_variables_expiry (expires_at, session_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
-- +ontofly StatementEnd

-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS trace_events (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    event_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    run_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    organization_id VARCHAR(64) NOT NULL,
    user_id VARCHAR(64) NOT NULL,
    conversation_type VARCHAR(32) NOT NULL,
    conversation_id VARCHAR(64) NOT NULL,
    agent_uid VARCHAR(128) NOT NULL,
    node_id VARCHAR(128) NOT NULL,
    status VARCHAR(32) NOT NULL,
    event_json JSON NOT NULL,
    created_at DATETIME(6) NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_trace_events_event_id (event_id),
    KEY idx_trace_events_scope_run (
        organization_id, user_id, run_id, created_at, id
    ),
    KEY idx_trace_events_org_time (organization_id, created_at, id),
    KEY idx_trace_events_conversation (
        organization_id, user_id, conversation_type, conversation_id, created_at
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
-- +ontofly StatementEnd
