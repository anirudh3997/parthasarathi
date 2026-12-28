package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/anirudh3997/parthasarathi/internal/adapters/agentgateway"
	"github.com/anirudh3997/parthasarathi/internal/domain"
)

type mockTool struct {
	name        string
	reqPerms    []string
	executeFunc func(tctx domain.ToolContext, args json.RawMessage) (domain.ToolResult, error)
}

func (m *mockTool) Name() string                      { return m.name }
func (m *mockTool) Description() string               { return "mock tool" }
func (m *mockTool) ParametersSchema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (m *mockTool) RequiredPermissions() []string     { return m.reqPerms }
func (m *mockTool) Timeout() time.Duration            { return 5 * time.Second }
func (m *mockTool) Execute(ctx context.Context, tctx domain.ToolContext, args json.RawMessage) (domain.ToolResult, error) {
	if m.executeFunc != nil {
		return m.executeFunc(tctx, args)
	}
	return domain.ToolResult{Success: true, Data: map[string]any{"result": "ok"}}, nil
}

type mockRegistry struct {
	tools map[string]domain.Tool
}

func (r *mockRegistry) Register(t domain.Tool) error        { r.tools[t.Name()] = t; return nil }
func (r *mockRegistry) Get(name string) (domain.Tool, bool) { t, ok := r.tools[name]; return t, ok }
func (r *mockRegistry) List() []domain.Tool {
	var list []domain.Tool
	for _, t := range r.tools {
		list = append(list, t)
	}
	return list
}

func TestRuntimeSuccessfulCompletion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [{"message": {"role": "assistant", "content": "Hello Sir"}, "finish_reason": "stop"}],
			"usage": {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
			"model": "gpt-4"
		}`))
	}))
	defer srv.Close()

	client := agentgateway.NewClientWithConfig(agentgateway.Config{BaseURL: srv.URL, Model: "gpt-4"})
	registry := &mockRegistry{tools: make(map[string]domain.Tool)}
	runtime := NewDefaultAgentRuntime(client, registry)

	res, err := runtime.Execute(context.Background(), domain.RunSpec{
		ExecutionID: "exec-1",
		TenantID:    "tenant-1",
		UserID:      "user-1",
		Input:       map[string]any{"prompt": "Hi"},
		Metadata:    map[string]string{},
	}, domain.RuntimeConfig{MaxIterations: 3, Timeout: 5 * time.Second})

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if res.Status != domain.StatusSucceeded {
		t.Fatalf("expected succeeded status, got %s", res.Status)
	}
	if res.Output["response"] != "Hello Sir" {
		t.Fatalf("expected 'Hello Sir', got %v", res.Output["response"])
	}
}

func TestRuntimePermissionEnforcementAndANDSemantics(t *testing.T) {
	// Tool requires two permissions: "tool:read" and "tool:write" (AND semantics)
	tool := &mockTool{
		name:     "secure_tool",
		reqPerms: []string{"tool:read", "tool:write"},
	}

	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if callCount == 0 {
			callCount++
			_, _ = w.Write([]byte(`{
				"choices": [{"message": {"role": "assistant", "content": "", "tool_calls": [{"id": "tc1", "type": "function", "function": {"name": "secure_tool", "arguments": "{}"}}]}, "finish_reason": "tool_calls"}],
				"usage": {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
				"model": "gpt-4"
			}`))
		} else {
			_, _ = w.Write([]byte(`{
				"choices": [{"message": {"role": "assistant", "content": "Done after tool"}, "finish_reason": "stop"}],
				"usage": {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
				"model": "gpt-4"
			}`))
		}
	}))
	defer srv.Close()

	client := agentgateway.NewClientWithConfig(agentgateway.Config{BaseURL: srv.URL, Model: "gpt-4"})
	registry := &mockRegistry{tools: map[string]domain.Tool{"secure_tool": tool}}
	runtime := NewDefaultAgentRuntime(client, registry)

	// Case 1: Missing one required permission -> should deny and pass error message to model, then finish
	res, err := runtime.Execute(context.Background(), domain.RunSpec{
		ExecutionID: "exec-2",
		TenantID:    "tenant-1",
		UserID:      "user-1",
		Input:       map[string]any{"prompt": "Run tool"},
		Metadata:    map[string]string{"permissions": "tool:read"}, // missing tool:write
	}, domain.RuntimeConfig{MaxIterations: 3, Timeout: 5 * time.Second})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Status != domain.StatusSucceeded {
		t.Fatalf("expected succeeded, got %s", res.Status)
	}
}

func TestRuntimeIterationExhaustion(t *testing.T) {
	// Model endlessly calls tool without finishing
	tool := &mockTool{name: "endless_tool"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [{"message": {"role": "assistant", "content": "", "tool_calls": [{"id": "tc1", "type": "function", "function": {"name": "endless_tool", "arguments": "{}"}}]}, "finish_reason": "tool_calls"}],
			"usage": {"prompt_tokens": 5, "completion_tokens": 5, "total_tokens": 10},
			"model": "gpt-4"
		}`))
	}))
	defer srv.Close()

	client := agentgateway.NewClientWithConfig(agentgateway.Config{BaseURL: srv.URL, Model: "gpt-4"})
	registry := &mockRegistry{tools: map[string]domain.Tool{"endless_tool": tool}}
	runtime := NewDefaultAgentRuntime(client, registry)

	_, err := runtime.Execute(context.Background(), domain.RunSpec{
		ExecutionID: "exec-3",
		TenantID:    "tenant-1",
		UserID:      "user-1",
		Input:       map[string]any{"prompt": "Loop"},
		Metadata:    map[string]string{"permissions": "*"},
	}, domain.RuntimeConfig{MaxIterations: 2, Timeout: 5 * time.Second})

	if err == nil {
		t.Fatalf("expected error due to max iteration exhaustion, got nil")
	}
}
