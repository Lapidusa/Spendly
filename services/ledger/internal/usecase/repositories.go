package usecase

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

type CategoryRepository interface {
	Create(context.Context, uuid.UUID, string) (domain.Category, error)
	GetOrCreate(context.Context, uuid.UUID, string) (domain.Category, error)
	GetByID(context.Context, uuid.UUID, uuid.UUID) (domain.Category, error)
	GetByName(context.Context, uuid.UUID, string) (domain.Category, error)
	ListByUser(context.Context, uuid.UUID) ([]domain.Category, error)
	ByIDs(context.Context, uuid.UUID, []uuid.UUID) ([]domain.Category, error)
}
type BudgetRepository interface {
	Upsert(context.Context, uuid.UUID, uuid.UUID, time.Time, int64) (domain.Budget, error)
	GetByID(context.Context, uuid.UUID, uuid.UUID) (domain.Budget, error)
	GetByCategoryAndMonth(context.Context, uuid.UUID, uuid.UUID, time.Time) (domain.Budget, error)
	ListByUser(context.Context, uuid.UUID) ([]domain.Budget, error)
	ListByPeriod(context.Context, uuid.UUID, time.Time, time.Time) ([]domain.Budget, error)
	MonthPage(context.Context, uuid.UUID, time.Time, uuid.UUID, int) ([]domain.Budget, error)
}
type TransactionRepository interface {
	Create(context.Context, domain.Transaction) (domain.Transaction, error)
	GetByID(context.Context, uuid.UUID, uuid.UUID) (domain.Transaction, error)
	GetByKey(context.Context, uuid.UUID, uuid.UUID) (domain.Transaction, error)
	List(context.Context, uuid.UUID, domain.Filter) ([]domain.Transaction, error)
	SumByCategoryAndMonth(context.Context, uuid.UUID, uuid.UUID, time.Time) (int64, error)
}
type ReportVersionRepository interface {
	Get(context.Context, uuid.UUID) (int64, error)
	Increment(context.Context, uuid.UUID) (int64, error)
}
type Locks interface {
	LockBudgets(context.Context, ...domain.BudgetScope) error
	LockIdempotency(context.Context, uuid.UUID, uuid.UUID) error
}

// Tx carries only repositories bound to the same physical transaction.
type Tx struct {
	Categories   CategoryRepository
	Budgets      BudgetRepository
	Transactions TransactionRepository
	Versions     ReportVersionRepository
	Locks        Locks
}
type UnitOfWork interface {
	Within(context.Context, func(Tx) error) error
}
