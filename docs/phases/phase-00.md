# Phase 0: Architecture Validation

## 1. Current Repository Assessment
- **Language & Runtime:** Go 1.22.0 modular monolith structure initialized at `/home/hermes/assistantd`.
- **Database:** Neon PostgreSQL with forced Row-Level Security (RLS) planned.
- **Job Queue:** River in Go.
- **Agent Orchestration:** Hermes/Orca-inspired state machine and subagent delegation over MCP.

## 2. Architecture Validation Plan
We will build isolated proof-of-concept programs in Go to validate:
1. Agentgateway model routing & multi-provider fallback.
2. Shared MCP tool discovery and credential injection.
3. Neon PostgreSQL transaction pooling with forced RLS (`SET LOCAL app.current_tenant_id = '...'`).
4. River background job processing over direct Postgres connection.
5. Lightpanda browser automation integration.

## 3. Phase 0 Milestone Breakdown
- **Milestone 0.1:** Directory structure skeleton and core domain contracts.
- **Milestone 0.2:** Database RLS & transaction-local tenant context PoC.
- **Milestone 0.3:** River job queue integration PoC.
- **Milestone 0.4:** Model router & multi-provider tool call PoC.

## 4. Dependency and Credential Requirements
- Go standard library + `github.com/jackc/pgx/v5`, `github.com/riverqueue/river`, MCP Go SDK.
- Provider API keys (OpenAI-compatible endpoints, Anthropic, or Omniroute/OpenRouter proxy).

## 5. ADR List (Architecture Decision Records)
- **ADR-001:** Go Modular Monolith over microservices for initial scale and low operational overhead.
- **ADR-002:** Forced PostgreSQL Row-Level Security (RLS) for absolute multi-tenant data isolation.
- **ADR-003:** River background job queue for reliable durable execution.
- **ADR-004:** External pliant MCP memory integration (zero hardcoded memory schema in core).
- **ADR-005:** Lightpanda container for isolated browser automation.
