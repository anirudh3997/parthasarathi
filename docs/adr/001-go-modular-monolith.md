# ADR 001: Go Modular Monolith Architecture

## Status
Approved

## Context
We need to build a robust, multi-tenant AI Agent-as-a-Service platform that can scale efficiently without the extreme operational complexity of distributed microservices at early growth stages.

## Decision
Adopt a Go modular monolith architecture (`cmd/assistantd` with decoupled internal packages under `internal/domain`, `internal/engine`, `internal/app`, and `internal/adapters`).

## Consequences
- **Pros:** Fast development speed, zero network overhead between modules, simplified transactions and transactional outbox patterns, easy local debugging and testing.
- **Cons:** Requires rigorous internal code boundaries to prevent circular dependencies and tight coupling between domain and infrastructure.
