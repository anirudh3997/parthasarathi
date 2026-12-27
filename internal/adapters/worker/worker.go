package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/anirudh3997/parthasarathi/internal/adapters/agentgateway"
	"github.com/anirudh3997/parthasarathi/internal/app"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Worker struct {
	db            *pgxpool.Pool
	client        *agentgateway.Client
	botToken      string
	primaryModel  string
	fallbackModel string
}

func NewWorker(db *pgxpool.Pool, agentGatewayURL, botToken, primaryModel, fallbackModel string) *Worker {
	return &Worker{
		db:            db,
		client:        agentgateway.NewClient(agentGatewayURL),
		botToken:      botToken,
		primaryModel:  primaryModel,
		fallbackModel: fallbackModel,
	}
}

func (w *Worker) Start(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.pollAndProcess(ctx)
		}
	}
}

func (w *Worker) pollAndProcess(ctx context.Context) {
	tx, err := w.db.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)

	// Fetch available job from river.river_job
	var jobID int64
	var argsJSON []byte
	err = tx.QueryRow(ctx, `
		SELECT id, args FROM river.river_job 
		WHERE state = 'available' AND queue = 'default'
		ORDER.BY priority DESC, id ASC 
		FOR UPDATE SKIP LOCKED 
		LIMIT 1
	`).Scan(&jobID, &argsJSON)
	if err != nil {
		return
	}

	// Mark job as running
	_, _ = tx.Exec(ctx, `UPDATE river.river_job SET state = 'running', attempted_at = NOW(), attempt = attempt + 1 WHERE id = $1`, jobID)
	if err := tx.Commit(ctx); err != nil {
		return
	}

	// Parse job args holding IDs only
	var args struct {
		TenantID string `json:"tenant_id"`
		UserID   string `json:"user_id"`
		ChatID   string `json:"chat_id"`
		Text     string `json:"text"`
	}
	if err := json.Unmarshal(argsJSON, &args); err != nil {
		w.failJob(ctx, jobID, err)
		return
	}

	// Process conversation & model call in transaction
	processCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	err = w.handleMessage(processCtx, args.TenantID, args.UserID, args.ChatID, args.Text, jobID)
	if err != nil {
		w.failJob(ctx, jobID, err)
	} else {
		w.completeJob(ctx, jobID)
	}
}

func (w *Worker) handleMessage(ctx context.Context, tenantID, userID, chatID, text string, jobID int64) error {
	tx, err := w.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// Set RLS tenant config
	_, err = tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", tenantID)
	if err != nil {
		return err
	}

	// Find or create conversation for this user
	var convID string
	err = tx.QueryRow(ctx, `SELECT id::text FROM conversations WHERE user_id = $1 LIMIT 1`, userID).Scan(&convID)
	if err != nil {
		err = tx.QueryRow(ctx, `INSERT INTO conversations (user_id, tenant_id) VALUES ($1, $2) RETURNING id::text`, userID, tenantID).Scan(&convID)
		if err != nil {
			return err
		}
	}

	// Store user message
	_, err = tx.Exec(ctx, `INSERT INTO messages (conversation_id, user_id, tenant_id, role, content) VALUES ($1, $2, $3, 'user', $4)`, convID, userID, tenantID, text)
	if err != nil {
		return err
	}

	// Retrieve last 20 messages for context
	rows, err := tx.Query(ctx, `SELECT role, content FROM messages WHERE conversation_id = $1 ORDER BY created_at DESC LIMIT 20`, convID)
	if err != nil {
		return err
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
		return err
	}

	// Store assistant reply
	_, err = tx.Exec(ctx, `INSERT INTO messages (conversation_id, user_id, tenant_id, role, content) VALUES ($1, $2, $3, 'assistant', $4)`, convID, userID, tenantID, reply)
	if err != nil {
		return err
	}

	// Record usage & cost in usage_ledger
	_, err = tx.Exec(ctx, `
		INSERT INTO usage_ledger (tenant_id, user_id, provider, model, prompt_tokens, completion_tokens, cost_usd)
		VALUES ($1, $2, 'agentgateway', $3, $4, $5, 0.001)
	`, tenantID, userID, usedModel, promptTok, compTok)
	if err != nil {
		log.Printf("Failed to record usage ledger: %v", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}

	// Send Telegram message reply
	if w.botToken != "" && chatID != "" {
		if err := app.SendTelegramMessage(w.botToken, chatID, reply); err != nil {
			log.Printf("Failed to send telegram message: %v", err)
			return err
		}
	}

	return nil
}

func (w *Worker) completeJob(ctx context.Context, jobID int64) {
	_, _ = w.db.Exec(ctx, `UPDATE river.river_job SET state = 'completed', finalized_at = NOW() WHERE id = $1`, jobID)
}

func (w *Worker) failJob(ctx context.Context, jobID int64, err error) {
	log.Printf("Job %d failed: %v", jobID, err)
	_, _ = w.db.Exec(ctx, `UPDATE river.river_job SET state = 'discarded', finalized_at = NOW(), error = $2 WHERE id = $1`, jobID, err.Error())
}
