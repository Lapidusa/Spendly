//go:build integration

package integration_test

import (
	"context"
	a "github.com/Lapidusa/Spendly/gen/go/auth/v1"
	l "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/google/uuid"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"testing"
	"time"
)

// TestApplicationContracts exercises Auth validation and Ledger authentication and the two remaining stubs using the real binaries.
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
	for _, ids := range [][]string{nil, {"invalid"}, {uuid.Nil.String()}, {uuid.NewString(), uuid.NewString()}} {
		callCtx := metadata.NewOutgoingContext(ctx, metadata.MD{"x-user-id": ids})
		_, err = ledger.CreateTransaction(callCtx, &l.CreateTransactionRequest{})
		check("CreateTransaction", err, codes.Unauthenticated, "UNAUTHENTICATED")
		_, err = ledger.ListTransactions(callCtx, &l.ListTransactionsRequest{})
		check("ListTransactions", err, codes.Unauthenticated, "UNAUTHENTICATED")
		_, err = ledger.UpsertBudget(callCtx, &l.UpsertBudgetRequest{})
		check("UpsertBudget", err, codes.Unauthenticated, "UNAUTHENTICATED")
		_, err = ledger.ListBudgets(callCtx, &l.ListBudgetsRequest{})
		check("ListBudgets", err, codes.Unauthenticated, "UNAUTHENTICATED")
		_, err = ledger.GetSummary(callCtx, &l.GetSummaryRequest{})
		check("GetSummary", err, codes.Unauthenticated, "UNAUTHENTICATED")
	}
	t.Log("5 Ledger RPCs reject missing, invalid, zero and duplicate identities with Unauthenticated")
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
