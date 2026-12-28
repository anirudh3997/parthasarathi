# Phase 4 Architecture & Implementation Plan — AgentGateway Integration & Tenant Integrations

## Core Architectural Principle
**Parthasarathi owns the agent platform. AgentGateway owns the AI infrastructure.**
This eliminates duplicated provider and MCP infrastructure, reduces operational complexity, and focuses engineering effort on multi-tenancy, agent orchestration, memory, permissions, and monetisation.

---

## Architectural Ownership Matrix

| Capability | Owner |
|---|---|
| LLM providers and credentials | AgentGateway |
| Provider rotation and failover | AgentGateway |
| Single model endpoint | AgentGateway |
| MCP server configuration | AgentGateway |
| MCP transport and discovery | AgentGateway |
| Tenant identity and authorization | Parthasarathi |
| Agent runtime and orchestration | Parthasarathi |
| Subagents and task delegation | Parthasarathi |
| Skill lifecycle and evolution | Parthasarathi |
| Memory orchestration | Parthasarathi |
| Tenant integrations and approvals | Parthasarathi |
| Usage attribution and billing | Parthasarathi |
| Customer dashboard and SaaS | Parthasarathi |

---

## Revised Phase 4 Breakdown & Detailed Implementation Plan

| Milestone | Scope | Exit Criteria |
|---|---|---|
| **4A** | AgentGateway connectivity & Client SDK | Model and gateway clients operational |
| **4B** | Tenant-aware MCP integration | Secure tool discovery and invocation with tenant checks |
| **4C** | OAuth and connected accounts | Secure account lifecycle, storage, and revocation |
| **4D** | Permissions and approvals | Tenant-scoped access enforcement and approval gates |
| **4E** | Usage metering and billing foundation | Accurate, idempotent usage records in `usage_ledger` |
| **4F** | Google integrations | Gmail, Calendar, Drive/Docs working securely |
| **4G** | Pilot and hardening | Five isolated pilot tenants validated end-to-end |

---

### Detailed Phase 4A Implementation Specification (Incremental Plan)

Phase 4A is executed in four reviewable increments:
1. **4A.1 — API & Protocol Verification**: Verify AgentGateway endpoints, request/response formats, tool-calling schema compatibility, and error codes.
2. **4A.2 — Go Gateway Client Abstraction (`internal/adapters/agentgateway`)**: Build clean Go client with single model route integration, request/response normalization, timeout, cancellation, and retry policies.
3. **4A.3 — Runtime Integration**: Integrate the gateway client into `DefaultAgentRuntime` and worker pipelines without duplicating provider routing logic.
4. **4A.4 — Telemetry & Failure Tests**: Add comprehensive unit and integration tests covering successful completions, provider failure propagation, token usage capture, and timeouts.
