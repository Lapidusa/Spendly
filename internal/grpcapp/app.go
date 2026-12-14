// Package grpcapp wires PostgreSQL readiness and the gRPC lifecycle of Auth and Ledger.
package grpcapp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"

	"github.com/Lapidusa/Spendly/internal/database"
	"github.com/Lapidusa/Spendly/internal/settings"
	"github.com/Lapidusa/Spendly/pkg/grpcutil"
	"github.com/Lapidusa/Spendly/pkg/logger"
)

type Schema struct {
	Register     func(grpc.ServiceRegistrar, *pgxpool.Pool, func() bool, *slog.Logger)
	MapError     func(error) error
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
	// A successful ping alone cannot prove that the application tables are usable.
	// Share the monitor's latest result with the application handlers. A
	// known outage must not tie up every request until its deadline.
	var ready atomic.Bool
	probe := func(ctx context.Context) error {
		_, err := pool.Exec(ctx, schema.ReadinessSQL)
		ready.Store(err == nil)
		return err
	}
	check, cancel := context.WithTimeout(ctx, dbConfig.ConnConfig.ConnectTimeout)
	err = probe(check)
	cancel()
	if err != nil {
		return fmt.Errorf("schema readiness: %w", err)
	}
	log.Info("database ready")
	unary, e1 := settings.Duration("GRPC_REQUEST_TIMEOUT", 3*time.Second)
	stream, e2 := settings.Duration("GRPC_STREAM_TIMEOUT", 2*time.Minute)
	interval, e3 := settings.Duration("GRPC_HEALTH_INTERVAL", 2*time.Second)
	probeTimeout, e4 := settings.Duration("GRPC_HEALTH_TIMEOUT", time.Second)
	if err := errors.Join(e1, e2, e3, e4); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	options := grpcutil.Options{
		Policy: grpcutil.Policy{UnaryTimeout: unary, StreamTimeout: stream, MapError: schema.MapError},
		Probe:  probe, Interval: interval, ProbeTimeout: probeTimeout,
	}
	if schema.Register != nil {
		options.Register = func(reg grpc.ServiceRegistrar) { schema.Register(reg, pool, ready.Load, log) }
	}
	return grpcutil.Serve(ctx, listener, cfg.ShutdownTimeout, log, options)
}
