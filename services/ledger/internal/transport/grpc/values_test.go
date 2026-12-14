package transportgrpc

import (
	"fmt"
	"math"
	"testing"
	"time"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
)

func TestTransactionRoundTrip(t *testing.T) {
	day := time.Date(2024, 2, 29, 23, 0, 0, 0, time.FixedZone("west", -9*3600))
	tx := domain.Transaction{ID: uuid.New(), CategoryID: uuid.New(), AmountMinor: math.MaxInt64, Kind: "expense", Description: proto.String(""), Date: day, CreatedAt: day}
	msg, err := TransactionMessage(tx, "Транспорт")
	if err != nil {
		t.Fatal(err)
	}
	wire, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	var got pb.Transaction
	if err := proto.Unmarshal(wire, &got); err != nil {
		t.Fatal(err)
	}
	if got.OccurredOn != "2024-02-29" || got.Description == nil || got.Id != tx.ID.String() || got.CategoryId != tx.CategoryID.String() || got.AmountMinor != math.MaxInt64 || !got.CreatedAt.AsTime().Equal(day) || got.CreatedAt.AsTime().Location() != time.UTC {
		t.Fatal("wire conversion")
	}
	if kind, err := DomainKind(got.Kind); err != nil || kind != "expense" {
		t.Fatal(kind, err)
	}
	for _, kind := range []pb.TransactionKind{0, 99} {
		if _, err := DomainKind(kind); rpcfault.From(err).Reason != "VALIDATION_ERROR" {
			t.Fatal(kind, err)
		}
	}
	if _, err := CalendarDay("2023-02-29"); err == nil {
		t.Fatal("invalid leap day")
	}
	if d, err := CalendarDay(got.OccurredOn); err != nil || d.Day() != 29 {
		t.Fatal(d, err)
	}
	if d, err := CalendarMonth("2024-02"); err != nil || d.Day() != 1 || d.Month() != 2 {
		t.Fatal(d, err)
	}
	if _, err := CalendarMonth("2024-13"); err == nil {
		t.Fatal("invalid month")
	}
}
func TestPresenceOnWire(t *testing.T) {
	for _, msg := range []proto.Message{
		&pb.ListTransactionsResponse{}, &pb.ListTransactionsRequest{Limit: proto.Int32(0)}, &pb.ListTransactionsRequest{},
		&pb.GetSummaryResponse{}, &pb.GetSummaryResponse{Budget: &pb.BudgetUsage{BudgetMinor: 100, RemainingMinor: 0}, Categories: []*pb.CategorySummary{{Months: []*pb.MonthSummary{{Budget: nil}, {Budget: &pb.BudgetUsage{BudgetMinor: 100}}}}}},
	} {
		data, err := proto.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		got := msg.ProtoReflect().New().Interface()
		if err := proto.Unmarshal(data, got); err != nil || !proto.Equal(got, msg) {
			t.Fatal(got, err)
		}
	}
}
func TestLedgerDomainErrors(t *testing.T) {
	for err, reason := range map[error]string{domain.ErrCategoryNotFound: "CATEGORY_NOT_FOUND", domain.ErrBudgetNotFound: "BUDGET_NOT_FOUND", domain.ErrTransactionNotFound: "TRANSACTION_NOT_FOUND", domain.ErrIdempotencyConflict: "IDEMPOTENCY_CONFLICT", domain.ErrInvalidAmount: "VALIDATION_ERROR", domain.ErrAmountOverflow: "OUT_OF_RANGE"} {
		if got := rpcfault.From(MapError(fmt.Errorf("private: %w", err))).Reason; got != reason {
			t.Fatal(got, reason)
		}
	}
}
