# Phase 4 Architecture & Implementation Plan — Integrations & MVP Beta

## Overview
Phase 4 transitions Parthasarathi from a single-agent execution engine into a fully extensible, multi-tenant agent platform capable of connecting external services (MCP servers, Google Workspace), managing OAuth lifecycles securely under tenant isolation, exposing dynamic tools to agents, and metering usage for billing.

---

## Roadmap Breakdown

### 4A — Integration Architecture
- **Provider Registry & Interfaces**: Define unified Go interfaces (`IntegrationProvider`, `CredentialManager`) for external third-party integrations.
- **Credential Storage & Encryption**: Securely store tenant-scoped OAuth tokens, API keys, and service credentials in PostgreSQL with RLS and column-level encryption at rest.
- **OAuth Lifecycle Management**: Standardized authorization code exchange, automatic token refresh, expiry tracking, and revocation handling.
- **Tenant Isolation**: Ensure all integration credentials and connected accounts are strictly scoped to `tenant_id` and enforced via PostgreSQL RLS policies.

### 4B — MCP Integration Gateway
- **MCP Server Registration**: Allow tenants or admins to register Model Context Protocol (MCP) servers (stdio, SSE, or remote HTTP).
- **Discovery & Connection Lifecycle**: Health checks, automatic reconnection, and dynamic capability discovery.
- **Tool Exposure**: Bridge MCP tools directly into the Parthasarathi `ToolRegistry` dynamically per tenant session.
- **Execution Routing & Error Handling**: Sandboxed tool invocation routing, structured error recovery, and auditing.

### 4C — First-Party Integrations (Google Workspace)
- **Scope & Services**:
  - Gmail (threads, labels, search, sending drafts with explicit approval).
  - Google Calendar (list, create, update, search events).
  - Google Drive / Docs (read doc content, search files).
- **OAuth & Token Management**: Integration with custom Google OAuth client credentials (`google_token.json` equivalent or tenant-specific secrets).

### 4D — Agent Integration Experience
- **Tenant Dashboard / API**: Endpoints for tenants to connect/disconnect accounts, authorize specific tools, inspect permissions, and audit invocation logs.
- **Dynamic Tool Discovery**: The agent runtime queries available tools for the active tenant dynamically during execution.

### 4E — MVP Billing and Metering
- **Usage Ledger Expansion**: Track model token usage, tool invocation counts, MCP API calls, and integration bandwidth.
- **Tenant Quotas**: Enforce soft and hard limits on token budgets and API calls per billing period.
- **Cost Calculation**: Tiered pricing models per model gateway provider and tool type.

### 4F — MVP Beta
- **Pilot Rollout**: Onboard 5 pilot users/tenants.
- **Validation**: End-to-end testing of onboarding, cross-tenant isolation, concurrent executions, outbox recovery, billing accuracy, and observability.

---

## Deliverables for Phase 4
1. `docs/adr/006-integration-architecture.md` (Integration & OAuth ADR).
2. `docs/adr/007-mcp-gateway.md` (MCP Gateway Architecture ADR).
3. Database migrations (`007_integrations.sql` for integrations, credentials, and tenant OAuth states).
4. Go packages under `internal/integrations/` and `internal/mcp/`.
5. Comprehensive integration tests verifying tenant isolation and OAuth token lifecycles.
