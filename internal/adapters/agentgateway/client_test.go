package agentgateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const okBody = `{"id":"r1","model":"gw-echo","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`

func testClient(url string, mut func(*Config)) *Client {
	cfg := Config{BaseURL: url, Model: "parthasarathi-default", RetryBaseDelay: time.Millisecond}
	if mut != nil {
		mut(&cfg)
	}
	return NewClientWithConfig(cfg)
}

func userMsg() ChatRequest {
	return ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "hello"}}}
}

func TestChatSuccessSingleModelAuthAndMeta(t *testing.T) {
	var gotModel, gotAuth, gotTenant, gotExec, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body ChatCompletionRequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotModel, gotPath = body.Model, r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotTenant = r.Header.Get(HeaderTenantID)
		gotExec = r.Header.Get(HeaderExecutionID)
		_, _ = w.Write([]byte(okBody))
	}))
	defer srv.Close()

	c := testClient(srv.URL+"/", func(cfg *Config) { cfg.APIKey = "k-123" })
	req := userMsg()
	req.Meta = Meta{TenantID: "t1", ExecutionID: "e1"}
	res, err := c.Chat(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/chat/completions" || gotModel != "parthasarathi-default" {
		t.Fatalf("path=%q model=%q", gotPath, gotModel)
	}
	if gotAuth != "Bearer k-123" || gotTenant != "t1" || gotExec != "e1" {
		t.Fatalf("headers auth=%q tenant=%q exec=%q", gotAuth, gotTenant, gotExec)
	}
	if res.Message.Content != "hi" || res.Usage.PromptTokens != 11 || res.Usage.CompletionTokens != 7 || res.Usage.TotalTokens != 18 {
		t.Fatalf("unexpected result %+v", res)
	}
	if res.ReportedModel != "gw-echo" || res.FinishReason != "stop" || res.Attempts != 1 {
		t.Fatalf("unexpected metadata %+v", res)
	}
}

func TestChatNoAuthHeaderWhenKeyEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Header["Authorization"]; ok {
			t.Error("Authorization header must be absent without an API key")
		}
		_, _ = w.Write([]byte(okBody))
	}))
	defer srv.Close()
	if _, err := testClient(srv.URL, nil).Chat(context.Background(), userMsg()); err != nil {
		t.Fatal(err)
	}
}

func TestChatToolCallsRoundTrip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body ChatCompletionRequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Tools) != 1 || body.Tools[0].Function.Name != "calculator" {
			t.Errorf("tools not forwarded: %+v", body.Tools)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"calculator","arguments":"{\"x\":1}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()

	var td ToolDefinition
	td.Type = "function"
	td.Function.Name = "calculator"
	td.Function.Parameters = json.RawMessage(`{"type":"object"}`)
	req := userMsg()
	req.Tools = []ToolDefinition{td}
	res, err := testClient(srv.URL, nil).Chat(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Message.ToolCalls) != 1 || res.Message.ToolCalls[0].Function.Name != "calculator" || res.FinishReason != "tool_calls" {
		t.Fatalf("tool call not parsed: %+v", res)
	}
}

func TestChatRetriesTransientThenSucceeds(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(okBody))
	}))
	defer srv.Close()
	res, err := testClient(srv.URL, nil).Chat(context.Background(), userMsg())
	if err != nil {
		t.Fatal(err)
	}
	if res.Attempts != 3 || atomic.LoadInt32(&calls) != 3 {
		t.Fatalf("attempts=%d calls=%d", res.Attempts, calls)
	}
}

func TestChatRetriesExhaustedReturnsHTTPError(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("upstream down"))
	}))
	defer srv.Close()
	_, err := testClient(srv.URL, func(c *Config) { c.MaxRetries = 2 }).Chat(context.Background(), userMsg())
	var he *HTTPError
	if !errors.As(err, &he) || he.StatusCode != 502 || he.Body != "upstream down" {
		t.Fatalf("err=%v", err)
	}
	if atomic.LoadInt32(&calls) != 3 {
		t.Fatalf("calls=%d, want 3", calls)
	}
}

func TestChatDoesNotRetryClientErrors(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404} {
		var calls int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&calls, 1)
			w.WriteHeader(status)
		}))
		_, err := testClient(srv.URL, nil).Chat(context.Background(), userMsg())
		srv.Close()
		var he *HTTPError
		if !errors.As(err, &he) || he.StatusCode != status || he.Retryable() {
			t.Fatalf("status %d: err=%v", status, err)
		}
		if atomic.LoadInt32(&calls) != 1 {
			t.Fatalf("status %d retried: calls=%d", status, calls)
		}
	}
}

