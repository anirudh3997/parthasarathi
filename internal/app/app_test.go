package app

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/anirudh3997/parthasarathi/internal/adapters/agentgateway"
)

func TestWebhookAuthAndAllowlist(t *testing.T) {
	cfg := Config{
		WebhookSecret: "secret123",
		AllowedUsers:  []int64{999},
		BotToken:      "bot-token",
		AgentGateway:  agentgateway.Config{BaseURL: "http://localhost:8081", Model: "gpt-4"},
	}

	srv := NewServer(nil, cfg, nil)

	// Test 1: Missing or wrong header
	req := httptest.NewRequest("POST", "/webhook/telegram", bytes.NewBuffer([]byte(`{}`)))
	rec := httptest.NewRecorder()
	srv.HandleWebhook(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d", rec.Code)
	}

	// Test 2: Correct header, but unallowed user / empty body
	req = httptest.NewRequest("POST", "/webhook/telegram", bytes.NewBuffer([]byte(`{"update_id":1, "message":{"chat":{"type":"private"}, "from":{"id":111}, "text":"hi"}}`)))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "secret123")
	rec = httptest.NewRecorder()
	srv.HandleWebhook(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for disallowed user, got %d", rec.Code)
	}
}
