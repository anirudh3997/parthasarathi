package agentgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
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

type ChatCompletionResponse struct {
	Choices []struct {
		Message ChatMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

type Client struct {
	baseURL    string
	httpClient *http.Client
}

func NewClient(baseURL string) *Client {
	return &Client{
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

func (c *Client) Complete(ctx context.Context, primaryModel, fallbackModel string, messages []ChatMessage) (string, int, int, string, error) {
	models := []string{primaryModel}
	if fallbackModel != "" && fallbackModel != primaryModel {
		models = append(models, fallbackModel)
	}

	var lastErr error
	for _, model := range models {
		msg, promptTok, compTok, err := c.callModel(ctx, model, messages, nil)
		if err == nil {
			return msg.Content, promptTok, compTok, model, nil
		}
		lastErr = err
	}

	return "", 0, 0, "", fmt.Errorf("all models failed, last error: %w", lastErr)
}

func (c *Client) CompleteWithTools(ctx context.Context, primaryModel, fallbackModel string, messages []ChatMessage, tools []ToolDefinition) (ChatMessage, int, int, string, error) {
	models := []string{primaryModel}
	if fallbackModel != "" && fallbackModel != primaryModel {
		models = append(models, fallbackModel)
	}

	var lastErr error
	for _, model := range models {
		msg, promptTok, compTok, err := c.callModel(ctx, model, messages, tools)
		if err == nil {
			return msg, promptTok, compTok, model, nil
		}
		lastErr = err
	}

	return ChatMessage{}, 0, 0, "", fmt.Errorf("all models failed, last error: %w", lastErr)
}

func (c *Client) callModel(ctx context.Context, model string, messages []ChatMessage, tools []ToolDefinition) (ChatMessage, int, int, error) {
	reqBody := ChatCompletionRequest{
		Model:    model,
		Messages: messages,
		Tools:    tools,
	}
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return ChatMessage{}, 0, 0, err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/v1/chat/completions", bytes.NewReader(bodyBytes))
	if err != nil {
		return ChatMessage{}, 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ChatMessage{}, 0, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return ChatMessage{}, 0, 0, fmt.Errorf("model api returned status %d", resp.StatusCode)
	}

	var chatResp ChatCompletionResponse
	if err := json.NewDecoder(resp.Body).Decode(&chatResp); err != nil {
		return ChatMessage{}, 0, 0, err
	}

	if len(chatResp.Choices) == 0 {
		return ChatMessage{}, 0, 0, fmt.Errorf("no choices returned from model")
	}

	return chatResp.Choices[0].Message, chatResp.Usage.PromptTokens, chatResp.Usage.CompletionTokens, nil
}
