-- Parthasarathi Phase 3 Execution Events & Tool Invocations Migration

-- Execution events
CREATE TABLE IF NOT EXISTS execution_events (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    execution_id UUID NOT NULL,
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    event_type TEXT NOT NULL,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    FOREIGN KEY (execution_id, tenant_id) REFERENCES executions(id, tenant_id) ON DELETE CASCADE
);
CREATE INDEX idx_execution_events_tenant ON execution_events(tenant_id);
CREATE INDEX idx_execution_events_exec ON execution_events(execution_id);

GRANT SELECT, INSERT, UPDATE, DELETE ON execution_events TO parthasarathi_app;
ALTER TABLE execution_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE execution_events FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation_execution_events ON execution_events
    FOR ALL
    USING (tenant_id = nullif(current_setting('app.current_tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant_id', true), '')::uuid);

-- Tool invocation records
CREATE TABLE IF NOT EXISTS tool_invocations (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    execution_id UUID NOT NULL,
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    tool_name TEXT NOT NULL,
    arguments JSONB NOT NULL DEFAULT '{}'::jsonb,
    result JSONB NOT NULL DEFAULT '{}'::jsonb,
    success BOOLEAN NOT NULL DEFAULT FALSE,
    error TEXT,
    duration_ms INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    FOREIGN KEY (execution_id, tenant_id) REFERENCES executions(id, tenant_id) ON DELETE CASCADE
);
CREATE INDEX idx_tool_invocations_tenant ON tool_invocations(tenant_id);
CREATE INDEX idx_tool_invocations_exec ON tool_invocations(execution_id);

GRANT SELECT, INSERT, UPDATE, DELETE ON tool_invocations TO parthasarathi_app;
ALTER TABLE tool_invocations ENABLE ROW LEVEL SECURITY;
ALTER TABLE tool_invocations FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation_tool_invocations ON tool_invocations
    FOR ALL
    USING (tenant_id = nullif(current_setting('app.current_tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant_id', true), '')::uuid);
