# ADR 004: External Pluggable Memory via Model Context Protocol (MCP)

## Status
Approved

## Context
Long-term memory, semantic recall, and episodic memory are essential for personal assistants, but hardcoding memory schemas or embedding engines inside the core agent engine creates tight coupling and product lock-in.

## Decision
Treat memory entirely as an external MCP service. The core agent engine discovers and invokes memory tools dynamically through standard MCP client interfaces without owning memory schemas, vector stores, or embedding logic.

## Consequences
- **Pros:** Complete modularity; users can swap memory providers (e.g. Obsidian MCP, custom vector DB MCP, cloud memory MCP) without changing core engine code.
- **Cons:** Relies on robust MCP client connection handling and dynamic tool discovery.
