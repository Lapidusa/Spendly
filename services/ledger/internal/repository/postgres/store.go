package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Lapidusa/Spendly/internal/database"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

type Categories struct{ db database.DBTX }
type Budgets struct{ db database.DBTX }
type Transactions struct{ db database.DBTX }
type Versions struct{ db database.DBTX }

func NewCategories(db database.DBTX) *Categories     { return &Categories{db} }
func NewBudgets(db database.DBTX) *Budgets           { return &Budgets{db} }
func NewTransactions(db database.DBTX) *Transactions { return &Transactions{db} }
func NewVersions(db database.DBTX) *Versions         { return &Versions{db} }

func classify(ctx context.Context, err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return database.Classify(ctx, err)
	}
	switch pg.Code {
	case "23505":
		switch pg.ConstraintName {
		case "categories_owner_name":
			return domain.ErrCategoryAlreadyExists
		case "transactions_owner_key":
			return domain.ErrIdempotencyConflict
		}
	case "23503":
		if pg.ConstraintName == "budgets_owner_category" || pg.ConstraintName == "transactions_owner_category" {
			return domain.ErrCategoryNotFound
		}
	case "23514":
		switch pg.ConstraintName {
		case "budgets_positive_limit", "transactions_positive_amount":
			return domain.ErrInvalidAmount
		case "budgets_month_valid":
			return domain.ErrInvalidDate
		}
	}
	return database.Classify(ctx, err)
}

// Each field list is explicit and in the order of its domain struct.
func one[T any](ctx context.Context, db database.DBTX, missing error, sql string, args ...any) (T, error) {
	var zero T
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return zero, classify(ctx, err)
	}
	result, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[T])
	if errors.Is(err, pgx.ErrNoRows) {
		return zero, missing
	}
	return result, classify(ctx, err)
}

func many[T any](ctx context.Context, db database.DBTX, sql string, args ...any) ([]T, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, classify(ctx, err)
	}
	result, err := pgx.CollectRows(rows, pgx.RowToStructByPos[T])
	return result, classify(ctx, err)
}
