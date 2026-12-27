package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestPostgresRLSAndTenantIsolation(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = "postgres://postgres:postgrespassword@localhost:5432/parthasarathi?sslmode=disable"
	}

	ctx := context.Background()

	// Try pinging or opening admin db; skip if no local postgres running
	appPassword := "app_secure_password"
	err := RunMigrations(ctx, databaseURL, appPassword)
	if err != nil {
		t.Skipf("Skipping Postgres integration test (Postgres not running): %v", err)
		return
	}

	// 2. Connect as parthasarathi_app (non-superuser app role)
	appConnURL := "postgres://parthasarathi_app:" + appPassword + "@localhost:5432/parthasarathi?sslmode=disable"
	pool, err := NewPool(ctx, appConnURL)
	if err != nil {
		t.Fatalf("failed to connect as parthasarathi_app: %v", err)
	}
	defer pool.Close()

	// 3. Verify parthasarathi_app is NOT superuser and does NOT have BYPASSRLS
	var rolsuper, rolbypassrls bool
	err = pool.QueryRow(ctx, "SELECT rolsuper, rolbypassrls FROM pg_roles WHERE rolname = 'parthasarathi_app'").Scan(&rolsuper, &rolbypassrls)
	if err != nil {
		t.Fatalf("failed to verify app role attributes: %v", err)
	}
	if rolsuper || rolbypassrls {
		t.Fatalf("SECURITY VIOLATION: parthasarathi_app rolsuper=%v, rolbypassrls=%v", rolsuper, rolbypassrls)
	}

	// 4. Create two distinct tenants (Tenant A and Tenant B)
	var tenantAID, tenantBID string
	err = pool.QueryRow(ctx, "INSERT INTO tenants (name) VALUES ('Tenant A') RETURNING id").Scan(&tenantAID)
	if err != nil {
		t.Fatalf("failed to insert tenant A: %v", err)
	}
	err = pool.QueryRow(ctx, "INSERT INTO tenants (name) VALUES ('Tenant B') RETURNING id").Scan(&tenantBID)
	if err != nil {
		t.Fatalf("failed to insert tenant B: %v", err)
	}

	// 5. Test Tenant A context sees only Tenant A
	err = WithTenantContext(ctx, pool, tenantAID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT id FROM tenants")
		if err != nil {
			return err
		}
		defer rows.Close()

		count := 0
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			if id != tenantAID {
				t.Errorf("Tenant A isolation violated: saw tenant ID %s", id)
			}
			count++
		}
		if count != 1 {
			t.Errorf("Tenant A expected exactly 1 tenant visible, got %d", count)
		}
		return nil
	})
	if err != nil {
		t.Errorf("Tenant A context failed: %v", err)
	}

	// 6. Test connection reuse and RLS persistence across pooled connections
	for i := 0; i < 5; i++ {
		err = WithTenantContext(ctx, pool, tenantBID, func(ctx context.Context, tx pgx.Tx) error {
			var name string
			err := tx.QueryRow(ctx, "SELECT name FROM tenants WHERE id = $1", tenantAID).Scan(&name)
			if err == nil {
				t.Fatalf("Cross-tenant attack succeeded on iteration %d: Tenant B read Tenant A data!", i)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("pool reuse test error: %v", err)
		}
	}
}
