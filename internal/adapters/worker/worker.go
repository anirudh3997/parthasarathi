package worker

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/anirudh3997/parthasarathi/internal/adapters/agentgateway"
	"github.com/anirudh3997/parthasarathi/internal/app"
	"github.com/anirudh3997/parthasarathi/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
)

type ProcessMessageWorker struct {
	river.WorkerDefaults[domain.ProcessMessageArgs]
	db         *pgxpool.Pool
	client     *agentgateway.Client
	botToken   string
	gatewayURL string
}

func NewProcessMessageWorker(db *pgxpool.Pool, agentGatewayURL, botToken, gatewayModel string) *ProcessMessageWorker {
	return &ProcessMessageWorker{
		db:         db,
		client:     agentgateway.NewClient(agentGatewayURL),
		botToken:   botToken,
		gatewayURL: agentGatewayURL,
	}
}

func (w *ProcessMessageWorker) Work(ctx context.Context, job *river.Job[domain.ProcessMessageArgs]) error {
	args := job.Args

	var convID string
	var existingPayload string
	var existingStatus string
	var claimed bool

	// Step 1: Lease-based claim / upsert atomically before calling model
	{
		tx, err := w.db.Begin(ctx)
		if err != nil {
			return fmt.Errorf("failed to begin claim tx: %w", err)
		}
		defer func() {
			if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				log.Printf("rollback error: %v", rbErr)
			}
		}()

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

		// Attempt lease claim / upsert with expiry for active processing locks (2 minutes)
		err = tx.QueryRow(ctx, `
			INSERT INTO outbound_deliveries (tenant_id, inbound_message_id, chat_id, payload, status)
			VALUES ($1, $2, $3, '', 'processing')
			ON CONFLICT (inbound_message_id) DO UPDATE
			SET status = 'processing', updated_at = NOW()
			WHERE outbound_deliveries.status IN ('pending', 'failed')
			   OR (outbound_deliveries.status = 'processing' AND outbound_deliveries.updated_at < NOW() - INTERVAL '2 minutes')
			RETURNING status, payload
		`, args.TenantID, args.MessageID, args.ChatID).Scan(&existingStatus, &existingPayload)

		if err == nil {
			if existingStatus == "delivered" {
				if err := tx.Commit(ctx); err != nil {
					return fmt.Errorf("failed to commit claim tx: %w", err)
				}
				return nil
			}
			if existingPayload == "" {
				claimed = true
			}
		} else if errors.Is(err, pgx.ErrNoRows) {
			// Row exists and is currently locked by another active worker (processing within lease) or delivered
			err = tx.QueryRow(ctx, `
				SELECT status, payload FROM outbound_deliveries WHERE inbound_message_id = $1 AND tenant_id = $2
			`, args.MessageID, args.TenantID).Scan(&existingStatus, &existingPayload)
			if err != nil {
				return fmt.Errorf("failed to fetch locked outbox record: %w", err)
			}
			if existingStatus == "delivered" {
				if err := tx.Commit(ctx); err != nil {
					return fmt.Errorf("failed to commit claim tx: %w", err)
				}
				return nil
			}
		} else {
			return fmt.Errorf("failed to claim outbox slot: %w", err)
		}

		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("failed to commit claim tx: %w", err)
		}
	}

	if existingStatus == "delivered" {
		return nil
	}

	var reply string
	var promptTok, compTok int
	var usedModel string

	if claimed {
		// We hold the processing lease. Fetch history and call model.
		var history []agentgateway.ChatMessage
		{
			tx, err := w.db.Begin(ctx)
			if err != nil {
				return fmt.Errorf("failed to begin history tx: %w", err)
			}
			defer func() {
				if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
					log.Printf("rollback error: %v", rbErr)
				}
			}()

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

			for i, j := 0, len(history)-1; i < j; i, j = i+1, j-1 {
				history[i], history[j] = history[j], history[i]
			}

			if err := tx.Commit(ctx); err != nil {
				return fmt.Errorf("failed to commit history tx: %w", err)
			}
		}

		// Call model OUTSIDE database transaction using the single-model gateway client
		var modelErr error
		result, modelErr := w.client.Chat(ctx, agentgateway.ChatRequest{
			Messages: history,
			Meta: agentgateway.Meta{
				TenantID:    args.TenantID,
				ExecutionID: args.MessageID,
			},
		})
		if modelErr != nil {
			if txErr := w.updateOutboxStatus(ctx, args.TenantID, args.MessageID, "pending", ""); txErr != nil {
				log.Printf("failed to reset outbox status after model error: %v", txErr)
			}
			return fmt.Errorf("model completion failed: %w", modelErr)
		}

		reply = result.Message.Content
		promptTok = result.Usage.PromptTokens
		compTok = result.Usage.CompletionTokens
		usedModel = result.ReportedModel

		// Persist assistant message, usage ledger, and outbox payload atomically
		tx, err := w.db.Begin(ctx)
		if err != nil {
			return fmt.Errorf("failed to begin persist tx: %w", err)
		}
		defer func() {
			if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				log.Printf("rollback error: %v", rbErr)
			}
		}()

		if _, err := tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", args.TenantID); err != nil {
			return fmt.Errorf("failed to set tenant config: %w", err)
		}

		_, err = tx.Exec(ctx, `
			UPDATE outbound_deliveries
			SET payload = $3, status = 'pending', updated_at = NOW()
			WHERE inbound_message_id = $1 AND tenant_id = $2
		`, args.MessageID, args.TenantID, reply)
		if err != nil {
			return fmt.Errorf("failed to update outbox payload: %w", err)
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO messages (conversation_id, user_id, tenant_id, role, content, metadata)
			VALUES ($1, $2, $3, 'assistant', $4, jsonb_build_object('inbound_message_id', $5))
			ON CONFLICT DO NOTHING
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
			return fmt.Errorf("failed to commit persist tx: %w", err)
		}

	} else {
		if existingPayload == "" {
			return fmt.Errorf("outbox payload not yet ready (another worker is processing)")
		}
		reply = existingPayload
	}

	// Step 2: Send Telegram message and update outbox status upon success
	if w.botToken != "" && args.ChatID != "" {
		if err := app.SendTelegramMessage(w.botToken, args.ChatID, reply); err != nil {
			log.Printf("Failed to send telegram message (will retry): %v", err)
			if txErr := w.incrementOutboxAttempts(ctx, args.TenantID, args.MessageID); txErr != nil {
				return fmt.Errorf("failed to increment outbox attempts: %w", txErr)
			}
			return err
		}

		if err := w.updateOutboxStatus(ctx, args.TenantID, args.MessageID, "delivered", reply); err != nil {
			return fmt.Errorf("failed to mark outbox as delivered: %w", err)
		}
	}

	return nil
}

