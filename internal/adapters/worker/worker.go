package worker

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/anirudh3997/parthasarathi/internal/adapters/agentgateway"
	"github.com/anirudh3997/parthasarathi/internal/app"
	"github.com/anirudh3997/parthasarathi/internal/domain"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
)

type ProcessMessageWorker struct {
	river.WorkerDefaults[domain.ProcessMessageArgs]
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

func (w *ProcessMessageWorker) Work(ctx context.Context, job *river.Job[domain.ProcessMessageArgs]) error {
	args := job.Args

	// Step 1: Read conversation history and message in a short read transaction
	var convID string
	var text string
	var userMsgCreatedAt time.Time

	{
		tx, err := w.db.Begin(ctx)
		if err != nil {
			return fmt.Errorf("failed to begin read tx: %w", err)
		}
		defer tx.Rollback(ctx)

		if _, err := tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", args.TenantID); err != nil {
			return fmt.Errorf("failed to set tenant config: %w", err)
		}

		// Find or create conversation scoped by tenant and user
		err = tx.QueryRow(ctx, `SELECT id::text FROM conversations WHERE user_id = $1 AND tenant_id = $2 LIMIT 1`, args.UserID, args.TenantID).Scan(&convID)
		if err != nil {
			err = tx.QueryRow(ctx, `INSERT INTO conversations (user_id, tenant_id) VALUES ($1, $2) RETURNING id::text`, args.UserID, args.TenantID).Scan(&convID)
			if err != nil {
				return fmt.Errorf("failed to create conversation: %w", err)
			}
		}

		// Fetch message content and created_at securely
		err = tx.QueryRow(ctx, `SELECT content, created_at FROM messages WHERE id = $1 AND tenant_id = $2`, args.MessageID, args.TenantID).Scan(&text, &userMsgCreatedAt)
		if err != nil {
			return fmt.Errorf("failed to retrieve stored user message: %w", err)
		}

		// Check if already processed using explicit inbound message ID in metadata
		var alreadyProcessed bool
		err = tx.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM messages 
				WHERE conversation_id = $1 
				  AND role = 'assistant' 
				  AND metadata->>'inbound_message_id' = $2
			)
		`, convID, args.MessageID).Scan(&alreadyProcessed)
		if err != nil {
			return fmt.Errorf("failed to check idempotency: %w", err)
		}
		if alreadyProcessed {
			return nil
		}

		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("failed to commit read tx: %w", err)
		}
	}

	// Step 2: Fetch history for model context
	var history []agentgateway.ChatMessage
	{
		tx, err := w.db.Begin(ctx)
		if err != nil {
			return fmt.Errorf("failed to begin history tx: %w", err)
		}
		defer tx.Rollback(ctx)

		if _, err := tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", args.TenantID); err != nil {
			return fmt.Errorf("failed to set tenant config: %w", err)
		}

		rows, err := tx.Query(ctx, `SELECT role, content FROM messages WHERE conversation_id = $1 ORDER BY created_at DESC LIMIT 20`, convID)
		if err != nil {
			return fmt.Errorf("failed to fetch message history: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			var role, content string
			if err := rows.Scan(&role, &content); err != nil {
				return err
			}
			history = append(history, agentgateway.ChatMessage{Role: role, Content: content})
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("rows error in message history: %w", err)
		}

		// Reverse history to chronological order
		for i, j := 0, len(history)-1; i < j; i, j = i+1, j-1 {
			history[i], history[j] = history[j], history[i]
		}

		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("failed to commit history tx: %w", err)
		}
	}

	// Step 3: Call model via AgentGateway OUTSIDE any open transaction
	reply, promptTok, compTok, usedModel, err := w.client.Complete(ctx, w.primaryModel, w.fallbackModel, history)
	if err != nil {
		return fmt.Errorf("model completion failed: %w", err)
	}

	// Step 4: Store assistant reply with inbound message ID in metadata and record usage in write transaction
	{
		tx, err := w.db.Begin(ctx)
		if err != nil {
			return fmt.Errorf("failed to begin write tx: %w", err)
		}
		defer tx.Rollback(ctx)

		if _, err := tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", args.TenantID); err != nil {
			return fmt.Errorf("failed to set tenant config: %w", err)
		}

		// Double-check idempotency inside write tx using inbound message ID in metadata
		var alreadyProcessed bool
		err = tx.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM messages 
				WHERE conversation_id = $1 
				  AND role = 'assistant' 
				  AND metadata->>'inbound_message_id' = $2
			)
		`, convID, args.MessageID).Scan(&alreadyProcessed)
		if err != nil {
			return fmt.Errorf("failed to check idempotency in write tx: %w", err)
		}
		if alreadyProcessed {
			if err := tx.Commit(ctx); err != nil {
				return fmt.Errorf("failed to commit write tx: %w", err)
			}
			return nil
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO messages (conversation_id, user_id, tenant_id, role, content, metadata) 
			VALUES ($1, $2, $3, 'assistant', $4, jsonb_build_object('inbound_message_id', $5))
		`, convID, args.UserID, args.TenantID, reply, args.MessageID)
		if err != nil {
			return fmt.Errorf("failed to store assistant message: %w", err)
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO usage_ledger (tenant_id, user_id, provider, model, prompt_tokens, completion_tokens, cost_usd)
			VALUES ($1, $2, 'agentgateway', $3, $4, $5, 0.001)
		`, args.TenantID, args.UserID, usedModel, promptTok, compTok)
		if err != nil {
			return fmt.Errorf("failed to record usage ledger: %w", err)
		}

		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("failed to commit write tx: %w", err)
		}
	}

	// Step 5: Send Telegram message reply
	if w.botToken != "" && args.ChatID != "" {
		if err := app.SendTelegramMessage(w.botToken, args.ChatID, reply); err != nil {
			log.Printf("Failed to send telegram message: %v", err)
			return err
		}
	}

	return nil
}
