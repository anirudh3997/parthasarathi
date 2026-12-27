package postgres

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestRunMigrationsAndRoleSync(t *testing.T) {
	adminURL := os.Getenv("DATABASE_URL")
	if adminURL == "" {
		adminURL = "postgres://postgres:postgrespassword@localhost:5432/parthasarathi?sslmode=disable"
	}

	ctx := context.Background()

	// 1. Run migrations first time
	err := RunMigrations(ctx, adminURL, "new_secure_password_1")
	if err != nil {
		t.Fatalf("First migration failed: %v", err)
	}

	// 2. Run migrations second time (idempotency test)
	err = RunMigrations(ctx, adminURL, "new_secure_password_1")
	if err != nil {
		t.Fatalf("Second migration (idempotency) failed: %v", err)
	}

	// 3. Test running migration with a changed password where parthasarathi_app already exists
	err = RunMigrations(ctx, adminURL, "new_secure_password_2")
	if err != nil {
		t.Fatalf("Migration with password update failed: %v", err)
	}

	// 4. Verify new password works by connecting as parthasarathi_app
	// Construct app connection URL
	// Replace user/password in adminURL or construct manually
	appURL := "postgres://parthasarathi_app:new_secure_password_2@localhost:5432/parthasarathi?sslmode=disable"
	dbApp, err := sql.Open("pgx", appURL)
	if err != nil {
		t.Fatalf("Failed to open app db connection: %v", err)
	}
	defer dbApp.Close()

	if err := dbApp.PingContext(ctx); err != nil {
		t.Fatalf("Failed to authenticate and ping as parthasarathi_app with updated password: %v", err)
	}
}
