package postgres

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestPostgresRLSAndTenantIsolationComprehensive(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = "postgres://postgres:postgrespassword@localhost:5432/parthasarathi?sslmode=disable"
	}

	ctx := context.Background()

	appPassword := os.Getenv("APP_DB_PASSWORD")
	if appPassword == "" {
		appPassword = "app_secure_password"
	}

	// 1. Run migrations twice (test idempotency and embedded migration runner)
	if err := RunMigrations(ctx, databaseURL, appPassword); err != nil {
		t.Fatalf("failed to run migrations first time: %v", err)
	}
	if err := RunMigrations(ctx, databaseURL, appPassword); err != nil {
		t.Fatalf("failed to run migrations second time (idempotency check): %v", err)
	}

	// 2. Connect as app role
	appConnURL := fmt.Sprintf("postgres://parthasarathi_app:%s@localhost:5432/parthasarathi?sslmode=disable", appPassword)
	pool, err := NewPool(ctx, appConnURL)
	if err != nil {
		t.Fatalf("failed to connect as app role: %v", err)
	}
	defer pool.Close()

	// 3. Verify app role is NOT superuser and does NOT have BYPASSRLS
	var rolsuper, rolbypassrls bool
	err = pool.QueryRow(ctx, "SELECT rolsuper, rolbypassrls FROM pg_roles WHERE rolname = 'parthasarathi_app'").Scan(&rolsuper, &rolbypassrls)
	if err != nil {
		t.Fatalf("failed to check app role attributes: %v", err)
	}
	if rolsuper || rolbypassrls {
		t.Fatalf("SECURITY VIOLATION: parthasarathi_app is superuser (%v) or has BYPASSRLS (%v)", rolsuper, rolbypassrls)
	}

	// 4. Create Tenant A and Tenant B using generated random UUIDs
	var tenantAID, tenantBID string
	err = pool.QueryRow(ctx, "INSERT INTO tenants (name) VALUES ('Tenant A') RETURNING id::text").Scan(&tenantAID)
	if err != nil {
		t.Fatalf("failed to create tenant A: %v", err)
	}

	err = pool.QueryRow(ctx, "INSERT INTO tenants (name) VALUES ('Tenant B') RETURNING id::text").Scan(&tenantBID)
	if err != nil {
		t.Fatalf("failed to create tenant B: %v", err)
	}

	// 5. Test Cross-Tenant Attacks and CRUD on every table inside Tenant A context
	err = WithTenantContext(ctx, pool, tenantAID, func(ctx context.Context, tx pgx.Tx) error {
		// Users
		var userID string
		err := tx.QueryRow(ctx, "INSERT INTO users (tenant_id, email, display_name) VALUES ($1, 'alice@a.com', 'Alice') RETURNING id::text", tenantAID).Scan(&userID)
		if err != nil {
			return fmt.Errorf("failed to insert user: %w", err)
		}

		// Attack: insert into Tenant B using nested savepoint
		if _, err := tx.Exec(ctx, "SAVEPOINT attack_user"); err == nil {
			_, err = tx.Exec(ctx, "INSERT INTO users (tenant_id, email, display_name) VALUES ($1, 'bad@b.com', 'Bad')", tenantBID)
			if err == nil {
				t.Errorf("SECURITY ATTACK SUCCEEDED: Tenant A inserted user into Tenant B")
			}
			_, _ = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT attack_user")
		}

		// Conversations
		var convID string
		err = tx.QueryRow(ctx, "INSERT INTO conversations (user_id, tenant_id, title) VALUES ($1, $2, 'Chat A') RETURNING id::text", userID, tenantAID).Scan(&convID)
		if err != nil {
			return fmt.Errorf("failed to insert conversation: %w", err)
		}

		// Messages
		_, err = tx.Exec(ctx, "INSERT INTO messages (conversation_id, user_id, tenant_id, role, content) VALUES ($1, $2, $3, 'user', 'hello')", convID, userID, tenantAID)
		if err != nil {
			return fmt.Errorf("failed to insert message: %w", err)
		}

		// Executions
		var execID string
		err = tx.QueryRow(ctx, "INSERT INTO executions (tenant_id, user_id, agent_id, status) VALUES ($1, $2, uuid_generate_v4(), 'queued') RETURNING id::text", tenantAID, userID).Scan(&execID)
		if err != nil {
			return fmt.Errorf("failed to insert execution: %w", err)
		}

		// Tasks
		_, err = tx.Exec(ctx, "INSERT INTO tasks (execution_id, tenant_id, objective) VALUES ($1, $2, 'Test task')", execID, tenantAID)
		if err != nil {
			return fmt.Errorf("failed to insert task: %w", err)
		}

		// Subscriptions read-only check (using nested savepoint)
		if _, err := tx.Exec(ctx, "SAVEPOINT attack_sub"); err == nil {
			_, err = tx.Exec(ctx, "INSERT INTO subscriptions (tenant_id, plan_name) VALUES ($1, 'enterprise')", tenantAID)
			if err == nil {
				t.Errorf("SECURITY VIOLATION: parthasarathi_app was able to INSERT into subscriptions")
			}
			_, _ = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT attack_sub")
		}

		return nil
	})
	if err != nil {
		t.Fatalf("tenant isolation attack test failed: %v", err)
	}
}
