package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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

	var toolDefs []agentgateway.ToolDefinition
	for _, tool := range rt.toolRegistry.List() {
		toolDefs = append(toolDefs, agentgateway.ToolDefinition{
			Type: "function",
			Function: struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Parameters  json.RawMessage `json:"parameters"`
			}{
				Name:        tool.Name(),
				Description: tool.Description(),
				Parameters:  tool.ParametersSchema(),
			},
		})
	}

	iterations := 0
	totalInputTokens := 0
	totalOutputTokens := 0
	var finalOutput string

	promptStr, _ := spec.Input["prompt"].(string)
	if promptStr == "" {
		promptStr = "Hello"
	}

	messages := []agentgateway.ChatMessage{
		{Role: "user", Content: promptStr},
	}

	var usedModel string

	for iterations < config.MaxIterations {
		select {
		case <-execCtx.Done():
			return domain.RunResult{
				ExecutionID: spec.ExecutionID,
				Status:      domain.StatusCancelled,
				Error:       "execution timed out or cancelled",
				CompletedAt: time.Now(),
			}, execCtx.Err()
		default:
		}

		iterations++

		currentCost := CalculateCost(modelCfg, totalInputTokens, totalOutputTokens)
		if config.BudgetLimit > 0 && currentCost >= config.BudgetLimit {
			return domain.RunResult{
				ExecutionID: spec.ExecutionID,
				Status:      domain.StatusBudgetExhausted,
				Error:       fmt.Sprintf("budget limit exhausted: cost %.4f >= limit %.4f", currentCost, config.BudgetLimit),
				CompletedAt: time.Now(),
			}, errors.New("budget exhausted")
		}

		responseMsg, promptTok, compTok, modelUsed, err := rt.gateway.CompleteWithTools(execCtx, modelCfg.ModelName, fallbackCfg.ModelName, messages, toolDefs)
		if err != nil {
			return domain.RunResult{
				ExecutionID: spec.ExecutionID,
				Status:      domain.StatusFailed,
				Error:       fmt.Sprintf("model execution failed: %v", err),
				CompletedAt: time.Now(),
			}, err
		}

		totalInputTokens += promptTok
		totalOutputTokens += compTok
		usedModel = modelUsed
		finalOutput = responseMsg.Content

		messages = append(messages, responseMsg)

		if len(responseMsg.ToolCalls) > 0 {
			for _, tc := range responseMsg.ToolCalls {
				tool, exists := rt.toolRegistry.Get(tc.Function.Name)
				if !exists {
					messages = append(messages, agentgateway.ChatMessage{
						Role:       "tool",
						ToolCallID: tc.ID,
						Name:       tc.Function.Name,
						Content:    fmt.Sprintf("Error: tool %s not found", tc.Function.Name),
					})
					continue
				}

				allowedPerms, _ := spec.Metadata["permissions"]
				hasPermission := false
				if allowedPerms == "*" || strings.Contains(allowedPerms, tool.Name()) {
					hasPermission = true
				} else {
					reqPerms := tool.RequiredPermissions()
					if len(reqPerms) == 0 {
						hasPermission = true
					} else {
						for _, rp := range reqPerms {
							if strings.Contains(allowedPerms, rp) || allowedPerms == "*" {
								hasPermission = true
								break
							}
						}
					}
				}

				if !hasPermission && allowedPerms != "" {
					messages = append(messages, agentgateway.ChatMessage{
						Role:       "tool",
						ToolCallID: tc.ID,
						Name:       tc.Function.Name,
						Content:    fmt.Sprintf("Error: permission denied for tool %s", tool.Name()),
					})
					continue
				}

				toolCtx, toolCancel := context.WithTimeout(execCtx, tool.Timeout())
				tResult, tErr := tool.Execute(toolCtx, domain.ToolContext{
					TenantID:    spec.TenantID,
					UserID:      spec.UserID,
					ExecutionID: spec.ExecutionID,
				}, tc.Function.Arguments)
				toolCancel()

				var toolRespContent string
				if tErr != nil {
					toolRespContent = fmt.Sprintf("Error executing tool: %v", tErr)
				} else {
					b, _ := json.Marshal(tResult)
					toolRespContent = string(b)
				}

				messages = append(messages, agentgateway.ChatMessage{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Function.Name,
					Content:    toolRespContent,
				})
			}
			continue
		}

		break
	}

	usedCfg := modelCfg
	if usedModel == fallbackCfg.ModelName {
		usedCfg = fallbackCfg
	}

	duration := time.Since(startTime)
	cost := CalculateCost(usedCfg, totalInputTokens, totalOutputTokens)

	return domain.RunResult{
		ExecutionID: spec.ExecutionID,
		Status:      domain.StatusSucceeded,
		Output: map[string]any{
			"response":       finalOutput,
			"iterations":     iterations,
			"input_tokens":   totalInputTokens,
			"output_tokens":  totalOutputTokens,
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
