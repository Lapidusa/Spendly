package transportgrpc

import (
	"context"
	"errors"

	"google.golang.org/grpc"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/database"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

type Server struct {
	pb.UnimplementedLedgerServiceServer
	ledger  *usecase.Ledger
	reports *usecase.Reports
	csv     *usecase.CSV
	ready   func() bool
}

func Register(reg grpc.ServiceRegistrar, ledger *usecase.Ledger, reports *usecase.Reports, csv *usecase.CSV, ready func() bool) {
	pb.RegisterLedgerServiceServer(reg, &Server{ledger: ledger, reports: reports, csv: csv, ready: ready})
}
func MapError(err error) error {
	var exceeded *domain.BudgetExceeded
	switch {
	case errors.Is(err, usecase.ErrCSVLimit):
		return rpcfault.Named("FILE_TOO_LARGE").Err()
	case errors.Is(err, usecase.ErrCSVFormat):
		return rpcfault.Named("VALIDATION_ERROR").Err()
	case errors.As(err, &exceeded):
		f := rpcfault.Named("BUDGET_EXCEEDED")
		f.Budget = &pb.BudgetExceededDetail{LimitMinor: exceeded.LimitMinor, SpentMinor: exceeded.SpentMinor, RemainingMinor: exceeded.RemainingMinor, RequestedMinor: exceeded.RequestedMinor}
		return f.Err()
	case errors.Is(err, domain.ErrLimitBelowSpent):
		return rpcfault.Named("LIMIT_BELOW_SPENT").Err()
	case errors.Is(err, domain.ErrInvalidTransaction):
		return rpcfault.Named("VALIDATION_ERROR").Err()
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, domain.ErrCategoryNotFound):
		return rpcfault.Named("CATEGORY_NOT_FOUND").Err()
	case errors.Is(err, domain.ErrCategoryAlreadyExists):
		return rpcfault.Named("CATEGORY_ALREADY_EXISTS").Err()
	case errors.Is(err, domain.ErrBudgetNotFound):
		return rpcfault.Named("BUDGET_NOT_FOUND").Err()
	case errors.Is(err, domain.ErrTransactionNotFound):
		return rpcfault.Named("TRANSACTION_NOT_FOUND").Err()
	case errors.Is(err, domain.ErrIdempotencyConflict):
		return rpcfault.Named("IDEMPOTENCY_CONFLICT").Err()
	case errors.Is(err, domain.ErrInvalidAmount):
		return rpcfault.Named("VALIDATION_ERROR").Err()
	case errors.Is(err, domain.ErrInvalidDate):
		return rpcfault.Named("VALIDATION_ERROR").Err()
	case errors.Is(err, domain.ErrInvalidCategory):
		return rpcfault.Named("VALIDATION_ERROR").Err()
	case errors.Is(err, domain.ErrInvalidPage):
		return rpcfault.Named("VALIDATION_ERROR").Err()
	case errors.Is(err, domain.ErrAmountOverflow):
		return rpcfault.Named("OUT_OF_RANGE").Err()
	case errors.Is(err, database.ErrUnavailable):
		return rpcfault.Named("SERVICE_UNAVAILABLE").Err()
	case errors.Is(err, database.ErrRetryable), errors.Is(err, domain.ErrPageChanged):
		return rpcfault.Named("CONFLICT").Err()
	}
	return err
}
