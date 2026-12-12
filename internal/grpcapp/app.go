// Package grpcapp wires PostgreSQL readiness and the gRPC lifecycle of Auth and Ledger.
package grpcapp

import (
	"context"
	"fmt"
	"io/fs"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Lapidusa/Spendly/internal/database"
	"github.com/Lapidusa/Spendly/internal/settings"
	"github.com/Lapidusa/Spendly/pkg/grpcutil"
	"github.com/Lapidusa/Spendly/pkg/logger"
)

type Schema struct {
	Files        fs.FS
	ReadinessSQL string
}

func Run(ctx context.Context, service string, defaultPort int, args []string, schema Schema) error {
	cfg, err := settings.LoadRuntime()
	if err != nil {
		return err
	}
	port, err := settings.Port(strings.ToUpper(service)+"_GRPC_PORT", defaultPort)
	if err != nil {
		return err
	}
	if len(args) == 1 && args[0] == "healthcheck" {
		check, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if err := grpcutil.Check(check, net.JoinHostPort("127.0.0.1", strconv.Itoa(port))); err != nil {
			return err
		}
		fmt.Println("SERVING")
		return nil
	}
	migrate := len(args) > 0 && args[0] == "migrate"
	if len(args) != 0 && !migrate {
		return fmt.Errorf("usage: %s [healthcheck | migrate COMMAND]", service)
	}
	dbConfig, err := database.Config(service)
	if err != nil {
		return err
	}
	if migrate {
		return database.Migrate(ctx, dbConfig, schema.Files, args[1:])
	}
	log, err := logger.New(os.Stdout, service, cfg.Environment)
	if err != nil {
		return err
	}
	pool, err := database.Open(ctx, dbConfig)
	if err != nil {
		return err
	}
	defer pool.Close()
	check, cancel := context.WithTimeout(ctx, dbConfig.ConnConfig.ConnectTimeout)
	_, err = pool.Exec(check, schema.ReadinessSQL)
	cancel()
	if err != nil {
		return fmt.Errorf("schema readiness: %w", err)
	}
	log.Info("database ready")
	listener, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	return grpcutil.Serve(ctx, listener, cfg.ShutdownTimeout, log)
}
