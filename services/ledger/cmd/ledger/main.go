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
			Register: func(reg grpc.ServiceRegistrar, pool *pgxpool.Pool) {
				transportgrpc.Register(reg, usecase.New(postgres.NewUnitOfWork(pool)))
			},
			MapError: transportgrpc.MapError,
			Files:    migrations.Files(),
			ReadinessSQL: `SELECT c.normalized_name,b.limit_minor,t.payload_hash,v.version
 FROM public.categories c, public.budgets b, public.transactions t, public.report_versions v LIMIT 0`,
		})
	})
}
