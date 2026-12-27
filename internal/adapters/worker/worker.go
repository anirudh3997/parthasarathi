package worker

import (
	"context"
	"fmt"
	"log"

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

	// Step 1: Check outbox status and conversation/message
	var convID string
	var text string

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

		// Fetch message content securely
		err = tx.QueryRow(ctx, `SELECT content FROM messages WHERE id = $1 AND tenant_id = $2`, args.MessageID, args.TenantID).Scan(&text)
		if err != nil {
			return fmt.Errorf("failed to retrieve stored user message: %w", err)
		}

		// Check outbox delivery status
		var outboxStatus string
		err = tx.QueryRow(ctx, `SELECT status FROM outbound_deliveries WHERE inbound_message_id = $1 AND tenant_id = $2`, args.MessageID, args.TenantID).Scan(&outboxStatus)
		if err == nil {
			if outboxStatus == "delivered" {
				if err := tx.Commit(ctx); err != nil {
					return fmt.Errorf("failed to commit read tx: %w", err)
				}
				return nil
			}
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

	var reply string
	var promptTok, compTok int
	var usedModel string

	// Check if outbox already has payload from a previous attempt
	var existingPayload string
	{
		tx, err := w.db.Begin(ctx)
		if err == nil {
			_, _ = tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", args.TenantID)
			_ = tx.QueryRow(ctx, `SELECT payload FROM outbound_deliveries WHERE inbound_message_id = $1 AND tenant_id = $2`, args.MessageID, args.TenantID).Scan(&existingPayload)
			_ = tx.Commit(ctx)
		}
	}

	if existingPayload != "" {
		reply = existingPayload
		usedModel = w.primaryModel
	} else {
		// Step 3: Call model via AgentGateway OUTSIDE any open transaction
		var modelErr error
		reply, promptTok, compTok, usedModel, modelErr = w.client.Complete(ctx, w.primaryModel, w.fallbackModel, history)
		if modelErr != nil {
			return fmt.Errorf("model completion failed: %w", modelErr)
		}

		// Step 4: Persist assistant message, usage ledger, and outbox record atomically with race protection (unique constraint on inbound_message_id)
		tx, err := w.db.Begin(ctx)
		if err != nil {
			return fmt.Errorf("failed to begin write tx: %w", err)
		}
		defer tx.Rollback(ctx)

		if _, err := tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", args.TenantID); err != nil {
			return fmt.Errorf("failed to set tenant config: %w", err)
		}

		// Upsert / insert outbox record with UNIQUE constraint on inbound_message_id
		var currentStatus string
		err = tx.QueryRow(ctx, `
			INSERT INTO outbound_deliveries (tenant_id, inbound_message_id, chat_id, payload, status)
			VALUES ($1, $2, $3, $4, 'pending')
			ON CONFLICT (inbound_message_id) DO UPDATE SET updated_at = NOW()
			RETURNING status
		`, args.TenantID, args.MessageID, args.ChatID, reply).Scan(&currentStatus)
		if err != nil {
			return fmt.Errorf("failed to upsert outbox record: %w", err)
		}

		if currentStatus == "delivered" {
			if err := tx.Commit(ctx); err != nil {
				return fmt.Errorf("failed to commit write tx: %w", err)
			}
			return nil
		}

		// Insert assistant response message if not already inserted
		_, err = tx.Exec(ctx, `
			INSERT INTO messages (conversation_id, user_id, tenant_id, role, content, metadata)
			VALUES ($1, $2, $3, 'assistant', $4, jsonb_build_object('inbound_message_id', $5))
			ON CONFLICT DO NOTHING
		`, convID, args.UserID, args.TenantID, reply, args.MessageID)
		if err != nil {
			return fmt.Errorf("failed to store assistant message: %w", err)
		}

		// Record usage ledger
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

	// Step 5: Send Telegram message and update outbox status upon success
	if w.botToken != "" && args.ChatID != "" {
		if err := app.SendTelegramMessage(w.botToken, args.ChatID, reply); err != nil {
			log.Printf("Failed to send telegram message (will retry): %v", err)
			// Increment attempts and return error so River retries delivery
			tx, bErr := w.db.Begin(ctx)
			if bErr == nil {
				_, _ = tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", args.TenantID)
				_, _ = tx.Exec(ctx, "UPDATE outbound_deliveries SET attempts = attempts + 1, updated_at = NOW() WHERE inbound_message_id = $1 AND tenant_id = $2", args.MessageID, args.TenantID)
				_ = tx.Commit(ctx)
			}
			return err
		}

		// Mark outbox as delivered
		tx, err := w.db.Begin(ctx)
		if err == nil {
			_, _ = tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", args.TenantID)
			_, _ = tx.Exec(ctx, "UPDATE outbound_deliveries SET status = 'delivered', updated_at = NOW() WHERE inbound_message_id = $1 AND tenant_id = $2", args.MessageID, args.TenantID)
			_ = tx.Commit(ctx)
		}
	}

	return nil
}
