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

		reply, promptTok, compTok, modelUsed, err := rt.gateway.Complete(execCtx, modelCfg.ModelName, fallbackCfg.ModelName, messages)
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
		finalOutput = reply

		messages = append(messages, agentgateway.ChatMessage{Role: "assistant", Content: reply})

		// Check if model response requests a tool call (e.g. formatted as {"tool": "name", "arguments": {...}})
		if strings.Contains(reply, "{\"tool\":") {
			// Extract tool call JSON
			startIdx := strings.Index(reply, "{\"tool\":")
			endIdx := strings.LastIndex(reply, "}")
			if startIdx != -1 && endIdx != -1 && endIdx > startIdx {
				toolJSONStr := reply[startIdx : endIdx+1]
				var toolReq struct {
					Tool      string          `json:"tool"`
					Arguments json.RawMessage `json:"arguments"`
				}
				if err := json.Unmarshal([]byte(toolJSONStr), &toolReq); err == nil {
					tool, exists := rt.toolRegistry.Get(toolReq.Tool)
					if !exists {
						toolResultMsg := fmt.Sprintf("Error: tool %s not found", toolReq.Tool)
						messages = append(messages, agentgateway.ChatMessage{Role: "user", Content: toolResultMsg})
						continue
					}

					// Verify permissions if configured in spec/metadata
					allowedPerms, _ := spec.Metadata["permissions"]
					hasPermission := false
					if allowedPerms == "*" || strings.Contains(allowedPerms, tool.Name()) {
						hasPermission = true
					} else if len(tool.RequiredPermissions()) == 0 {
						hasPermission = true
					}

					if !hasPermission {
						toolResultMsg := fmt.Sprintf("Error: permission denied for tool %s", tool.Name())
						messages = append(messages, agentgateway.ChatMessage{Role: "user", Content: toolResultMsg})
						continue
					}

					// Execute tool with timeout
					toolCtx, toolCancel := context.WithTimeout(execCtx, tool.Timeout())
					tResult, tErr := tool.Execute(toolCtx, domain.ToolContext{
						TenantID:    spec.TenantID,
						UserID:      spec.UserID,
						ExecutionID: spec.ExecutionID,
					}, toolReq.Arguments)
					toolCancel()

					var toolRespJSON string
					if tErr != nil {
						toolRespJSON = fmt.Sprintf("{\"success\": false, \"error\": \"%v\"}", tErr)
					} else {
						b, _ := json.Marshal(tResult)
						toolRespJSON = string(b)
					}

					messages = append(messages, agentgateway.ChatMessage{Role: "user", Content: fmt.Sprintf("Tool Result: %s", toolRespJSON)})
					continue
				}
			}
		}

		// If no tool requested or final response produced, break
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
