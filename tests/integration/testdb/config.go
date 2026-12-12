//go:build integration

// Package testdb configures connections exclusively to disposable integration databases.
package testdb

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Lapidusa/Spendly/internal/database"
)

func Context(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}
func Config(t *testing.T, service string, admin bool) *pgxpool.Config {
	t.Helper()
	if os.Getenv("APP_ENV") != "test" || os.Getenv("POSTGRES_HOST") != "postgres" || (service != "auth" && service != "ledger") {
		t.Fatal("requires the isolated integration runner")
	}
	user, key := "test_"+service, "SPENDLY_TEST_"+strings.ToUpper(service)
	if admin {
		user, key = "integration_admin", "SPENDLY_TEST_ADMIN"
	}
	t.Setenv("DB_NAME", "spendly_"+service+"_test")
	t.Setenv("DB_USER", user)
	t.Setenv("DB_PASSWORD", os.Getenv(key))
	cfg, err := database.Config("integration")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}
func Pool(t *testing.T, service string, admin bool) *pgxpool.Pool {
	t.Helper()
	pool, err := database.Open(Context(t), Config(t, service, admin))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
