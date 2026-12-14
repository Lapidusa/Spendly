package main

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"

	"github.com/Lapidusa/Spendly/internal/accessjwt"
	"github.com/Lapidusa/Spendly/internal/grpcapp"
	"github.com/Lapidusa/Spendly/internal/process"
	"github.com/Lapidusa/Spendly/services/auth/internal/password"
	"github.com/Lapidusa/Spendly/services/auth/internal/repository/postgres"
	transportgrpc "github.com/Lapidusa/Spendly/services/auth/internal/transport/grpc"
	"github.com/Lapidusa/Spendly/services/auth/internal/usecase"
	"github.com/Lapidusa/Spendly/services/auth/migrations"
)

func main() { process.Main(run) }

func run(ctx context.Context, args []string) error {
	schema := grpcapp.Schema{
		MapError:     transportgrpc.MapError,
		Files:        migrations.Files(),
		ReadinessSQL: "SELECT id,email,password_hash,created_at,updated_at FROM public.users LIMIT 0",
	}
	// Migration and health commands do not need signing credentials or bcrypt.
	if len(args) == 0 {
		signer, err := accessjwt.LoadSigner()
		if err != nil {
			return err
		}
		passwords, err := password.Load()
		if err != nil {
			return err
		}
		schema.Register = func(reg grpc.ServiceRegistrar, db *pgxpool.Pool, ready func() bool, _ *slog.Logger) {
			transportgrpc.Bind(reg, usecase.New(postgres.NewUsers(db), passwords, signer), ready)
		}
	}
	return grpcapp.Run(ctx, "auth", 50051, args, schema)
}
