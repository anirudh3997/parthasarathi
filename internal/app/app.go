package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"

	"github.com/anirudh3997/parthasarathi/internal/adapters/agentgateway"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Config struct {
	WebhookSecret string
	AllowedUsers  []int64
	BotToken      string
	AgentGateway  string
	PrimaryModel  string
	FallbackModel string
}

type Server struct {
	db     *pgxpool.Pool
	cfg    Config
	client *agentgateway.Client
}

func NewServer(db *pgxpool.Pool, cfg Config) *Server {
	return &Server{
		db:     db,
		cfg:    cfg,
		client: agentgateway.NewClient(cfg.AgentGateway),
	}
}

// Telegram Update structures
type TelegramUpdate struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		MessageID int64 `json:"message_id"`
		From      struct {
			ID int64 `json:"id"`
		} `json:"from"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
		Text string `json:"text"`
	} `json:"message"`
}

func (s *Server) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// 1. Verify Telegram secret token header
	secretHeader := r.Header.Get("X-Telegram-Bot-Api-Secret-Token")
	if s.cfg.WebhookSecret == "" || secretHeader != s.cfg.WebhookSecret {
		http.Error(w, "Unauthorized secret token", http.StatusUnauthorized)
		return
	}

	var update TelegramUpdate
	if err := json.NewDecoder(r.Body).Decode(&update); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	if update.Message == nil || update.Message.Chat.Type != "private" {
		w.WriteHeader(http.StatusOK)
		return
	}

	userId := update.Message.From.ID
	allowed := false
	for _, id := range s.cfg.AllowedUsers {
		if id == userId {
			allowed = true
			break
		}
	}
	if !allowed || len(s.cfg.AllowedUsers) == 0 {
		http.Error(w, "User not allowed", http.StatusForbidden)
		return
	}

	ctx := r.Context()
	updateIDStr := strconv.FormatInt(update.UpdateID, 10)
	providerUserID := strconv.FormatInt(userId, 10)

	// 2. Identity lookup or transactional creation
	tenantID, userID, err := s.getOrCreateIdentity(ctx, "telegram", providerUserID)
	if err != nil {
		log.Printf("Failed to get or create identity: %v", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	// 3. Deduplication & Enqueue job in single transaction
	tx, err := s.db.Begin(ctx)
	if err != nil {
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback(ctx)

	// Set tenant context for RLS
	_, err = tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", tenantID)
	if err != nil {
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	// Check deduplication
	var dedupExists bool
	err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM inbound_updates_dedup WHERE source = 'telegram' AND bot_id = $1 AND update_id = $2)", s.cfg.BotToken, updateIDStr).Scan(&dedupExists)
	if err != nil {
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	if dedupExists {
		w.WriteHeader(http.StatusOK)
		return // idempotent ack
	}

	_, err = tx.Exec(ctx, "INSERT INTO inbound_updates_dedup (source, bot_id, update_id, tenant_id) VALUES ('telegram', $1, $2, $3)", s.cfg.BotToken, updateIDStr, tenantID)
	if err != nil {
		// if concurrent duplicate insert, gracefully ack
		w.WriteHeader(http.StatusOK)
		return
	}

	// Enqueue River job (or record in local job queue / table if river job)
	// For River integration, we insert into river.river_job or use river client.
	// Since args hold IDs only: tenant_id, user_id, chat_id, message_text
	chatIdStr := strconv.FormatInt(update.Message.Chat.ID, 10)
	_, err = tx.Exec(ctx, `
		INSERT INTO river.river_job (args, queue, state)
		VALUES (json_build_object('tenant_id', $1::uuid, 'user_id', $2::uuid, 'chat_id', $3, 'text', $4), 'default', 'available')
	`, tenantID, userID, chatIdStr, update.Message.Text)
	if err != nil {
		// Fallback or handle river_job insert
		log.Printf("Failed to enqueue river job: %v", err)
	}

	if err := tx.Commit(ctx); err != nil {
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (s *Server) getOrCreateIdentity(ctx context.Context, provider, providerUserID string) (string, string, error) {
	// Try lookup function first
	var tenantID, userID string
	err := s.db.QueryRow(ctx, "SELECT tenant_id::text, user_id::text FROM lookup_identity_tenant($1, $2)", provider, providerUserID).Scan(&tenantID, &userID)
	if err == nil && tenantID != "" {
		return tenantID, userID, nil
	}

	// Create tenant, user, identity transactionally with advisory lock or upsert
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback(ctx)

	// Check again inside tx
	err = tx.QueryRow(ctx, "SELECT tenant_id::text, user_id::text FROM lookup_identity_tenant($1, $2)", provider, providerUserID).Scan(&tenantID, &userID)
	if err == nil && tenantID != "" {
		return tenantID, userID, nil
	}

	// Create new tenant
	err = tx.QueryRow(ctx, "INSERT INTO tenants (name) VALUES ('Telegram User ' || $1) RETURNING id::text", providerUserID).Scan(&tenantID)
	if err != nil {
		return "", "", err
	}

	// Set tenant context for RLS
	_, err = tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", tenantID)
	if err != nil {
		return "", "", err
	}

	// Create user
	err = tx.QueryRow(ctx, "INSERT INTO users (tenant_id, display_name) VALUES ($1, 'User ' || $2) RETURNING id::text", tenantID, providerUserID).Scan(&userID)
	if err != nil {
		return "", "", err
	}

	// Create identity
	_, err = tx.Exec(ctx, "INSERT INTO identities (tenant_id, user_id, provider, provider_user_id) VALUES ($1, $2, $3, $4)", tenantID, userID, provider, providerUserID)
	if err != nil {
		return "", "", err
	}

	if err := tx.Commit(ctx); err != nil {
		return "", "", err
	}

	return tenantID, userID, nil
}

func SendTelegramMessage(botToken, chatId, text string) error {
	apiURL := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", botToken)
	payload, _ := json.Marshal(map[string]any{
		"chat_id": chatId,
		"text":    text,
	})
	resp, err := http.Post(apiURL, "application/json", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("telegram api error status %d", resp.StatusCode)
	}
	return nil
}
