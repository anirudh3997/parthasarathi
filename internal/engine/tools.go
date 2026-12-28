package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/anirudh3997/parthasarathi/internal/domain"
)

type InMemoryToolRegistry struct {
	tools map[string]domain.Tool
}

func NewToolRegistry() *InMemoryToolRegistry {
	reg := &InMemoryToolRegistry{
		tools: make(map[string]domain.Tool),
	}
	reg.Register(&CalculatorTool{})
	reg.Register(&CurrentTimeTool{})
	return reg
}

func (r *InMemoryToolRegistry) Register(tool domain.Tool) error {
	if tool.Name() == "" {
		return errors.New("tool name cannot be empty")
	}
	r.tools[tool.Name()] = tool
	return nil
}

func (r *InMemoryToolRegistry) Get(name string) (domain.Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

func (r *InMemoryToolRegistry) List() []domain.Tool {
	list := make([]domain.Tool, 0, len(r.tools))
	for _, t := range r.tools {
		list = append(list, t)
	}
	return list
}

// CalculatorTool
type CalculatorTool struct{}

func (t *CalculatorTool) Name() string                { return "calculator" }
func (t *CalculatorTool) Description() string         { return "Perform basic arithmetic calculation (expression evaluation)" }
func (t *CalculatorTool) ParametersSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"a":{"type":"number"},"b":{"type":"number"},"op":{"type":"string","enum":["add","sub","mul","div"]}},"required":["a","b","op"]}`)
}
func (t *CalculatorTool) RequiredPermissions() []string { return []string{"tool:calculator"} }
func (t *CalculatorTool) Timeout() time.Duration        { return 5 * time.Second }
func (t *CalculatorTool) Execute(ctx context.Context, tctx domain.ToolContext, args json.RawMessage) (domain.ToolResult, error) {
	var payload struct {
		A  float64 `json:"a"`
		B  float64 `json:"b"`
		Op string  `json:"op"`
	}
	if err := json.Unmarshal(args, &payload); err != nil {
		return domain.ToolResult{Success: false, Error: fmt.Sprintf("invalid arguments: %v", err)}, nil
	}

	var res float64
	switch payload.Op {
	case "add":
		res = payload.A + payload.B
	case "sub":
		res = payload.A - payload.B
	case "mul":
		res = payload.A * payload.B
	case "div":
		if payload.B == 0 {
			return domain.ToolResult{Success: false, Error: "division by zero"}, nil
		}
		res = payload.A / payload.B
	default:
		return domain.ToolResult{Success: false, Error: fmt.Sprintf("unknown operator: %s", payload.Op)}, nil
	}

	return domain.ToolResult{
		Success: true,
		Data:    map[string]any{"result": res},
	}, nil
}

// CurrentTimeTool
type CurrentTimeTool struct{}

func (t *CurrentTimeTool) Name() string                { return "current_time" }
func (t *CurrentTimeTool) Description() string         { return "Get current date and time in UTC" }
func (t *CurrentTimeTool) ParametersSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}
func (t *CurrentTimeTool) RequiredPermissions() []string { return []string{"tool:current_time"} }
func (t *CurrentTimeTool) Timeout() time.Duration        { return 2 * time.Second }
func (t *CurrentTimeTool) Execute(ctx context.Context, tctx domain.ToolContext, args json.RawMessage) (domain.ToolResult, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	return domain.ToolResult{
		Success: true,
		Data:    map[string]any{"current_time": now},
	}, nil
}
