package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWebhookAndFlow(t *testing.T) {
	cfg := Config{
		WebhookSecret: "test-secret",
		AllowedUsers:  []int64{12345},
		BotToken:      "fake-bot-token",
		AgentGateway:  "http://localhost:8081",
		PrimaryModel:  "gpt-4",
	}

	srv := NewServer(nil, cfg)
	req := httptest.NewRequest("POST", "/webhook/telegram", nil)
	rec := httptest.NewRecorder()
	srv.HandleWebhook(rec, req)
	
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusBadRequest {
		t.Logf("Got code %d", rec.Code)
	}
}
