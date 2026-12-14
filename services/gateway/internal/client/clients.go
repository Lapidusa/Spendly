package client

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	authv1 "github.com/Lapidusa/Spendly/gen/go/auth/v1"
	ledgerv1 "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/pkg/grpcutil"
	"github.com/Lapidusa/Spendly/services/gateway/internal/config"
	"golang.org/x/sync/errgroup"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding/gzip"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
)

type Clients struct {
	Auth                 authv1.AuthServiceClient
	Ledger               ledgerv1.LedgerServiceClient
	authConn, ledgerConn *grpc.ClientConn
}

func New(cfg config.Config, log *slog.Logger) (*Clients, error) {
	p := grpcutil.Policy{Log: log, UnaryTimeout: cfg.RequestTimeout, StreamTimeout: cfg.StreamTimeout}
	dial := func(address string) (*grpc.ClientConn, error) {
		return grpc.NewClient("passthrough:///"+address, grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithNoProxy(), grpc.WithDisableServiceConfig(), grpc.WithDisableRetry(), grpc.WithUnaryInterceptor(p.UnaryClient), grpc.WithStreamInterceptor(p.StreamClient),
			grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(grpcutil.MaxMessageBytes), grpc.MaxCallSendMsgSize(grpcutil.MaxMessageBytes)))
	}
	a, err := dial(cfg.AuthAddr)
	if err != nil {
		return nil, err
	}
	l, err := dial(cfg.LedgerAddr)
	if err != nil {
		a.Close()
		return nil, err
	}
	return &Clients{authv1.NewAuthServiceClient(a), ledgerClient{ledgerv1.NewLedgerServiceClient(l), cfg.RequestTimeout}, a, l}, nil
}

// Keep an entire report on one RPC and one database snapshot. Only this
// method accepts a larger decoded response. The compressed wire limit stays 1 MiB.
func (c ledgerClient) GetSummary(ctx context.Context, req *ledgerv1.GetSummaryRequest, opts ...grpc.CallOption) (*ledgerv1.GetSummaryResponse, error) {
	opts = append(opts, grpc.UseCompressor(gzip.Name), grpc.MaxCallRecvMsgSize(grpcutil.MaxSummaryBytes))
	return c.LedgerServiceClient.GetSummary(ctx, req, opts...)
}

func (c *Clients) Close() error { return errors.Join(c.authConn.Close(), c.ledgerConn.Close()) }

func (c *Clients) Ready(ctx context.Context) error {
	group, check := errgroup.WithContext(ctx)
	probe := func(conn *grpc.ClientConn, service string) error {
		result, err := healthpb.NewHealthClient(conn).Check(check, &healthpb.HealthCheckRequest{Service: service})
		if err != nil || result.GetStatus() != healthpb.HealthCheckResponse_SERVING {
			return rpcfault.Named("SERVICE_UNAVAILABLE").Err()
		}
		return nil
	}
	group.Go(func() error { return probe(c.authConn, authv1.AuthService_ServiceDesc.ServiceName) })
	group.Go(func() error { return probe(c.ledgerConn, ledgerv1.LedgerService_ServiceDesc.ServiceName) })
	return group.Wait()
}

// CheckContracts uses invalid Auth inputs so a health probe never creates an account.
func (c *Clients) CheckContracts(ctx context.Context) error {
	if err := c.Ready(ctx); err != nil {
		return err
	}
	_, err := c.Auth.Register(ctx, &authv1.RegisterRequest{})
	if !matches(err, codes.InvalidArgument, "VALIDATION_ERROR") {
		return fmt.Errorf("unexpected Register result: %s", status.Code(err))
	}
	_, err = c.Auth.Login(ctx, &authv1.LoginRequest{})
	if !matches(err, codes.InvalidArgument, "VALIDATION_ERROR") {
		return fmt.Errorf("unexpected Login result: %s", status.Code(err))
	}
	_, err = c.Ledger.CreateTransaction(ctx, &ledgerv1.CreateTransactionRequest{})
	if !matches(err, codes.Unauthenticated, "UNAUTHENTICATED") {
		return fmt.Errorf("unexpected CreateTransaction result: %s", status.Code(err))
	}
	_, err = c.Ledger.ListTransactions(ctx, &ledgerv1.ListTransactionsRequest{})
	if !matches(err, codes.Unauthenticated, "UNAUTHENTICATED") {
		return fmt.Errorf("unexpected ListTransactions result: %s", status.Code(err))
	}
	_, err = c.Ledger.UpsertBudget(ctx, &ledgerv1.UpsertBudgetRequest{})
	if !matches(err, codes.Unauthenticated, "UNAUTHENTICATED") {
		return fmt.Errorf("unexpected UpsertBudget result: %s", status.Code(err))
	}
	_, err = c.Ledger.ListBudgets(ctx, &ledgerv1.ListBudgetsRequest{})
	if !matches(err, codes.Unauthenticated, "UNAUTHENTICATED") {
		return fmt.Errorf("unexpected ListBudgets result: %s", status.Code(err))
	}
	_, err = c.Ledger.GetSummary(ctx, &ledgerv1.GetSummaryRequest{})
	if !matches(err, codes.Unauthenticated, "UNAUTHENTICATED") {
		return fmt.Errorf("unexpected GetSummary result: %s", status.Code(err))
	}
	upload, err := c.Ledger.ImportTransactions(ctx)
	if err == nil {
		_, err = upload.CloseAndRecv()
	}
	if !matches(err, codes.Unauthenticated, "UNAUTHENTICATED") {
		return fmt.Errorf("unexpected ImportTransactions result: %s", status.Code(err))
	}
	download, err := c.Ledger.ExportTransactions(ctx, &ledgerv1.ExportTransactionsRequest{})
	if err == nil {
		_, err = download.Recv()
	}
	if !matches(err, codes.Unauthenticated, "UNAUTHENTICATED") {
		return fmt.Errorf("unexpected ExportTransactions result: %s", status.Code(err))
	}
	return nil
}

func matches(err error, code codes.Code, reason string) bool {
	st := status.Convert(err)
	if st.Code() != code {
		return false
	}
	for _, d := range st.Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok && info.Domain == rpcfault.Domain && info.Reason == reason {
			return true
		}
	}
	return false
}
