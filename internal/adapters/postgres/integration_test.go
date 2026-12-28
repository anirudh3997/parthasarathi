package postgres

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type tenant struct{ id, user, conv, exec string }

var inserts = []struct {
	table string
	sql   string
	args  func(tenant) []any
}{
	{"tenants", `INSERT INTO tenants (id, name) VALUES ($1, 't')`, func(t tenant) []any { return []any{t.id} }},
	{"users", `INSERT INTO users (id, tenant_id) VALUES ($1, $2)`, func(t tenant) []any { return []any{t.user, t.id} }},
	{"identities", `INSERT INTO identities (user_id, tenant_id, provider, provider_user_id) VALUES ($1, $2, 'telegram', $3)`, func(t tenant) []any { return []any{t.user, t.id, t.user} }},
	{"connections", `INSERT INTO connections (user_id, tenant_id, provider, credentials_enc) VALUES ($1, $2, 'p', 'x')`, func(t tenant) []any { return []any{t.user, t.id} }},
	{"conversations", `INSERT INTO conversations (id, user_id, tenant_id) VALUES ($1, $2, $3)`, func(t tenant) []any { return []any{t.conv, t.user, t.id} }},
	{"messages", `INSERT INTO messages (conversation_id, user_id, tenant_id, role, content) VALUES ($1, $2, $3, 'user', 'hi')`, func(t tenant) []any { return []any{t.conv, t.user, t.id} }},
	{"inbound_updates", `INSERT INTO inbound_updates (tenant_id, source, update_id, payload) VALUES ($1, 'telegram', $2, '{}')`, func(t tenant) []any { return []any{t.id, t.conv} }},
	{"inbound_updates_dedup", `INSERT INTO inbound_updates_dedup (tenant_id, source, bot_id, update_id) VALUES ($1, 'telegram', '123', $2)`, func(t tenant) []any { return []any{t.id, t.conv} }},
	{"usage_ledger", `INSERT INTO usage_ledger (tenant_id, user_id, provider, model) VALUES ($1, $2, 'p', 'm')`, func(t tenant) []any { return []any{t.id, t.user} }},
	{"audit_log", `INSERT INTO audit_log (tenant_id, user_id, action) VALUES ($1, $2, 'a')`, func(t tenant) []any { return []any{t.id, t.user} }},
	{"executions", `INSERT INTO executions (id, tenant_id, user_id, agent_id) VALUES ($1, $2, $3, gen_random_uuid())`, func(t tenant) []any { return []any{t.exec, t.id, t.user} }},
	{"tasks", `INSERT INTO tasks (execution_id, tenant_id, objective) VALUES ($1, $2, 'o')`, func(t tenant) []any { return []any{t.exec, t.id} }},
	{"skills", `INSERT INTO skills (tenant_id, name, description, content) VALUES ($1, 'n', 'd', 'c')`, func(t tenant) []any { return []any{t.id} }},
	{"subscriptions", `INSERT INTO subscriptions (tenant_id) VALUES ($1)`, func(t tenant) []any { return []any{t.id} }},
	{"outbound_deliveries", `INSERT INTO outbound_deliveries (tenant_id, inbound_message_id, chat_id, payload) VALUES ($1, gen_random_uuid(), '123', 'hello')`, func(t tenant) []any { return []any{t.id} }},
	{"execution_events", `INSERT INTO execution_events (execution_id, tenant_id, event_type) VALUES ($1, $2, 'started')`, func(t tenant) []any { return []any{t.exec, t.id} }},
	{"tool_invocations", `INSERT INTO tool_invocations (execution_id, tenant_id, tool_name) VALUES ($1, $2, 'calculator')`, func(t tenant) []any { return []any{t.exec, t.id} }},
}

