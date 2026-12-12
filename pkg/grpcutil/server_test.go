package grpcutil

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

func TestHealthAndShutdown(t *testing.T) {
	for _, holdStream := range []bool{false, true} {
		name := "idle"
		if holdStream {
			name = "active health watch"
		}
		t.Run(name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			done := make(chan error, 1)
			go func() { done <- Serve(ctx, ln, 100*time.Millisecond, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
			deadline, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if err := Check(deadline, ln.Addr().String()); err != nil {
				t.Fatal(err)
			}
			if holdStream {
				conn, err := grpc.NewClient("passthrough:///"+ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				stream, err := healthpb.NewHealthClient(conn).Watch(deadline, &healthpb.HealthCheckRequest{})
				if err != nil {
					t.Fatal(err)
				}
				first, err := stream.Recv()
				if err != nil || first.GetStatus() != healthpb.HealthCheckResponse_SERVING {
					t.Fatalf("watch: %v, %v", first, err)
				}
			}
			stop()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-deadline.Done():
				t.Fatal("shutdown timed out")
			}
		})
	}
}
