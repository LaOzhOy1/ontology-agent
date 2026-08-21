-- Adds tenant-scoped runtime context and trace persistence.
-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS session_messages (
    id BIGSERIAL PRIMARY KEY,
    session_id TEXT NOT NULL,
    role TEXT NOT NULL,
    content TEXT NOT NULL,
    tool_calls TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE session_messages
    ADD COLUMN IF NOT EXISTS organization_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS user_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS conversation_type TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS conversation_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS run_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS agent_uid TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ NULL;
CREATE INDEX IF NOT EXISTS idx_session_messages_scope
    ON session_messages(organization_id, user_id, session_id, created_at, id);
CREATE INDEX IF NOT EXISTS idx_session_messages_expiry
    ON session_messages(expires_at, id);
-- +ontofly StatementEnd

-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS chat_variables (
    session_id TEXT NOT NULL,
    name TEXT NOT NULL,
    value JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (session_id, name)
);
ALTER TABLE chat_variables
    ADD COLUMN IF NOT EXISTS organization_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS user_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS conversation_type TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS conversation_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ NULL;
ALTER TABLE chat_variables DROP CONSTRAINT IF EXISTS chat_variables_pkey;
ALTER TABLE chat_variables
    ADD PRIMARY KEY (organization_id, user_id, session_id, name);
CREATE INDEX IF NOT EXISTS idx_chat_variables_scope
    ON chat_variables(organization_id, user_id, session_id, name);
CREATE INDEX IF NOT EXISTS idx_chat_variables_expiry
    ON chat_variables(expires_at, session_id);
-- +ontofly StatementEnd

-- +ontofly StatementBegin
CREATE TABLE IF NOT EXISTS trace_events (
    id BIGSERIAL PRIMARY KEY,
    event_id UUID NOT NULL UNIQUE,
    run_id TEXT NOT NULL,
    organization_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    conversation_type TEXT NOT NULL,
    conversation_id TEXT NOT NULL,
    agent_uid TEXT NOT NULL,
    node_id TEXT NOT NULL,
    status TEXT NOT NULL,
    event_json JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_trace_events_scope_run
    ON trace_events(organization_id, user_id, run_id, created_at, id);
CREATE INDEX IF NOT EXISTS idx_trace_events_org_time
    ON trace_events(organization_id, created_at, id);
-- +ontofly StatementEnd