func TestChatRetriesDisabled(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(503)
	}))
	defer srv.Close()
	_, err := testClient(srv.URL, func(c *Config) { c.MaxRetries = -1 }).Chat(context.Background(), userMsg())
	if err == nil || atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestChatHonoursRetryAfter(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			return
		}
		_, _ = w.Write([]byte(okBody))
	}))
	defer srv.Close()
	start := time.Now()
	if _, err := testClient(srv.URL, nil).Chat(context.Background(), userMsg()); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 900*time.Millisecond {
		t.Fatalf("Retry-After not honoured, elapsed %s", time.Since(start))
	}
}

func TestChatContextCancelStopsRetries(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(503)
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := testClient(srv.URL, nil).Chat(ctx, userMsg())
	if !errors.Is(err, context.Canceled) || atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestChatCancelDuringInflightRequest(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := testClient(srv.URL, nil).Chat(ctx, userMsg())
	if err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("expected prompt failure, err=%v elapsed=%s", err, time.Since(start))
	}
	if ctx.Err() == nil {
		t.Fatal("context should be done")
	}
}

func TestChatPerAttemptTimeout(t *testing.T) {
	var calls int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	c := testClient(srv.URL, func(cfg *Config) { cfg.RequestTimeout = 50 * time.Millisecond; cfg.MaxRetries = 1 })
	_, err := c.Chat(context.Background(), userMsg())
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("timeout should be retried once, calls=%d", calls)
	}
}

func TestChatResponseTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"` + strings.Repeat("a", 2048) + `"}}]}`))
	}))
	defer srv.Close()
	_, err := testClient(srv.URL, func(c *Config) { c.MaxResponseBytes = 512 }).Chat(context.Background(), userMsg())
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("err=%v", err)
	}
}

func TestChatInvalidResponses(t *testing.T) {
	for name, body := range map[string]string{
		"malformed json": `{not json`,
		"no choices":     `{"choices":[],"usage":{}}`,
	} {
		var calls int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&calls, 1)
			_, _ = w.Write([]byte(body))
		}))
		_, err := testClient(srv.URL, nil).Chat(context.Background(), userMsg())
		srv.Close()
		if !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("%s: err=%v", name, err)
		}
		if atomic.LoadInt32(&calls) != 1 {
			t.Fatalf("%s: invalid responses must not be retried, calls=%d", name, calls)
		}
	}
}

func TestChatValidation(t *testing.T) {
	if _, err := NewClientWithConfig(Config{BaseURL: "http://x"}).Chat(context.Background(), userMsg()); err == nil {
		t.Error("missing model must fail")
	}
	if _, err := NewClientWithConfig(Config{Model: "m"}).Chat(context.Background(), userMsg()); err == nil {
		t.Error("missing base URL must fail")
	}
	if _, err := testClient("http://x", nil).Chat(context.Background(), ChatRequest{}); err == nil {
		t.Error("empty messages must fail")
	}
}

func TestConfigStringRedactsAPIKey(t *testing.T) {
	s := Config{BaseURL: "http://x", APIKey: "super-secret"}.String()
	if strings.Contains(s, "super-secret") || !strings.Contains(s, "[REDACTED]") {
		t.Fatalf("api key leaked: %s", s)
	}
}

func TestHTTPErrorDoesNotLeakAPIKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
	}))
	defer srv.Close()
	_, err := testClient(srv.URL, func(c *Config) { c.APIKey = "super-secret" }).Chat(context.Background(), userMsg())
	if err == nil || strings.Contains(err.Error(), "super-secret") {
		t.Fatalf("err=%v", err)
	}
}

func TestLegacyCompleteStillFallsBack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body ChatCompletionRequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Model == "primary" {
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte(okBody))
	}))
	defer srv.Close()
	reply, p, comp, model, err := NewClient(srv.URL).Complete(context.Background(), "primary", "fallback", userMsg().Messages)
	if err != nil || reply != "hi" || p != 11 || comp != 7 || model != "fallback" {
		t.Fatalf("reply=%q p=%d c=%d model=%q err=%v", reply, p, comp, model, err)
	}
}
