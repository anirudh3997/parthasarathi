# ADR 003: River Job Queue for Durable Execution

## Status
Approved

## Context
Background tasks, scheduling, subagent orchestration, and resumable execution require a robust, Postgres-backed background job queue.

## Decision
Use River (`github.com/riverqueue/river`), a fast and reliable Go job queue built on PostgreSQL, sharing the primary application database without requiring Redis or external message brokers.

## Consequences
- **Pros:** Transactional job enqueueing (enqueue jobs atomically within the same database transaction as business state changes), robust leasing, retries, and operational simplicity.
- **Cons:** Places job queue load on PostgreSQL, requiring adequate connection pooling.
