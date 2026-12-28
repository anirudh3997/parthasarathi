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

## Revised Phase 4 Breakdown (4A — 4G)

| Milestone | Scope | Exit Criteria |
|---|---|---|
| **4A** | AgentGateway connectivity | Model and gateway clients operational |
| **4B** | Tenant-aware MCP integration | Secure tool discovery and invocation with tenant checks |
| **4C** | OAuth and connected accounts | Secure account lifecycle, storage, and revocation |
| **4D** | Permissions and approvals | Tenant-scoped access enforcement and approval gates |
| **4E** | Usage metering and billing foundation | Accurate, idempotent usage records in `usage_ledger` |
| **4F** | Google integrations | Gmail, Calendar, Drive/Docs working securely |
| **4G** | Pilot and hardening | Five isolated pilot tenants validated end-to-end |
