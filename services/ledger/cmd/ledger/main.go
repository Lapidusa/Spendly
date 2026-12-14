package main

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"

	"github.com/Lapidusa/Spendly/internal/grpcapp"
	"github.com/Lapidusa/Spendly/internal/process"
	"github.com/Lapidusa/Spendly/internal/settings"
	"github.com/Lapidusa/Spendly/services/ledger/internal/repository/postgres"
	"github.com/Lapidusa/Spendly/services/ledger/internal/repository/rediscache"
	transportgrpc "github.com/Lapidusa/Spendly/services/ledger/internal/transport/grpc"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
	"github.com/Lapidusa/Spendly/services/ledger/migrations"
)

func main() {
	process.Main(func(ctx context.Context, args []string) error {
		var cache usecase.SummaryCache
		var limits settings.CSV
		if len(args) == 0 {
			cfg, err := rediscache.LoadConfig()
			if err != nil {
				return err
			}
			limits, err = settings.LoadCSV()
			if err != nil {
				return err
			}
			if cfg.Enabled {
				client := rediscache.New(cfg)
				defer client.Close()
				cache = client
			}
		}
		return grpcapp.Run(ctx, "ledger", 50052, args, grpcapp.Schema{
			Register: func(reg grpc.ServiceRegistrar, pool *pgxpool.Pool, ready func() bool, log *slog.Logger) {
				ledger := usecase.New(postgres.NewUnitOfWork(pool))
				transportgrpc.Register(reg, ledger,
					usecase.NewReportService(postgres.NewReports(pool), postgres.NewVersions(pool), cache, log), usecase.NewCSV(ledger, postgres.NewTransactions(pool), limits), ready)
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