func (w *ProcessMessageWorker) updateOutboxStatus(ctx context.Context, tenantID, messageID, status, payload string) error {
	tx, err := w.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			log.Printf("rollback error: %v", rbErr)
		}
	}()

	if _, err := tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", tenantID); err != nil {
		return err
	}

	if payload != "" {
		_, err = tx.Exec(ctx, `
			UPDATE outbound_deliveries
			SET status = $3, payload = $4, updated_at = NOW()
			WHERE inbound_message_id = $1 AND tenant_id = $2
		`, messageID, tenantID, status, payload)
	} else {
		_, err = tx.Exec(ctx, `
			UPDATE outbound_deliveries
			SET status = $3, updated_at = NOW()
			WHERE inbound_message_id = $1 AND tenant_id = $2
		`, messageID, tenantID, status)
	}
	if err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func (w *ProcessMessageWorker) incrementOutboxAttempts(ctx context.Context, tenantID, messageID string) error {
	tx, err := w.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			log.Printf("rollback error: %v", rbErr)
		}
	}()

	if _, err := tx.Exec(ctx, "SELECT set_config('app.current_tenant_id', $1, true)", tenantID); err != nil {
		return err
	}

	_, err = tx.Exec(ctx, `
		UPDATE outbound_deliveries
		SET attempts = attempts + 1, updated_at = NOW()
		WHERE inbound_message_id = $1 AND tenant_id = $2
	`, messageID, tenantID)
	if err != nil {
		return err
	}

	return tx.Commit(ctx)
}
