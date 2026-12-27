-- Outbound deliveries outbox table for reliable at-least-once Telegram delivery
CREATE TABLE IF NOT EXISTS outbound_deliveries (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    inbound_message_id UUID NOT NULL UNIQUE,
    chat_id TEXT NOT NULL,
    payload TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    attempts INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_outbound_deliveries_tenant ON outbound_deliveries(tenant_id);

GRANT SELECT, INSERT, UPDATE, DELETE ON outbound_deliveries TO parthasarathi_app;
ALTER TABLE outbound_deliveries ENABLE ROW LEVEL SECURITY;
ALTER TABLE outbound_deliveries FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation_outbound_deliveries ON outbound_deliveries
    FOR ALL
    USING (tenant_id = nullif(current_setting('app.current_tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant_id', true), '')::uuid);
