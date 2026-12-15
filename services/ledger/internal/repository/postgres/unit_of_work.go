package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Lapidusa/Spendly/internal/database"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

type UnitOfWork struct{ pool *pgxpool.Pool }

var _ usecase.UnitOfWork = (*UnitOfWork)(nil)

func NewUnitOfWork(pool *pgxpool.Pool) *UnitOfWork { return &UnitOfWork{pool} }
func (u *UnitOfWork) Within(ctx context.Context, fn func(usecase.Tx) error) error {
	return database.InTx(ctx, u.pool, func(tx pgx.Tx) error {
		return fn(usecase.Tx{Categories: NewCategories(tx), Budgets: NewBudgets(tx), Transactions: NewTransactions(tx), Versions: NewVersions(tx), Locks: txLocks{tx}})
	})
}

// BudgetSnapshot keeps the version, page and category names on one snapshot.
// The isolation override is local to this read-only transaction.
type BudgetSnapshot struct{ Pool *pgxpool.Pool }

func (s BudgetSnapshot) Within(ctx context.Context, fn func(usecase.Tx) error) error {
	return database.InTx(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY"); err != nil {
			return classify(ctx, err)
		}
		return fn(usecase.Tx{Categories: NewCategories(tx), Budgets: NewBudgets(tx), Versions: NewVersions(tx)})
	})
}

type txLocks struct{ tx pgx.Tx }

func budgetKey(s domain.BudgetScope) (int64, error) {
	month, err := domain.Month(s.Month)
	if err != nil {
		return 0, err
	}
	var data [42]byte
	copy(data[:16], s.UserID[:])
	copy(data[16:32], s.CategoryID[:])
	copy(data[32:], month.Format(time.DateOnly))
	digest := sha256.Sum256(data[:])
	return int64(binary.BigEndian.Uint64(digest[:8])), nil
}

// Pass every affected scope in a single call before reading financial state.
func (l txLocks) LockBudgets(ctx context.Context, scopes ...domain.BudgetScope) error {
	keys := make([]int64, 0, len(scopes))
	for _, scope := range scopes {
		key, err := budgetKey(scope)
		if err != nil {
			return err
		}
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range slices.Compact(keys) {
		if _, err := l.tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1::bigint)", key); err != nil {
			return classify(ctx, err)
		}
	}
	return nil
}

// The two-int advisory lock namespace is disjoint from the bigint budget namespace.
func (l txLocks) LockIdempotency(ctx context.Context, user, key uuid.UUID) error {
	var data [32]byte
	copy(data[:16], user[:])
	copy(data[16:], key[:])
	hash := sha256.Sum256(data[:])
	_, err := l.tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1::int,$2::int)", int32(binary.BigEndian.Uint32(hash[:4])), int32(binary.BigEndian.Uint32(hash[4:8])))
	return classify(ctx, err)
}
