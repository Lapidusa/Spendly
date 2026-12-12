// Package grpcapp wires the common health-only lifecycle of Auth and Ledger.
package grpcapp

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Lapidusa/Spendly/internal/settings"
	"github.com/Lapidusa/Spendly/pkg/grpcutil"
	"github.com/Lapidusa/Spendly/pkg/logger"
)

func Run(ctx context.Context, service string, defaultPort int, args []string) error {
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
	if len(args) != 0 {
		return fmt.Errorf("usage: %s [healthcheck]", service)
	}
	log, err := logger.New(os.Stdout, service, cfg.Environment)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	return grpcutil.Serve(ctx, listener, cfg.ShutdownTimeout, log)
}
