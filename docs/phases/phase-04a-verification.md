# Phase 4A.1 — AgentGateway API & Protocol Verification Report

## 1. Verified Model Contract & Runtime Compatibility
- **Endpoint**: `/v1/chat/completions` (OpenAI-compatible chat completions API).
- **Request Payload**:
  - `model`: Unified custom model identifier (e.g., `parthasarathi-default`).
  - `messages`: Standard array of `ChatMessage` supporting `role` ("user", "assistant", "tool"), `content`, `tool_calls`, and `tool_call_id`.
  - `tools`: Optional array of `ToolDefinition` (OpenAI function calling format).
- **Response Payload**:
  - `choices[0].message`: Assistant message containing `content` and optional `tool_calls`.
  - `usage`: `prompt_tokens`, `completion_tokens`, and `total_tokens`.
- **Runtime Integration**: Fully compatible with `DefaultAgentRuntime` in `internal/engine/runtime.go`.

## 2. Multi-Tenant MCP Isolation Strategy
- **Ownership Boundary**: AgentGateway manages MCP server transports and tool discovery globally or per-gateway instance.
- **Tenant Isolation Enforcement**: 
  1. Parthasarathi receives tool definitions and invocation requests from AgentGateway.
  2. Every tool execution is strictly intercepted by Parthasarathi's `ToolRegistry` and permission validator.
  3. `ToolContext` carries the authenticated `TenantID` and `UserID`.
  4. Server-side authorization rules ensure Tenant A cannot invoke tools or access data scoped to Tenant B, even if AgentGateway exposes the underlying MCP tool.

## 3. Reliable Usage Attribution with Internal Provider Rotation
- **Telemetry Propagation**: AgentGateway abstracts provider rotation and failover internally, but returns the definitive model and token consumption (`prompt_tokens`, `completion_tokens`) in every response.
- **Attribution Flow**: Parthasarathi captures these metrics per execution and records an idempotent, tenant-isolated entry in the `usage_ledger` table with the exact `tenant_id`, `user_id`, `provider` ("agentgateway"), `model`, `prompt_tokens`, and `completion_tokens`.
