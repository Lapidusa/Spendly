//go:build integration

package integration_test

import (
	"context"
	a "github.com/Lapidusa/Spendly/gen/go/auth/v1"
	l "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"testing"
	"time"
)

// TestApplicationContracts exercises Auth validation and all seven Ledger stubs using the real binaries.
func TestApplicationContracts(t *testing.T) {
	connect := func(addr string) *grpc.ClientConn {
		conn, err := grpc.NewClient("passthrough:///"+addr, grpc.WithNoProxy(), grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	ac := connect("auth:50051")
	lc := connect("ledger:50052")
	auth := a.NewAuthServiceClient(ac)
	ledger := l.NewLedgerServiceClient(lc)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	check := func(name string, err error, code codes.Code, reason string) {
		t.Helper()
		st := status.Convert(err)
		if st.Code() == code {
			for _, d := range st.Details() {
				if info, ok := d.(*errdetails.ErrorInfo); ok && info.Domain == rpcfault.Domain && info.Reason == reason {
					return
				}
			}
		}
		t.Fatalf("%s: unexpected RPC status, got %s", name, st.Code())
	}
	_, err := auth.Register(ctx, &a.RegisterRequest{})
	check("Register", err, codes.InvalidArgument, "VALIDATION_ERROR")
	_, err = auth.Login(ctx, &a.LoginRequest{})
	check("Login", err, codes.InvalidArgument, "VALIDATION_ERROR")
	stub := func(name string, err error) { check(name, err, codes.Unimplemented, "NOT_IMPLEMENTED") }
	_, err = ledger.CreateTransaction(ctx, &l.CreateTransactionRequest{})
	stub("CreateTransaction", err)
	_, err = ledger.ListTransactions(ctx, &l.ListTransactionsRequest{})
	stub("ListTransactions", err)
	_, err = ledger.UpsertBudget(ctx, &l.UpsertBudgetRequest{})
	stub("UpsertBudget", err)
	_, err = ledger.ListBudgets(ctx, &l.ListBudgetsRequest{})
	stub("ListBudgets", err)
	_, err = ledger.GetSummary(ctx, &l.GetSummaryRequest{})
	stub("GetSummary", err)
	upload, err := ledger.ImportTransactions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = upload.CloseAndRecv()
	stub("ImportTransactions", err)
	download, err := ledger.ExportTransactions(ctx, &l.ExportTransactionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = download.Recv()
	stub("ExportTransactions", err)
	// A service registered in the wrong process would return the structured stub status.
	_, err = a.NewAuthServiceClient(lc).Login(ctx, &a.LoginRequest{})
	checkUnknown := func(err error) {
		st := status.Convert(err)
		if st.Code() != codes.Unimplemented || len(st.Details()) != 0 {
			t.Fatal("unexpected service registered")
		}
	}
	checkUnknown(err)
	_, err = l.NewLedgerServiceClient(ac).ListBudgets(ctx, &l.ListBudgetsRequest{})
	checkUnknown(err)
}
