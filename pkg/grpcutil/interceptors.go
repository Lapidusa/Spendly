package grpcutil

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
)

const MaxMessageBytes = 1 << 20

// MaxSummaryBytes caps only the decoded GetSummary response. The server
// still enforces MaxMessageBytes on every transmitted message.
const MaxSummaryBytes = 8 << 20

type Policy struct {
	UnaryTimeout, StreamTimeout time.Duration
	Log                         *slog.Logger
	MapError                    func(error) error
}

func (p Policy) finish(ctx context.Context, method string, start time.Time, err error) {
	code := codes.OK
	fields := []any{"request_id", rpcmeta.RequestID(ctx), "grpc_method", method, "duration", time.Since(start)}
	if err != nil {
		f := rpcfault.From(err)
		code = f.Code
		fields = append(fields, "error_code", f.Reason)
	}
	p.Log.InfoContext(ctx, "rpc", append(fields, "grpc_code", code.String())...)
}

func (p Policy) serverCall(ctx context.Context, method string, invoke func(context.Context) error) (err error) {
	start := time.Now()
	ctx, valid := rpcmeta.Incoming(ctx)
	defer func() {
		if recover() != nil {
			err = rpcfault.Named("INTERNAL_ERROR").Err()
		}
		if err != nil {
			if p.MapError != nil {
				err = p.MapError(err)
			}
			err = rpcfault.From(err).Err()
		}
		p.finish(ctx, method, start, err)
	}()
	if !valid {
		return rpcfault.Named("UNAUTHENTICATED").Err()
	}
	return invoke(ctx)
}

func (p Policy) UnaryServer(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
	ctx, cancel := context.WithTimeout(ctx, p.UnaryTimeout)
	defer cancel()
	err = p.serverCall(ctx, info.FullMethod, func(call context.Context) error {
		var callErr error
		resp, callErr = handler(call, req)
		return callErr
	})
	return resp, err
}

type serverStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s serverStream) Context() context.Context { return s.ctx }

func (p Policy) StreamServer(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	ctx := stream.Context()
	invoke := func(call context.Context) error { return handler(srv, serverStream{stream, call}) }
	deadline, hasDeadline := ctx.Deadline()
	if info.FullMethod == "/grpc.health.v1.Health/Watch" || (hasDeadline && time.Until(deadline) <= p.StreamTimeout) {
		return p.serverCall(ctx, info.FullMethod, invoke)
	}
	// A local timeout alone cannot interrupt grpc-go's blocking RecvMsg. Returning
	// the status closes the wire stream and wakes any pending transport operation.
	ctx, cancel := context.WithTimeout(ctx, p.StreamTimeout)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- p.serverCall(ctx, info.FullMethod, func(call context.Context) error {
			err := invoke(call)
			if call.Err() != nil {
				return call.Err()
			}
			return err
		})
	}()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return rpcfault.From(ctx.Err()).Err()
	}
}

func (p Policy) UnaryClient(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	ctx, cancel := context.WithTimeout(rpcmeta.Outgoing(ctx), p.UnaryTimeout)
	defer cancel()
	start := time.Now()
	err := invoke(ctx, method, req, reply, cc, opts...)
	p.finish(ctx, method, start, err)
	return err
}

func (p Policy) StreamClient(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	ctx, cancel := context.WithTimeout(rpcmeta.Outgoing(ctx), p.StreamTimeout)
	start := time.Now()
	var once sync.Once
	finish := func(err error) { once.Do(func() { p.finish(ctx, method, start, err); cancel() }) }
	stream, err := streamer(ctx, desc, cc, method, append(opts, grpc.OnFinish(finish))...)
	if err != nil {
		finish(err)
	}
	return stream, err
}
