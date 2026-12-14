package grpcutil

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

// Serve owns the listener. The empty service name reports health of the whole process.
func Serve(ctx context.Context, listener net.Listener, timeout time.Duration, log *slog.Logger, options ...Options) error {
	o := Options{Policy: Policy{UnaryTimeout: 3 * time.Second, StreamTimeout: 2 * time.Minute}}
	if len(options) > 0 {
		o = options[0]
	}
	o.Policy.Log = log
	server := grpc.NewServer(grpc.MaxRecvMsgSize(MaxMessageBytes), grpc.MaxSendMsgSize(MaxMessageBytes), grpc.UnaryInterceptor(o.Policy.UnaryServer), grpc.StreamInterceptor(o.Policy.StreamServer))
	if o.Register != nil {
		o.Register(server)
	}
	healthServer := health.NewServer()
	healthpb.RegisterHealthServer(server, healthServer)
	names := []string{""}
	for name := range server.GetServiceInfo() {
		if name != healthpb.Health_ServiceDesc.ServiceName {
			names = append(names, name)
		}
	}
	for _, name := range names {
		healthServer.SetServingStatus(name, healthpb.HealthCheckResponse_SERVING)
	}
	monitorCtx, stopMonitor := context.WithCancel(ctx)
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		if o.Probe != nil {
			o.monitor(monitorCtx, healthServer, names)
		}
	}()
	defer func() { stopMonitor(); <-monitorDone }()
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	log.Info("listening", "address", listener.Addr().String())
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	log.Info("stopping")
	stopMonitor()
	<-monitorDone
	healthServer.Shutdown()
	drained := make(chan struct{})
	go func() { server.GracefulStop(); close(drained) }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-drained:
	case <-timer.C:
		log.Warn("shutdown deadline reached")
		server.Stop()
		<-drained
	}
	err := <-done
	if err == grpc.ErrServerStopped {
		err = nil
	}
	log.Info("stopped")
	return err
}

func Check(ctx context.Context, address string) error {
	conn, err := grpc.NewClient("passthrough:///"+address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("health client: %w", err)
	}
	defer conn.Close()
	resp, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{}, grpc.WaitForReady(true))
	if err != nil {
		return fmt.Errorf("health check: %w", err)
	}
	if resp.Status != healthpb.HealthCheckResponse_SERVING {
		return fmt.Errorf("health status: %s", resp.Status)
	}
	return nil
}
