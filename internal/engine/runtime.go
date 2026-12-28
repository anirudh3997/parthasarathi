package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/anirudh3997/parthasarathi/internal/adapters/agentgateway"
	"github.com/anirudh3997/parthasarathi/internal/domain"
	"sync"
)

type DefaultAgentRuntime struct {
	gateway      *agentgateway.Client
	toolRegistry domain.ToolRegistry

	// cancelRegistry maps execution IDs to context cancel functions,
	// enabling Cancel() to terminate in-progress executions.
	cancelRegistry map[string]context.CancelFunc
	mu             sync.Mutex
}

func NewDefaultAgentRuntime(gateway *agentgateway.Client, toolRegistry domain.ToolRegistry) *DefaultAgentRuntime {
	return &DefaultAgentRuntime{
		gateway:        gateway,
		toolRegistry:   toolRegistry,
		cancelRegistry: make(map[string]context.CancelFunc),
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

	rt.mu.Lock()
	execCtx, cancel := context.WithTimeout(ctx, config.Timeout)
	rt.cancelRegistry[spec.ExecutionID] = cancel
	rt.mu.Unlock()

	defer func() {
		rt.mu.Lock()
		delete(rt.cancelRegistry, spec.ExecutionID)
		rt.mu.Unlock()
	}()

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
	success := false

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

				// Permission validation: support comma-separated or single permission string from spec.Metadata["permissions"]
				allowedPerms, ok := spec.Metadata["permissions"]
				var allowedList []string
				if ok {
					for _, part := range strings.Split(allowedPerms, ",") {
						if trimmed := strings.TrimSpace(part); trimmed != "" {
							allowedList = append(allowedList, trimmed)
						}
					}
				}

				// Enforce AND semantics for required permissions: ALL required permissions must be present (or wildcard "*" present).
				hasPermission := true
				reqPerms := tool.RequiredPermissions()
				if len(reqPerms) > 0 {
					hasPermission = false
					for _, rp := range reqPerms {
						matchedOne := false
						for _, ap := range allowedList {
							if ap == "*" || ap == rp {
								matchedOne = true
								break
							}
						}
						if matchedOne {
							hasPermission = true
						} else {
							// Missing a mandatory permission (AND semantics)
							hasPermission = false
							break
						}
					}
				}

				if !hasPermission {
					messages = append(messages, agentgateway.ChatMessage{
						Role:       "tool",
						ToolCallID: tc.ID,
						Name:       tc.Function.Name,
						Content:    fmt.Sprintf("Error: permission denied for tool %s (missing required permissions)", tc.Function.Name),
					})
					continue
				}

				metaAny := make(map[string]any, len(spec.Metadata))
				for k, v := range spec.Metadata {
					metaAny[k] = v
				}

				toolCtx, toolCancel := context.WithTimeout(execCtx, tool.Timeout())
				tResult, tErr := tool.Execute(toolCtx, domain.ToolContext{
					TenantID:    spec.TenantID,
					UserID:      spec.UserID,
					ExecutionID: spec.ExecutionID,
					Permissions: allowedList,
					Metadata:    metaAny,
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

		// No more tool calls; valid final assistant response produced
		success = true
		break
	}

	if !success && iter >= config.MaxIterations {
		return domain.RunResult{
			ExecutionID: spec.ExecutionID,
			Status:      domain.StatusFailed,
			Error:       fmt.Sprintf("max iterations (%d) exhausted without producing a final assistant response", config.MaxIterations),
			CompletedAt: time.Now(),
		}, fmt.Errorf("max iterations exhausted")
	}

	duration := time.Since(startTime)

	return domain.RunResult{
		ExecutionID: spec.ExecutionID,
		Status:      domain.StatusSucceeded,
		Output: map[string]any{
			"response":       finalOutput,
			"iterations":     iter + 1,
			"input_tokens":   totalInputTokens,
			"output_tokens":  totalOutputTokens,
			"estimated_cost": nil, // Unknown cost remains unknown rather than arbitrary 0.0 or hardcoded constant
			"duration_ms":    duration.Milliseconds(),
			"model_used":     usedModel,
		},
		CompletedAt: time.Now(),
	}, nil
}

func (rt *DefaultAgentRuntime) Cancel(ctx context.Context, executionID string) error {
	// Cancel the running execution by triggering context cancellation.
	// The execution's execCtx is propagated through Execute(); triggering
	// context cancellation here will cause the execution loop to exit
	// with StatusCancelled on the next iteration check.
	//
	// We cannot directly cancel execCtx since it's allocated per-Execute() call,
	// but we can store a cancellation registry so Cancel() can terminate
	// in-progress executions by execution ID.
	rt.mu.Lock()
	if cancelFn, ok := rt.cancelRegistry[executionID]; ok {
		cancelFn()
		delete(rt.cancelRegistry, executionID)
		rt.mu.Unlock()
		return nil
	}
	rt.mu.Unlock()
	// If no active execution with this ID is found, return a not-found result.
	// Completed executions should not be affected.
	return fmt.Errorf("execution %q not found or already completed", executionID)
}
