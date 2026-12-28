# ADR 005: AgentGateway Centralized Infrastructure

## Status
Approved

## Context
Parthasarathi is designed as a multi-tenant AI Agent-as-a-Service platform. Managing multiple LLM provider API keys, connection pooling, model failover, rate limiting, and Model Context Protocol (MCP) server transports directly inside Parthasarathi would duplicate infrastructure already robustly handled by AgentGateway.

## Decision
Adopt AgentGateway as the single centralized AI infrastructure boundary:
- **Single Custom Route**: Parthasarathi communicates with AgentGateway via a single custom model route and unified model identifier.
- **Provider Rotation & Failover**: AgentGateway owns provider configuration, credential management, model selection, health checks, rotation, and failover.
- **MCP Infrastructure**: AgentGateway owns MCP server configuration, transport, and connection lifecycles.
- **Platform Sovereign Ownership**: Parthasarathi retains sole ownership of tenant identity, RLS database tenancy, execution state machine, tool permission enforcement, usage metering, and audit trails.
- **Tenant Isolation**: Every request forwarded to AgentGateway carries explicit, authenticated tenant/execution context. Parthasarathi enforces granular authorization before executing any tool or model result.
- **Usage Attribution & Telemetry**: Token usage and provider metadata returned by AgentGateway are recorded per-tenant in Parthasarathi's `usage_ledger`.

## Consequences
- **Pros:** Zero duplicated provider/MCP code, reduced operational overhead, clean separation between platform business logic and AI infrastructure.
- **Cons:** Parthasarathi is coupled to AgentGateway's uptime and API contract, requiring robust timeout, fallback, and circuit-breaker mechanisms.
