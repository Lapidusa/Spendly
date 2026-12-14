package main

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"

	"github.com/Lapidusa/Spendly/internal/grpcapp"
	"github.com/Lapidusa/Spendly/internal/process"
	"github.com/Lapidusa/Spendly/services/ledger/internal/repository/postgres"
	transportgrpc "github.com/Lapidusa/Spendly/services/ledger/internal/transport/grpc"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
	"github.com/Lapidusa/Spendly/services/ledger/migrations"
)

func main() {
	process.Main(func(ctx context.Context, args []string) error {
		return grpcapp.Run(ctx, "ledger", 50052, args, grpcapp.Schema{
			Register: func(reg grpc.ServiceRegistrar, pool *pgxpool.Pool, ready func() bool) {
				transportgrpc.Register(reg, usecase.New(postgres.NewUnitOfWork(pool)), ready)
			},
			MapError: transportgrpc.MapError,
			Files:    migrations.Files(),
			ReadinessSQL: `SELECT
 c.id, c.user_id, c.name, c.normalized_name, c.created_at, c.updated_at,
 b.id, b.user_id, b.category_id, b.month, b.limit_minor, b.created_at, b.updated_at,
 t.id, t.user_id, t.category_id, t.kind, t.amount_minor, t.transaction_date,
 t.description, t.idempotency_key, t.payload_hash, t.created_at,
 v.user_id, v.version, v.updated_at
 FROM public.categories c, public.budgets b, public.transactions t, public.report_versions v LIMIT 0`,
		})
	})
}
