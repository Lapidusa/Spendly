package transportgrpc

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

type blockedWork struct{}

var errBlocked = errors.New("unexpected repository access")

func (blockedWork) Within(context.Context, func(usecase.Tx) error) error { return errBlocked }

func TestFinanceValidationBeforeWork(t *testing.T) {
	ready := false
	server := Server{ready: func() bool { return ready }, ledger: usecase.New(blockedWork{})}
	ctx := t.Context()
	check := func(err error, reason string) {
		t.Helper()
		if got := rpcfault.From(MapError(err)).Reason; got != reason {
			t.Fatalf("got %s, expected %s", got, reason)
		}
	}
	_, err := server.CreateTransaction(ctx, &pb.CreateTransactionRequest{})
	check(err, "UNAUTHENTICATED")
	_, err = server.ListTransactions(ctx, &pb.ListTransactionsRequest{})
	check(err, "UNAUTHENTICATED")
	_, err = server.ListBudgets(ctx, &pb.ListBudgetsRequest{})
	check(err, "UNAUTHENTICATED")
	_, err = server.UpsertBudget(ctx, &pb.UpsertBudgetRequest{})
	check(err, "UNAUTHENTICATED")
	ctx = rpcmeta.WithVerifiedUser(ctx, uuid.New())
	_, err = server.ListBudgets(ctx, &pb.ListBudgetsRequest{Month: "2026-12"})
	check(err, "SERVICE_UNAVAILABLE")
	ready = true
	invalid := ""
	badDate := "2027-02-29"
	zero := int32(0)
	for _, req := range []*pb.ListTransactionsRequest{{From: &badDate}, {To: &badDate}, {Limit: &zero}, {CategoryId: &invalid}, {Cursor: &invalid}} {
		_, err = server.ListTransactions(ctx, req)
		check(err, "VALIDATION_ERROR")
	}
	for _, req := range []*pb.CreateTransactionRequest{
		{}, {OccurredOn: "2026-01-01", Kind: 99},
		{OccurredOn: "2026-01-01", Kind: pb.TransactionKind_TRANSACTION_KIND_INCOME, IdempotencyKey: &invalid},
		{OccurredOn: "2026-01-01", Kind: pb.TransactionKind_TRANSACTION_KIND_EXPENSE, CategoryName: "Food"},
	} {
		_, err = server.CreateTransaction(ctx, req)
		check(err, "VALIDATION_ERROR")
	}
	_, err = server.ListBudgets(ctx, &pb.ListBudgetsRequest{})
	check(err, "VALIDATION_ERROR")
	_, err = server.UpsertBudget(ctx, &pb.UpsertBudgetRequest{Month: "2026-13"})
	check(err, "VALIDATION_ERROR")
	_, err = server.UpsertBudget(ctx, &pb.UpsertBudgetRequest{Month: "2026-12", LimitMinor: 0})
	check(err, "VALIDATION_ERROR")
	check(domain.ErrLimitBelowSpent, "LIMIT_BELOW_SPENT")
	check(domain.ErrInvalidTransaction, "VALIDATION_ERROR")
	f := rpcfault.From(MapError(&domain.BudgetExceeded{LimitMinor: 3, SpentMinor: 2, RemainingMinor: 1, RequestedMinor: 2}))
	if f.Reason != "BUDGET_EXCEEDED" || f.Budget.GetRemainingMinor() != 1 {
		t.Fatal("lost budget detail")
	}
}
