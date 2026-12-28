package domain

import (
	"time"
)

type ExecutionStatus string

const (
	StatusQueued          ExecutionStatus = "queued"
	StatusRunning         ExecutionStatus = "running"
	StatusWaitingApproval ExecutionStatus = "waiting_approval"
	StatusWaitingChildren ExecutionStatus = "waiting_children"
	StatusSucceeded       ExecutionStatus = "succeeded"
	StatusFailed          ExecutionStatus = "failed"
	StatusCancelled       ExecutionStatus = "cancelled"
	StatusBudgetExhausted ExecutionStatus = "budget_exhausted"
)

type RunSpec struct {
	ExecutionID string            `json:"execution_id"`
	TenantID    string            `json:"tenant_id"`
	UserID      string            `json:"user_id"`
	AgentID     string            `json:"agent_id"`
	Input       map[string]any    `json:"input"`
	Metadata    map[string]string `json:"metadata"`
}

type RunResult struct {
	ExecutionID string          `json:"execution_id"`
	Status      ExecutionStatus `json:"status"`
	Output      map[string]any  `json:"output"`
	Error       string          `json:"error,omitempty"`
	CompletedAt time.Time       `json:"completed_at"`
}

type RunEvent struct {
	EventID     string    `json:"event_id"`
	ExecutionID string    `json:"execution_id"`
	EventType   string    `json:"event_type"`
	Payload     any       `json:"payload"`
	Timestamp   time.Time `json:"timestamp"`
}
