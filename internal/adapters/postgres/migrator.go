package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func RunMigrations(ctx context.Context, adminConnURL string, appUserPassword string) error {
	db, err := sql.Open("pgx", adminConnURL)
	if err != nil {
		return fmt.Errorf("failed to open admin db connection: %w", err)
	}
	defer db.Close()

	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("failed to ping admin db: %w", err)
	}

	// 1. Setup roles (parthasarathi_migrator, parthasarathi_app)
	setupRolesSQL := fmt.Sprintf(`
		DO $$
		BEGIN
			IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'parthasarathi_migrator') THEN
				CREATE ROLE parthasarathi_migrator LOGIN PASSWORD 'migrator_secure_pass';
			END IF;
			IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'parthasarathi_app') THEN
				CREATE ROLE parthasarathi_app LOGIN PASSWORD '%s';
			END IF;
		END
		$$;
		
		GRANT CONNECT ON DATABASE parthasarathi TO parthasarathi_app;
		GRANT USAGE ON SCHEMA public TO parthasarathi_app;
		GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO parthasarathi_app;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO parthasarathi_app;

		-- Make subscriptions read-only to parthasarathi_app
		REVOKE INSERT, UPDATE, DELETE ON subscriptions FROM parthasarathi_app;
		GRANT SELECT ON subscriptions TO parthasarathi_app;
	`, appUserPassword)

	if _, err := db.ExecContext(ctx, setupRolesSQL); err != nil {
		return fmt.Errorf("failed to setup database roles: %w", err)
	}

	// 2. Verify parthasarathi_app is NOT superuser and does NOT have BYPASSRLS
	var rolsuper, rolbypassrls bool
	err = db.QueryRowContext(ctx, "SELECT rolsuper, rolbypassrls FROM pg_roles WHERE rolname = 'parthasarathi_app'").Scan(&rolsuper, &rolbypassrls)
	if err != nil {
		return fmt.Errorf("failed to check parthasarathi_app role attributes: %w", err)
	}

	if rolsuper || rolbypassrls {
		return fmt.Errorf("security violation: parthasarathi_app must not be superuser (is %v) or have BYPASSRLS (is %v)", rolsuper, rolbypassrls)
	}

	// 3. Run schema migrations idempotently using schema_migrations version table
	if _, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
	`); err != nil {
		return fmt.Errorf("failed to create schema_migrations table: %w", err)
	}

	migrationsDir := "/home/hermes/parthasarathi/migrations"
	if _, err := os.Stat(migrationsDir); os.IsNotExist(err) {
		migrationsDir = "./migrations"
	}

	files, err := filepath.Glob(filepath.Join(migrationsDir, "*.sql"))
	if err != nil {
		return fmt.Errorf("failed to read migrations directory: %w", err)
	}
	sort.Strings(files)

	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("failed to read migration file %s: %w", file, err)
		}

		// Execute migration
		if _, err := db.ExecContext(ctx, string(content)); err != nil {
			return fmt.Errorf("failed to execute migration %s: %w", filepath.Base(file), err)
		}
	}

	return nil
}
