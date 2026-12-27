-- Migration 003: Inbound updates deduplication & tracking
CREATE TABLE IF NOT EXISTS inbound_updates_dedup (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    source TEXT NOT NULL,
    bot_id TEXT NOT NULL,
    update_id TEXT NOT NULL,
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(source, bot_id, update_id)
);

CREATE INDEX idx_inbound_dedup_lookup ON inbound_updates_dedup(source, bot_id, update_id);

ALTER TABLE inbound_updates_dedup ENABLE ROW LEVEL SECURITY;
ALTER TABLE inbound_updates_dedup FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation_inbound_dedup ON inbound_updates_dedup
    FOR ALL
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::UUID)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::UUID);

GRANT SELECT, INSERT, UPDATE, DELETE ON inbound_updates_dedup TO parthasarathi_app;
