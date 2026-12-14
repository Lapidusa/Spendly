package grpcutil

import (
	"context"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"time"
)

type Options struct {
	Policy                 Policy
	Register               func(grpc.ServiceRegistrar)
	Probe                  func(context.Context) error
	Interval, ProbeTimeout time.Duration
}

func (o Options) monitor(ctx context.Context, h *health.Server, names []string) {
	ticker := time.NewTicker(o.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check, cancel := context.WithTimeout(ctx, o.ProbeTimeout)
			err := o.Probe(check)
			cancel()
			state := healthpb.HealthCheckResponse_SERVING
			if err != nil {
				state = healthpb.HealthCheckResponse_NOT_SERVING
			}
			for _, name := range names {
				h.SetServingStatus(name, state)
			}
		}
	}
}
