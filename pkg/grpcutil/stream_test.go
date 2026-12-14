package grpcutil

import (
	"context"
	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"
)

type idleImport struct {
	pb.UnimplementedLedgerServiceServer
	entered, ended chan struct{}
}

func (i *idleImport) ImportTransactions(s grpc.ClientStreamingServer[pb.ImportTransactionsRequest, pb.ImportTransactionsResponse]) error {
	close(i.entered)
	defer close(i.ended)
	_, err := s.Recv()
	return err
}
func TestServerBoundsIdleStream(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &idleImport{entered: make(chan struct{}), ended: make(chan struct{})}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, time.Second, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{
			Policy: Policy{UnaryTimeout: time.Second, StreamTimeout: 100 * time.Millisecond}, Register: func(reg grpc.ServiceRegistrar) { pb.RegisterLedgerServiceServer(reg, f) },
		})
	}()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	conn, err := grpc.NewClient("passthrough:///"+ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// Raw client holds the sending side open and supplies a much later deadline.
	call, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	stream, err := pb.NewLedgerServiceClient(conn).ImportTransactions(call)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.entered:
	case <-call.Done():
		t.Fatal("handler did not start")
	}
	var reply pb.ImportTransactionsResponse
	if err := stream.RecvMsg(&reply); status.Code(err) != codes.DeadlineExceeded || call.Err() != nil {
		t.Fatal("server deadline", err)
	}
	select {
	case <-f.ended:
	case <-call.Done():
		t.Fatal("blocked handler survived stream closure")
	}
}
