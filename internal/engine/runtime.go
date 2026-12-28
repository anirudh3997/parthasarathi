package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/anirudh3997/parthasarathi/internal/adapters/agentgateway"
	"github.com/anirudh3997/parthasarathi/internal/domain"
)

type DefaultAgentRuntime struct {
	gateway      *agentgateway.Client
	toolRegistry domain.ToolRegistry
}

func NewDefaultAgentRuntime(gateway *agentgateway.Client, toolRegistry domain.ToolRegistry) *DefaultAgentRuntime {
	return &DefaultAgentRuntime{
		gateway:      gateway,
		toolRegistry: toolRegistry,
	}
}

func (rt *DefaultAgentRuntime) Name() string { return "default-agent-runtime" }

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

	// Tool definitions from the registry, each with its own RequiredPermissions()
	tools := rt.toolRegistry.List()
	toolDefs := make([]agentgateway.ToolDefinition, 0, len(tools))
	for _, tool := range tools {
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

	var totalInputTokens int
	var totalOutputTokens int
	var finalOutput string

	promptStr, _ := spec.Input["prompt"].(string)
	if promptStr == "" {
		promptStr = "Hello"
	}

	messages := []agentgateway.ChatMessage{
		{Role: "user", Content: promptStr},
	}

	var usedModel string
	var iter int

	for iter = 0; iter < config.MaxIterations; iter++ {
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

		result, err := rt.gateway.Chat(execCtx, agentgateway.ChatRequest{
			Messages: messages,
			Tools:    toolDefs,
			Meta: agentgateway.Meta{
				TenantID:    spec.TenantID,
				ExecutionID: spec.ExecutionID,
			},
		})
		if err != nil {
			return domain.RunResult{
				ExecutionID: spec.ExecutionID,
				Status:      domain.StatusFailed,
				Error:       fmt.Sprintf("model execution failed: %v", err),
				CompletedAt: time.Now(),
			}, err
		}

		totalInputTokens += result.Usage.PromptTokens
		totalOutputTokens += result.Usage.CompletionTokens
		usedModel = result.ReportedModel

		finalOutput = result.Message.Content
		messages = append(messages, result.Message)

		if len(result.Message.ToolCalls) > 0 {
			for _, tc := range result.Message.ToolCalls {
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

				// Exact permission matching - fail closed when authorization context is absent
				allowedPerms, ok := spec.Metadata["permissions"]
				if !ok || allowedPerms == "" {
					// No permission metadata supplied; deny by default to preserve
					// the security boundary until proper authorization can be resolved.
					messages = append(messages, agentgateway.ChatMessage{
						Role:       "tool",
						ToolCallID: tc.ID,
						Name:       tc.Function.Name,
						Content:    fmt.Sprintf("Error: permission denied for tool %s (no permission metadata provided)", tc.Function.Name),
					})
					continue
				}

				// Fail-closed: only match exact equality. No strings.Contains().
				hasPermission := false
				for _, rp := range tool.RequiredPermissions() {
					if allowedPerms == rp {
						hasPermission = true
						break
					}
				}
				// Also allow when the tool requires zero permissions
				if len(tool.RequiredPermissions()) == 0 {
					hasPermission = true
				}

				if !hasPermission {
					messages = append(messages, agentgateway.ChatMessage{
						Role:       "tool",
						ToolCallID: tc.ID,
						Name:       tc.Function.Name,
						Content:    fmt.Sprintf("Error: permission denied for tool %s", tc.Function.Name),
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

		// No more tool calls; exit the iteration loop
		break
	}

	duration := time.Since(startTime)
	cost := 0.0

	return domain.RunResult{
		ExecutionID: spec.ExecutionID,
		Status:      domain.StatusSucceeded,
		Output: map[string]any{
			"response":       finalOutput,
			"iterations":     iter + 1,
			"input_tokens":   totalInputTokens,
			"output_tokens":  totalOutputTokens,
			"estimated_cost": cost,
			"duration_ms":    duration.Milliseconds(),
			"model_used":     usedModel,
		},
		CompletedAt: time.Now(),
	}, nil
}

func (rt *DefaultAgentRuntime) Cancel(ctx context.Context, executionID string) error { return nil }
