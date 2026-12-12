package main

import (
	"context"

	"github.com/Lapidusa/Spendly/internal/grpcapp"
	"github.com/Lapidusa/Spendly/internal/process"
	"github.com/Lapidusa/Spendly/services/auth/migrations"
)

func main() {
	process.Main(func(ctx context.Context, args []string) error {
		return grpcapp.Run(ctx, "auth", 50051, args, grpcapp.Schema{Files: migrations.Files(), ReadinessSQL: `SELECT id,email,password_hash,created_at,updated_at FROM public.users LIMIT 0`})
	})
}
