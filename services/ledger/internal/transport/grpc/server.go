package transportgrpc

import (
	"context"
	"errors"
	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/database"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"google.golang.org/grpc"
)

type Server struct {
	pb.UnimplementedLedgerServiceServer
}

func Register(reg grpc.ServiceRegistrar) { pb.RegisterLedgerServiceServer(reg, &Server{}) }
func MapError(err error) error {
	switch {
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
	case errors.Is(err, database.ErrRetryable):
		return rpcfault.Named("CONFLICT").Err()
	}
	return err
}
