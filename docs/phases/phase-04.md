# Phase 4 Architecture & Implementation Plan — Integrations & MVP Beta (Revised)

## Architectural Principle
Offload multi-provider failover, model rotation, and MCP server management entirely to **AgentGateway**. 
Parthasarathi acts as the sovereign multi-tenant agent platform managing **Tenant Identity, Execution Orchestration, Granular Tool Authorization, Usage Metering, Cost Attribution, and Audit Logging**.

---

## Revised Roadmap Breakdown

### 4A — AgentGateway Integration Client
- **Single Custom Route**: Configure Parthasarathi to interact with AgentGateway via a single unified endpoint and custom provider route with internal provider rotation.
- **Client SDK**: Clean client integration in `internal/adapters/agentgateway` supporting both raw text completions and structured tool calls.

### 4B — MCP & Tool Gateway (via AgentGateway)
- **Delegated Management**: AgentGateway handles MCP server registration, connection lifecycles, and tool exposure.
- **Tenant Authorization Layer**: Parthasarathi intercepts tool invocations requested by AgentGateway/model and strictly enforces tenant-specific permissions and authorization before execution.

### 4C — First-Party Integrations (Google Workspace via MCP/Gateway)
- **Scoped Tool Access**: Expose Gmail, Calendar, and Drive tools through AgentGateway-managed MCP servers.
- **Authorization Guardrails**: Ensure tenants can only invoke tools for accounts they have explicitly authorized.

### 4D — Tenant Integration Management & Dashboard API
- **Tenant Access Control**: API endpoints in Parthasarathi to manage tenant accounts, connected integrations, and tool permissions.
- **Metadata Auditing**: Every tool invocation and model execution is tied to authenticated tenant and user context.

### 4E — MVP Billing and Metering
- **Usage Attribution**: Record provider, model, token usage, and tool invocations per tenant in `usage_ledger`.
- **Cost Accounting**: Calculate precise costs per execution and tenant billing period.

### 4F — MVP Beta
- **Pilot Rollout**: Onboard 5 pilot tenants.
- **Validation**: Verify end-to-end tenant isolation, execution reliability, audit logging, and cost attribution.

---

## Architectural Boundaries & Responsibilities
| Component | Responsibility |
|---|---|
| **AgentGateway** | Multi-provider rotation, failover, model selection, MCP server management, tool exposure |
| **Parthasarathi** | Tenant identity, RLS database tenancy, execution state machine, tool permission enforcement, usage metering, audit trail |
