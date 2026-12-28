package domain

import (
	"context"
	"encoding/json"
	"time"
)

type ToolContext struct {
	TenantID    string         `json:"tenant_id"`
	UserID      string         `json:"user_id"`
	ExecutionID string         `json:"execution_id"`
	Permissions []string       `json:"permissions"`
	Metadata    map[string]any `json:"metadata"`
}

type ToolResult struct {
	Success bool           `json:"success"`
	Data    map[string]any `json:"data,omitempty"`
	Error   string         `json:"error,omitempty"`
}

type Tool interface {
	Name() string
	Description() string
	ParametersSchema() json.RawMessage
	RequiredPermissions() []string
	Timeout() time.Duration
	Execute(ctx context.Context, tctx ToolContext, args json.RawMessage) (ToolResult, error)
}

type ToolRegistry interface {
	Register(tool Tool) error
	Get(name string) (Tool, bool)
	List() []Tool
}
