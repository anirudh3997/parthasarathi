# ADR 002: Forced PostgreSQL Row-Level Security (RLS) for Multi-Tenancy

## Status
Approved

## Context
The platform serves multiple independent tenants (users) sharing a single database deployment. Data leakage between tenants is a critical security failure.

## Decision
Use PostgreSQL Row-Level Security (RLS) with forced policies (`FORCE ROW LEVEL SECURITY`) on all tenant-owned tables. Application code must set transaction-local context (`SET LOCAL app.current_tenant_id = '...'`) at the start of every connection lease or transaction. Normal application operations must never use superuser or BYPASSRLS roles.

## Consequences
- **Pros:** Database-enforced tenant isolation impervious to application-level query bugs or forgotten `WHERE tenant_id = ?` clauses.
- **Cons:** Requires careful handling of connection pooling and transaction-local variables.
