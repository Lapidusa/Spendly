//go:build integration

package grpcapp

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

func TestMissingSchemaFailsStartup(t *testing.T) {
	for _, service := range []string{"auth", "ledger"} {
		t.Run(service, func(t *testing.T) {
			_ = testdb.Config(t, service, false)
			err := Run(testdb.Context(t), service, 50051, nil, Schema{ReadinessSQL: "SELECT id FROM public.absent_stage2_fixture LIMIT 0"})
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != "42P01" {
				t.Fatalf("expected missing-table startup failure: %v", err)
			}
		})
	}
}
