package engine

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/anirudh3997/parthasarathi/internal/domain"
)

func TestCalculatorTool(t *testing.T) {
	calc := &CalculatorTool{}
	args := json.RawMessage(`{"a": 10, "b": 5, "op": "add"}`)
	res, err := calc.Execute(context.Background(), domain.ToolContext{}, args)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected success, got error: %s", res.Error)
	}
	if res.Data["result"] != 15.0 {
		t.Fatalf("expected 15, got %v", res.Data["result"])
	}
}

func TestCalculatorDivisionByZero(t *testing.T) {
	calc := &CalculatorTool{}
	args := json.RawMessage(`{"a": 10, "b": 0, "op": "div"}`)
	res, err := calc.Execute(context.Background(), domain.ToolContext{}, args)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Success {
		t.Fatal("expected failure on division by zero")
	}
}

func TestCurrentTimeTool(t *testing.T) {
	ct := &CurrentTimeTool{}
	res, err := ct.Execute(context.Background(), domain.ToolContext{}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected success: %s", res.Error)
	}
	if _, ok := res.Data["current_time"]; !ok {
		t.Fatal("expected current_time in result data")
	}
}

func TestToolRegistry(t *testing.T) {
	reg := NewToolRegistry()
	tool, ok := reg.Get("calculator")
	if !ok {
		t.Fatal("expected calculator tool to be registered")
	}
	if tool.Name() != "calculator" {
		t.Fatalf("expected calculator, got %s", tool.Name())
	}

	tools := reg.List()
	if len(tools) < 2 {
		t.Fatalf("expected at least 2 built-in tools, got %d", len(tools))
	}
}
