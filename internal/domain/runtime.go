package domain

import (
	"context"
	"time"
)

type RuntimeConfig struct {
	MaxIterations int            `json:"max_iterations"`
	Timeout       time.Duration  `json:"timeout"`
	BudgetLimit   float64        `json:"budget_limit"`
	Metadata      map[string]any `json:"metadata"`
}

type AgentRuntime interface {
	Name() string
	Execute(ctx context.Context, spec RunSpec, config RuntimeConfig) (RunResult, error)
	Cancel(ctx context.Context, executionID string) error
}
