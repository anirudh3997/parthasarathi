package worker

import (
	"context"
	"fmt"
	"log"

	"github.com/anirudh3997/parthasarathi/internal/adapters/agentgateway"
	"github.com/anirudh3997/parthasarathi/internal/app"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
)

type ProcessMessageArgs struct {
	TenantID  string `json:"tenant_id"`
	UserID    string `json:"user_id"`
	ChatID    string `json:"chat_id"`
	MessageID string `json:"message_id"`
}

func (ProcessMessageArgs) Kind() string { return "process_message" }

type ProcessMessageWorker struct {
	river.WorkerDefaults[ProcessMessageArgs]
	db            *pgxpool.Pool
	client        *agentgateway.Client
	botToken      string
	primaryModel  string
	fallbackModel string
}

func NewProcessMessageWorker(db *pgxpool.Pool, agentGatewayURL, botToken, primaryModel, fallbackModel string) *ProcessMessageWorker {
	return &ProcessMessageWorker{
		db:            db,
		client:        agentgateway.NewClient(agentGatewayURL),
		botToken:      botToken,
		primaryModel:  primaryModel,
		fallbackModel: fallbackModel,
	}
}

func (w *ProcessMessageWorker) Work(ctx context.Context, job *river.Job[ProcessMessageArgs]) error {
	args := job.Args

	tx, err := w.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	// Set RLS tenant config
	_, err = tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", args.TenantID)
	if err != nil {
		return fmt.Errorf("failed to set tenant config: %w", err)
	}

	// Find or create conversation for this user
	var convID string
	err = tx.QueryRow(ctx, `SELECT id::text FROM conversations WHERE user_id = $1 LIMIT 1`, args.UserID).Scan(&convID)
	if err != nil {
		err = tx.QueryRow(ctx, `INSERT INTO conversations (user_id, tenant_id) VALUES ($1, $2) RETURNING id::text`, args.UserID, args.TenantID).Scan(&convID)
		if err != nil {
			return fmt.Errorf("failed to create conversation: %w", err)
		}
	}

	// Fetch message content securely from PostgreSQL using MessageID
	var text string
	err = tx.QueryRow(ctx, `SELECT content FROM messages WHERE id = $1 AND tenant_id = $2`, args.MessageID, args.TenantID).Scan(&text)
	if err != nil {
		return fmt.Errorf("failed to retrieve stored user message: %w", err)
	}

	// Retrieve last 20 messages for context
	rows, err := tx.Query(ctx, `SELECT role, content FROM messages WHERE conversation_id = $1 ORDER BY created_at DESC LIMIT 20`, convID)
	if err != nil {
		return fmt.Errorf("failed to fetch message history: %w", err)
	}
	defer rows.Close()

	var history []agentgateway.ChatMessage
	for rows.Next() {
		var role, content string
		if err := rows.Scan(&role, &content); err != nil {
			return err
		}
		history = append(history, agentgateway.ChatMessage{Role: role, Content: content})
	}
	// Reverse history to chronological order
	for i, j := 0, len(history)-1; i < j; i, j = i+1, j-1 {
		history[i], history[j] = history[j], history[i]
	}

	// Call model via AgentGateway with fallback
	reply, promptTok, compTok, usedModel, err := w.client.Complete(ctx, w.primaryModel, w.fallbackModel, history)
	if err != nil {
		return fmt.Errorf("model completion failed: %w", err)
	}

	// Store assistant reply
	_, err = tx.Exec(ctx, `INSERT INTO messages (conversation_id, user_id, tenant_id, role, content) VALUES ($1, $2, $3, 'assistant', $4)`, convID, args.UserID, args.TenantID, reply)
	if err != nil {
		return fmt.Errorf("failed to store assistant message: %w", err)
	}

	// Record usage & cost in usage_ledger (propagate error strictly)
	_, err = tx.Exec(ctx, `
		INSERT INTO usage_ledger (tenant_id, user_id, provider, model, prompt_tokens, completion_tokens, cost_usd)
		VALUES ($1, $2, 'agentgateway', $3, $4, $5, 0.001)
	`, args.TenantID, args.UserID, usedModel, promptTok, compTok)
	if err != nil {
		return fmt.Errorf("failed to record usage ledger: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit tx: %w", err)
	}

	// Send Telegram message reply
	if w.botToken != "" && args.ChatID != "" {
		if err := app.SendTelegramMessage(w.botToken, args.ChatID, reply); err != nil {
			log.Printf("Failed to send telegram message: %v", err)
			return err
		}
	}

	return nil
}
