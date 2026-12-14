package transportgrpc

import (
	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"google.golang.org/protobuf/types/known/timestamppb"
	"time"
)

func CalendarDay(value string) (time.Time, error) {
	day, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return time.Time{}, domain.ErrInvalidDate
	}
	return domain.Date(day)
}
func CalendarMonth(value string) (time.Time, error) {
	first, err := time.Parse("2006-01", value)
	if err != nil {
		return time.Time{}, domain.ErrInvalidDate
	}
	return domain.Month(first)
}

func DomainKind(kind pb.TransactionKind) (string, error) {
	switch kind {
	case pb.TransactionKind_TRANSACTION_KIND_EXPENSE:
		return "expense", nil
	case pb.TransactionKind_TRANSACTION_KIND_INCOME:
		return "income", nil
	default:
		f := rpcfault.Named("VALIDATION_ERROR")
		f.Fields = []string{"kind"}
		return "", f.Err()
	}
}

func TransactionMessage(tx domain.Transaction, categoryName string) (*pb.Transaction, error) {
	day, err := domain.Date(tx.Date)
	if err != nil {
		return nil, err
	}
	var kind pb.TransactionKind
	switch tx.Kind {
	case "expense":
		kind = pb.TransactionKind_TRANSACTION_KIND_EXPENSE
	case "income":
		kind = pb.TransactionKind_TRANSACTION_KIND_INCOME
	default:
		return nil, rpcfault.Named("INTERNAL_ERROR").Err()
	}
	return &pb.Transaction{Id: tx.ID.String(), CategoryId: tx.CategoryID.String(), CategoryName: categoryName, AmountMinor: tx.AmountMinor, Kind: kind, Description: tx.Description, OccurredOn: day.Format(time.DateOnly), CreatedAt: timestamppb.New(tx.CreatedAt.UTC())}, nil
}
