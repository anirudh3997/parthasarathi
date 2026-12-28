package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/anirudh3997/parthasarathi/internal/adapters/agentgateway"
	"github.com/anirudh3997/parthasarathi/internal/domain"
)

type DefaultAgentRuntime struct {
	router       *ModelRouter
	toolRegistry domain.ToolRegistry
	gateway      *agentgateway.Client
}

func NewDefaultAgentRuntime(router *ModelRouter, toolRegistry domain.ToolRegistry, gatewayURL string) *DefaultAgentRuntime {
	return &DefaultAgentRuntime{
		router:       router,
		toolRegistry: toolRegistry,
		gateway:      agentgateway.NewClient(gatewayURL),
	}
}

func (rt *DefaultAgentRuntime) Name() string {
	return "default-agent-runtime"
}

func (rt *DefaultAgentRuntime) Execute(ctx context.Context, spec domain.RunSpec, config domain.RuntimeConfig) (domain.RunResult, error) {
	startTime := time.Now()
	if config.MaxIterations <= 0 {
		config.MaxIterations = 5
	}
	if config.Timeout <= 0 {
		config.Timeout = 30 * time.Second
	}

	execCtx, cancel := context.WithTimeout(ctx, config.Timeout)
	defer cancel()

	modelCfg, err := rt.router.SelectModel(TierStrong)
	if err != nil {
		return domain.RunResult{
			ExecutionID: spec.ExecutionID,
			Status:      domain.StatusFailed,
			Error:       fmt.Sprintf("model selection failed: %v", err),
			CompletedAt: time.Now(),
		}, err
	}

	fallbackCfg, _ := rt.router.SelectModel(TierSmall)

	iterations := 0
	var finalOutput string

	promptStr, _ := spec.Input["prompt"].(string)
	if promptStr == "" {
		promptStr = "Hello"
	}

	messages := []agentgateway.ChatMessage{
		{Role: "user", Content: promptStr},
	}

	reply, promptTok, compTok, usedModel, err := rt.gateway.Complete(execCtx, modelCfg.ModelName, fallbackCfg.ModelName, messages)
	if err != nil {
		return domain.RunResult{
			ExecutionID: spec.ExecutionID,
			Status:      domain.StatusFailed,
			Error:       fmt.Sprintf("model execution failed: %v", err),
			CompletedAt: time.Now(),
		}, err
	}

	iterations++
	finalOutput = reply

	// Match used model in router config for cost calculation
	usedCfg := modelCfg
	if usedModel == fallbackCfg.ModelName {
		usedCfg = fallbackCfg
	}

	duration := time.Since(startTime)
	cost := CalculateCost(usedCfg, promptTok, compTok)

	if config.BudgetLimit > 0 && cost > config.BudgetLimit {
		return domain.RunResult{
			ExecutionID: spec.ExecutionID,
			Status:      domain.StatusBudgetExhausted,
			Error:       fmt.Sprintf("budget limit exhausted: cost %.4f > limit %.4f", cost, config.BudgetLimit),
			CompletedAt: time.Now(),
		}, errors.New("budget exhausted")
	}

	return domain.RunResult{
		ExecutionID: spec.ExecutionID,
		Status:      domain.StatusSucceeded,
		Output: map[string]any{
			"response":       finalOutput,
			"iterations":     iterations,
			"input_tokens":   promptTok,
			"output_tokens":  compTok,
			"estimated_cost": cost,
			"duration_ms":    duration.Milliseconds(),
			"model_used":     usedModel,
		},
		CompletedAt: time.Now(),
	}, nil
}

func (rt *DefaultAgentRuntime) Cancel(ctx context.Context, executionID string) error {
	return nil
}
