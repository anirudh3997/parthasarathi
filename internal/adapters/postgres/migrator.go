package postgres

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

func RunMigrations(ctx context.Context, adminConnURL string, appUserPassword string) error {
	if appUserPassword == "" {
		return fmt.Errorf("FATAL: appUserPassword (APP_DB_PASSWORD) is required")
	}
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
				CREATE ROLE parthasarathi_app LOGIN PASSWORD %s;
			END IF;
		END
		$$;
		ALTER ROLE parthasarathi_app PASSWORD %s;
	`, quoteLiteral(appUserPassword), quoteLiteral(appUserPassword))

	if _, err := db.ExecContext(ctx, setupRolesSQL); err != nil {
		return fmt.Errorf("failed to setup database roles: %w", err)
	}

	// Read embedded migration files
	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil || len(entries) == 0 {
		return fmt.Errorf("fatal: no migration files found embedded: %w", err)
	}

	if _, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
	`); err != nil {
		return fmt.Errorf("failed to create schema_migrations table: %w", err)
	}

	rows, err := db.QueryContext(ctx, "SELECT version FROM schema_migrations")
	if err != nil {
		return fmt.Errorf("failed to query applied migrations: %w", err)
	}
	defer rows.Close()

	applied := make(map[int]bool)
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return err
		}
		applied[v] = true
	}

	var versions []int
	fileMap := make(map[int]string)

	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		parts := strings.Split(name, "_")
		if len(parts) == 0 {
			continue
		}
		var ver int
		if _, err := fmt.Sscanf(parts[0], "%d", &ver); err != nil {
			continue
		}
		versions = append(versions, ver)
		fileMap[ver] = name
	}

	if len(versions) == 0 {
		return fmt.Errorf("fatal: no valid migration versions found in embedded files")
	}

	sort.Ints(versions)

	for _, ver := range versions {
		if applied[ver] {
			continue
		}

		fileName := "migrations/" + fileMap[ver]
		content, err := migrationFiles.ReadFile(fileName)
		if err != nil {
			return fmt.Errorf("failed to read embedded migration %s: %w", fileName, err)
		}

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("failed to begin transaction for migration %d: %w", ver, err)
		}

		if _, err := tx.ExecContext(ctx, string(content)); err != nil {
			tx.Rollback()
			return fmt.Errorf("failed to execute migration %d (%s): %w", ver, fileName, err)
		}

		if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations (version) VALUES ($1) ON CONFLICT (version) DO NOTHING", ver); err != nil {
			tx.Rollback()
			return fmt.Errorf("failed to record migration version %d: %w", ver, err)
		}

		if err := tx.Commit(); err != nil {
			return fmt.Errorf("failed to commit migration %d: %w", ver, err)
		}
	}

	// Run River migrations in 'river' schema
	pgxPool, err := pgxpool.New(ctx, adminConnURL)
	if err != nil {
		return fmt.Errorf("failed to create pgxpool for river migration: %w", err)
	}
	defer pgxPool.Close()

	riverDriver := riverpgxv5.New(pgxPool)
	riverMigrator, err := rivermigrate.New(riverDriver, &rivermigrate.Config{
		Schema: "river",
	})
	if err != nil {
		return fmt.Errorf("failed to initialize river migrator: %w", err)
	}

	if _, err := riverMigrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return fmt.Errorf("failed to execute river migrations: %w", err)
	}

	return nil
}

func quoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func VerifyNonSuperuser(ctx context.Context, db *sql.DB) error {
	var isSuper, isBypass bool
	err := db.QueryRowContext(ctx, "SELECT (current_user = 'postgres' OR (SELECT rolsuper FROM pg_roles WHERE rolname = current_user)), (SELECT rolbypassrls FROM pg_roles WHERE rolname = current_user)").Scan(&isSuper, &isBypass)
	if err != nil {
		return fmt.Errorf("failed to check current user privileges: %w", err)
	}

	if isSuper || isBypass {
		return fmt.Errorf("refusing startup: current_user is superuser (%v) or has BYPASSRLS (%v)", isSuper, isBypass)
	}

	return nil
}
