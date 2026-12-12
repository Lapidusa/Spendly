package main

import (
	"context"
	"github.com/Lapidusa/Spendly/internal/grpcapp"
	"github.com/Lapidusa/Spendly/internal/process"
)

func main() {
	process.Main(func(ctx context.Context, args []string) error {
		return grpcapp.Run(ctx, "auth", 50051, args)
	})
}
