//go:build integration

package integration_test

import (
	"context"
	"io/fs"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Lapidusa/Spendly/internal/database"
	auth "github.com/Lapidusa/Spendly/services/auth/migrations"
	ledger "github.com/Lapidusa/Spendly/services/ledger/migrations"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

func TestMigrationCycle(t *testing.T) {
	for _, tc := range []struct {
		name            string
		files           fs.FS
		tables, version int
		indexes         []string
	}{
		{"auth", auth.Files(), 1, 1, []string{"users_pkey", "users_email_unique"}},
		{"ledger", ledger.Files(), 4, 4, []string{"categories_owner_name", "categories_owner_id", "budgets_owner_category_month", "budgets_owner_month", "transactions_owner_key", "transactions_owner_date", "transactions_owner_category_date", "report_versions_pkey"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testdb.Context(t)
			cfg := testdb.Config(t, tc.name, true)
			cfg.MaxConns = 1
			pool, err := database.Open(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			assertCount(t, ctx, pool, "SELECT count(*) FROM pg_tables WHERE schemaname='public'", 0)
			done := make(chan error, 2)
			for range 2 {
				go func() { done <- database.Migrate(ctx, cfg, tc.files, []string{"up"}) }()
			}
			for range 2 {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			run := func(args ...string) {
				t.Helper()
				if err := database.Migrate(ctx, cfg, tc.files, args); err != nil {
					t.Fatal(err)
				}
			}
			run("up")
			run("status")
			assertCount(t, ctx, pool, "SELECT max(version_id) FROM spendly_meta.goose_db_version", tc.version)
			assertCount(t, ctx, pool, "SELECT count(*) FROM pg_tables WHERE schemaname='public'", tc.tables)
			for _, index := range tc.indexes {
				var exists bool
				if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", "public."+index).Scan(&exists); err != nil || !exists {
					t.Fatalf("index %s: %v", index, err)
				}
			}
			for remaining := tc.tables - 1; remaining >= 0; remaining-- {
				run("down")
				assertCount(t, ctx, pool, "SELECT count(*) FROM pg_tables WHERE schemaname='public'", remaining)
			}
			run("up-to", "1")
			run("up")
			assertCount(t, ctx, pool, "SELECT count(*) FROM pg_tables WHERE schemaname='public'", tc.tables)
			runtime := testdb.Pool(t, tc.name, false)
			var usage bool
			if err := runtime.QueryRow(ctx, "SELECT has_schema_privilege(current_user,'spendly_meta','USAGE')").Scan(&usage); err != nil || usage {
				t.Fatalf("runtime access to migration history: %t %v", usage, err)
			}
		})
	}
}
func assertCount(t *testing.T, ctx context.Context, pool *pgxpool.Pool, sql string, want int) {
	t.Helper()
	var n int
	if err := pool.QueryRow(ctx, sql).Scan(&n); err != nil || n != want {
		t.Fatalf("count=%d, want %d, err=%v", n, want, err)
	}
}
