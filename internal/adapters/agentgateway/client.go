package agentgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	defaultRequestTimeout   = 60 * time.Second
	defaultMaxResponseBytes = 4 << 20 // 4 MiB
	defaultMaxRetries       = 2
	defaultRetryBaseDelay   = 250 * time.Millisecond
	maxRetryAfter           = 10 * time.Second
	maxErrorBodyBytes       = 2048

	// HeaderTenantID and HeaderExecutionID carry trusted platform context for
	// correlation in gateway logs. They are NOT an authorization mechanism;
	// whether AgentGateway consumes them is unverified (see phase-04a docs).
	HeaderTenantID    = "X-Parthasarathi-Tenant-ID"
	HeaderExecutionID = "X-Parthasarathi-Execution-ID"
)

type FunctionCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

type ToolDefinition struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type ChatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

type ChatCompletionRequest struct {
	Model    string           `json:"model"`
	Messages []ChatMessage    `json:"messages"`
	Tools    []ToolDefinition `json:"tools,omitempty"`
}

type chatCompletionResponse struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Message      ChatMessage `json:"message"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// Config configures the AgentGateway client. Zero-valued optional fields get
// safe defaults. APIKey is optional (some deployments authenticate at the
// network layer) and is never included in errors or String() output.
type Config struct {
	BaseURL          string
	APIKey           string
	Model            string // the single gateway model identifier
	RequestTimeout   time.Duration
	MaxResponseBytes int64
	MaxRetries       int // retries after the first attempt; <0 disables
	RetryBaseDelay   time.Duration
	HTTPClient       *http.Client
}

// String redacts the API key so a Config can be logged safely.
func (c Config) String() string {
	key := ""
	if c.APIKey != "" {
		key = "[REDACTED]"
	}
	return fmt.Sprintf("agentgateway.Config{BaseURL:%q Model:%q APIKey:%q Timeout:%s MaxRetries:%d}",
		c.BaseURL, c.Model, key, c.RequestTimeout, c.MaxRetries)
}

// Meta is trusted platform context attached to a request for correlation.
type Meta struct {
	TenantID    string
	ExecutionID string
}

// ChatRequest is a single-route request: the model is fixed by Config.Model.
type ChatRequest struct {
	Messages []ChatMessage
	Tools    []ToolDefinition
	Meta     Meta
}

// Usage is token usage exactly as reported by the gateway.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
}

// ChatResult is the normalized gateway response.
type ChatResult struct {
	Message      ChatMessage
	FinishReason string
	Usage        Usage
	// ReportedModel is the "model" field echoed by the gateway, if any. It is
	// NOT guaranteed to identify the upstream provider or model; do not use
	// it for billing attribution without verifying the gateway's behaviour.
	ReportedModel string
	ResponseID    string
	Attempts      int
}

// HTTPError is a non-2xx response from the gateway.
type HTTPError struct {
	StatusCode int
	Body       string // truncated
	RetryAfter time.Duration
}

func (e *HTTPError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("agentgateway: HTTP %d", e.StatusCode)
	}
	return fmt.Sprintf("agentgateway: HTTP %d: %s", e.StatusCode, e.Body)
}

// Retryable reports whether the status is transient.
func (e *HTTPError) Retryable() bool {
	switch e.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// ErrResponseTooLarge is returned when the gateway response exceeds MaxResponseBytes.
var ErrResponseTooLarge = errors.New("agentgateway: response exceeds size limit")

// ErrInvalidResponse is returned for malformed or structurally empty responses.
var ErrInvalidResponse = errors.New("agentgateway: invalid response")

type Client struct {
	cfg        Config
	httpClient *http.Client
}

// NewClientWithConfig builds a client from cfg, applying defaults.
func NewClientWithConfig(cfg Config) *Client {
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = defaultRequestTimeout
	}
	if cfg.MaxResponseBytes <= 0 {
		cfg.MaxResponseBytes = defaultMaxResponseBytes
	}
	if cfg.MaxRetries == 0 {
		cfg.MaxRetries = defaultMaxRetries
	}
	if cfg.MaxRetries < 0 {
		cfg.MaxRetries = 0
	}
	if cfg.RetryBaseDelay <= 0 {
		cfg.RetryBaseDelay = defaultRetryBaseDelay
	}
	hc := cfg.HTTPClient
	if hc == nil {
		// Timeouts are enforced per attempt via context, not http.Client.Timeout.
		hc = &http.Client{}
	}
	return &Client{cfg: cfg, httpClient: hc}
}

// NewClient is kept for existing callers. Deprecated: use NewClientWithConfig.
func NewClient(baseURL string) *Client {
	return NewClientWithConfig(Config{BaseURL: baseURL})
}

// Chat sends one request to the single configured gateway model route.
// Provider selection, rotation and failover are the gateway's responsibility;
// this client performs no model fallback.
func (c *Client) Chat(ctx context.Context, req ChatRequest) (*ChatResult, error) {
	if c.cfg.Model == "" {
		return nil, errors.New("agentgateway: Config.Model is required")
	}
	return c.do(ctx, c.cfg.Model, req)
}

func (c *Client) do(ctx context.Context, model string, req ChatRequest) (*ChatResult, error) {
	if c.cfg.BaseURL == "" {
		return nil, errors.New("agentgateway: Config.BaseURL is required")
	}
	if len(req.Messages) == 0 {
		return nil, errors.New("agentgateway: at least one message is required")
	}
	body, err := json.Marshal(ChatCompletionRequest{Model: model, Messages: req.Messages, Tools: req.Tools})
	if err != nil {
		return nil, fmt.Errorf("agentgateway: encode request: %w", err)
	}

	var lastErr error
	for attempt := 1; attempt <= c.cfg.MaxRetries+1; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res, err := c.attempt(ctx, body, req.Meta)
		if err == nil {
			res.Attempts = attempt
			return res, nil
		}
		lastErr = err
		if attempt > c.cfg.MaxRetries || !shouldRetry(ctx, err) {
			break
		}
		if err := sleep(ctx, c.backoff(attempt, err)); err != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

func (c *Client) attempt(ctx context.Context, body []byte, meta Meta) (*ChatResult, error) {
	actx, cancel := context.WithTimeout(ctx, c.cfg.RequestTimeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(actx, http.MethodPost, c.cfg.BaseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("agentgateway: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if c.cfg.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	if meta.TenantID != "" {
		httpReq.Header.Set(HeaderTenantID, meta.TenantID)
	}
	if meta.ExecutionID != "" {
		httpReq.Header.Set(HeaderExecutionID, meta.ExecutionID)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		return nil, &HTTPError{
			StatusCode: resp.StatusCode,
			Body:       strings.TrimSpace(string(snippet)),
			RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
		}
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, c.cfg.MaxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > c.cfg.MaxResponseBytes {
		return nil, ErrResponseTooLarge
	}

	var parsed chatCompletionResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidResponse, err)
	}
	if len(parsed.Choices) == 0 {
		return nil, fmt.Errorf("%w: no choices", ErrInvalidResponse)
	}
	choice := parsed.Choices[0]
	return &ChatResult{
		Message:      choice.Message,
		FinishReason: choice.FinishReason,
		Usage: Usage{
			PromptTokens:     parsed.Usage.PromptTokens,
			CompletionTokens: parsed.Usage.CompletionTokens,
			TotalTokens:      parsed.Usage.TotalTokens,
		},
		ReportedModel: parsed.Model,
		ResponseID:    parsed.ID,
	}, nil
}

// shouldRetry: retry transient HTTP statuses and transport errors; never retry
// caller cancellation/deadline, size/format errors, or 4xx other than 429.
func shouldRetry(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Retryable()
	}
	if errors.Is(err, ErrResponseTooLarge) || errors.Is(err, ErrInvalidResponse) {
		return false
	}
	// Transport error or per-attempt timeout (parent ctx still live).
	return true
}

func (c *Client) backoff(attempt int, err error) time.Duration {
	var he *HTTPError
	if errors.As(err, &he) && he.RetryAfter > 0 {
		if he.RetryAfter > maxRetryAfter {
			return maxRetryAfter
		}
		return he.RetryAfter
	}
	return c.cfg.RetryBaseDelay << (attempt - 1)
}

func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second
	}
	return 0
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// --- Legacy API -------------------------------------------------------------
// Complete/CompleteWithTools still implement primary/fallback model routing and
// exist only so the worker and runtime keep compiling until milestone 4A.3
// migrates them to Chat and removes this duplicate routing.

// Complete is legacy. Deprecated: use Chat (removed in 4A.3).
func (c *Client) Complete(ctx context.Context, primaryModel, fallbackModel string, messages []ChatMessage) (string, int, int, string, error) {
	msg, p, comp, model, err := c.CompleteWithTools(ctx, primaryModel, fallbackModel, messages, nil)
	return msg.Content, p, comp, model, err
}

// CompleteWithTools is legacy. Deprecated: use Chat (removed in 4A.3).
func (c *Client) CompleteWithTools(ctx context.Context, primaryModel, fallbackModel string, messages []ChatMessage, tools []ToolDefinition) (ChatMessage, int, int, string, error) {
	models := []string{primaryModel}
	if fallbackModel != "" && fallbackModel != primaryModel {
		models = append(models, fallbackModel)
	}
	var lastErr error
	for _, model := range models {
		res, err := c.do(ctx, model, ChatRequest{Messages: messages, Tools: tools})
		if err == nil {
			return res.Message, res.Usage.PromptTokens, res.Usage.CompletionTokens, model, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return ChatMessage{}, 0, 0, "", fmt.Errorf("all models failed, last error: %w", lastErr)
}
