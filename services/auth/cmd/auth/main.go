package main

import (
	"context"

	"github.com/Lapidusa/Spendly/internal/grpcapp"
	"github.com/Lapidusa/Spendly/internal/process"
	transportgrpc "github.com/Lapidusa/Spendly/services/auth/internal/transport/grpc"
	"github.com/Lapidusa/Spendly/services/auth/migrations"
)

func main() {
	process.Main(func(ctx context.Context, args []string) error {
		return grpcapp.Run(ctx, "auth", 50051, args, grpcapp.Schema{Register: transportgrpc.Register, MapError: transportgrpc.MapError, Files: migrations.Files(), ReadinessSQL: `SELECT id,email,password_hash,created_at,updated_at FROM public.users LIMIT 0`})
	})
}