func TestTenantIsolationOnPostgres(t *testing.T) {
	ctx := context.Background()
	adminURL := os.Getenv("TEST_DATABASE_URL")
	if adminURL == "" {
		adminURL = "postgres://postgres:postgrespassword@localhost:5432/parthasarathi?sslmode=disable"
	}
	password := os.Getenv("APP_DB_PASSWORD")
	if password == "" {
		password = "app_secure_password"
	}
	for range 2 {
		if err := RunMigrations(ctx, adminURL, password); err != nil {
			t.Fatalf("migrate: %v", err)
		}
	}

	admin, err := NewPool(ctx, adminURL)
	must(t, err)
	defer admin.Close()

	cfg, err := pgxpool.ParseConfig(adminURL)
	must(t, err)
	cfg.ConnConfig.User, cfg.ConnConfig.Password = "parthasarathi_app", password
	cfg.MaxConns = 1
	app, err := pgxpool.NewWithConfig(ctx, cfg)
	must(t, err)
	defer app.Close()

	newID := func() (id string) {
		must(t, admin.QueryRow(ctx, "SELECT gen_random_uuid()::text").Scan(&id))
		return id
	}
	a := tenant{newID(), newID(), newID(), newID()}
	b := tenant{newID(), newID(), newID(), newID()}

	rows, err := admin.Query(ctx, "SELECT tablename::text FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'schema_migrations'")
	must(t, err)
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	must(t, err)
	for _, name := range tables {
		covered := slices.ContainsFunc(inserts, func(i struct {
			table string
			sql   string
			args  func(tenant) []any
		}) bool {
			return i.table == name
		})
		if !covered {
			t.Errorf("table %s has no isolation test", name)
		}
	}

	for _, who := range []tenant{a, b} {
		must(t, WithTenantContext(ctx, app, who.id, func(ctx context.Context, tx pgx.Tx) error {
			for _, i := range inserts {
				if i.table == "subscriptions" {
					continue
				}
				if _, err := tx.Exec(ctx, i.sql, i.args(who)...); err != nil {
					t.Fatalf("seed %s: %v", i.table, err)
				}
			}
			return nil
		}))
		_, err := admin.Exec(ctx, "INSERT INTO subscriptions (tenant_id) VALUES ($1)", who.id)
		must(t, err)
	}
	var globalSkill string
	must(t, admin.QueryRow(ctx, "INSERT INTO skills (name, description, content) VALUES ('g', 'd', 'curated') RETURNING id::text").Scan(&globalSkill))
	defer admin.Exec(ctx, "DELETE FROM skills WHERE id = $1", globalSkill)

	must(t, WithTenantContext(ctx, app, a.id, func(ctx context.Context, tx pgx.Tx) error {
		blocked := func(label, sql string, args ...any) {
			sp, err := tx.Begin(ctx)
			must(t, err)
			defer sp.Rollback(ctx)
			tag, err := sp.Exec(ctx, sql, args...)
			var pgErr *pgconn.PgError
			switch {
			case err == nil && tag.RowsAffected() == 0:
			case errors.As(err, &pgErr) && pgErr.Code == "42501":
			default:
				t.Errorf("%s not blocked: rows=%d err=%v", label, tag.RowsAffected(), err)
			}
		}
		for _, i := range inserts {
			col := "tenant_id"
			if i.table == "tenants" {
				col = "id"
			}
			var own, other int
			must(t, tx.QueryRow(ctx, "SELECT count(*) FILTER (WHERE "+col+" = $1), count(*) FILTER (WHERE "+col+" = $2) FROM "+i.table, a.id, b.id).Scan(&own, &other))
			if own == 0 || other != 0 {
				t.Errorf("%s: tenant A sees %d own and %d of tenant B", i.table, own, other)
			}
			blocked(i.table+" update", "UPDATE "+i.table+" SET "+col+" = "+col+" WHERE "+col+" = $1", b.id)
			blocked(i.table+" delete", "DELETE FROM "+i.table+" WHERE "+col+" = $1", b.id)
			victim := b
			if i.table == "tenants" {
				victim.id = newID()
			}
			blocked(i.table+" insert", i.sql, i.args(victim)...)
		}
		blocked("global skill update", "UPDATE skills SET content = 'x' WHERE id = $1", globalSkill)
		blocked("global skill delete", "DELETE FROM skills WHERE id = $1", globalSkill)
		blocked("global skill insert", "INSERT INTO skills (name, description, content) VALUES ('n', 'd', 'c')")
		blocked("own audit update", "UPDATE audit_log SET action = 'x'")
		blocked("own audit delete", "DELETE FROM audit_log")
		blocked("own subscription update", "UPDATE subscriptions SET monthly_token_allowance = 999999999")
		blocked("migration history", "DELETE FROM schema_migrations")
		return nil
	}))

	var visible int
	must(t, app.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&visible))
	if visible != 0 {
		t.Errorf("tenant context leaked to the next use of the connection: %d users", visible)
	}
	var found string
	must(t, app.QueryRow(ctx, "SELECT tenant_id::text FROM lookup_identity_tenant('telegram', $1)", b.user).Scan(&found))
	if found != b.id {
		t.Errorf("identity lookup returned %s", found)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
