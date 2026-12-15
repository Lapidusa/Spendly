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

type caches struct {
	client    *rediscache.Cache
	summaries usecase.SummaryCache
	budgets   usecase.BudgetCache
}

func openCaches(args []string) (caches, error) {
	if len(args) != 0 {
		return caches{}, nil
	}
	cfg, err := rediscache.LoadConfig()
	if err != nil || !cfg.Enabled && !cfg.BudgetEnabled {
		return caches{}, err
	}
	c := caches{client: rediscache.New(cfg)}
	if cfg.Enabled {
		c.summaries = c.client
	}
	if cfg.BudgetEnabled {
		c.budgets = c.client
	}
	return c, nil
}

func main() {
	process.Main(func(ctx context.Context, args []string) error {
		c, err := openCaches(args)
		if err != nil {
			return err
		}
		if c.client != nil {
			defer c.client.Close()
		}
		var limits settings.CSV
		if len(args) == 0 {
			limits, err = settings.LoadCSV()
			if err != nil {
				return err
			}
		}
		return grpcapp.Run(ctx, "ledger", 50052, args, grpcapp.Schema{
			Register: func(reg grpc.ServiceRegistrar, pool *pgxpool.Pool, ready func() bool, log *slog.Logger) {
				if c.client != nil {
					c.client.Probe(ctx, log)
				}
				versions := postgres.NewVersions(pool)
				ledger := usecase.NewWithBudgetCache(postgres.NewUnitOfWork(pool), postgres.BudgetSnapshot{Pool: pool}, versions, c.budgets, log)
				transportgrpc.Register(reg, ledger,
					usecase.NewReportService(postgres.NewReports(pool), versions, c.summaries, log), usecase.NewCSV(ledger, postgres.NewTransactions(pool), limits), ready)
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
