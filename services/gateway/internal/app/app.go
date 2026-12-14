package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/Lapidusa/Spendly/internal/accessjwt"
	"github.com/Lapidusa/Spendly/pkg/logger"
	"github.com/Lapidusa/Spendly/services/gateway/internal/client"
	"github.com/Lapidusa/Spendly/services/gateway/internal/config"
	"github.com/Lapidusa/Spendly/services/gateway/internal/router"
)

func Run(ctx context.Context, args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	port := strconv.Itoa(cfg.Port)
	if len(args) == 1 && args[0] == "healthcheck" {
		return probe(ctx, port)
	}
	diagnose := len(args) == 1 && args[0] == "check-rpc"
	if len(args) != 0 && !diagnose {
		return fmt.Errorf("usage: gateway [healthcheck | check-rpc]")
	}
	log, err := logger.New(os.Stdout, "gateway", cfg.Environment)
	if err != nil {
		return err
	}
	clients, err := client.New(cfg, log)
	if err != nil {
		return err
	}
	defer clients.Close()
	if diagnose {
		return clients.CheckContracts(ctx)
	}
	verifier, err := accessjwt.LoadVerifier(time.Now)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: router.NewWithCSV(log, clients.Ready, clients.Auth, clients.Ledger, verifier, cfg.CSVMaxBytes, cfg.StreamTimeout), ReadTimeout: cfg.ReadTimeout,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout, WriteTimeout: cfg.WriteTimeout, IdleTimeout: cfg.IdleTimeout}
	listener, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	return serve(ctx, server, listener, cfg.ShutdownTimeout, log)
}

func serve(ctx context.Context, server *http.Server, listener net.Listener, timeout time.Duration, log *slog.Logger) error {
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	log.Info("listening", "address", listener.Addr().String())
	select {
	case err := <-done:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	log.Info("stopping")
	shutdown, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		return errors.Join(fmt.Errorf("shutdown: %w", err), server.Close())
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Info("stopped")
	return nil
}

func probe(ctx context.Context, port string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/ready", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("readiness returned %d", resp.StatusCode)
	}
	return nil
}
