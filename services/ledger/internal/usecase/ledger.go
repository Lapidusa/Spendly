package usecase

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

type Ledger struct {
	work           UnitOfWork
	budgetSnapshot UnitOfWork
	versions       VersionReader
	budgetCache    BudgetCache
	log            *slog.Logger
}

func New(work UnitOfWork) *Ledger { return &Ledger{work: work} }

type CreateInput struct {
	CategoryName, Kind string
	AmountMinor        int64
	Date               time.Time
	Description        *string
	Key                *uuid.UUID
}

type Transaction struct {
	domain.Transaction
	CategoryName string
}
type Budget struct {
	domain.Budget
	CategoryName string
}

func (in CreateInput) prepare(user uuid.UUID) (domain.Transaction, error) {
	_, canonical, err := domain.CategoryName(in.CategoryName)
	if err != nil {
		return domain.Transaction{}, err
	}
	date, err := domain.Date(in.Date)
	if err != nil {
		return domain.Transaction{}, err
	}
	if in.AmountMinor <= 0 {
		return domain.Transaction{}, domain.ErrInvalidAmount
	}
	if user == uuid.Nil || (in.Kind != "expense" && in.Kind != "income") || (in.Key != nil && *in.Key == uuid.Nil) {
		return domain.Transaction{}, domain.ErrInvalidTransaction
	}
	if d := in.Description; d != nil && (!utf8.ValidString(*d) || strings.ContainsRune(*d, 0) || utf8.RuneCountInString(*d) > 1000) {
		return domain.Transaction{}, domain.ErrInvalidTransaction
	}
	t := domain.Transaction{UserID: user, Date: date, Kind: in.Kind, AmountMinor: in.AmountMinor, Description: in.Description, IdempotencyKey: in.Key}
	if in.Key != nil {
		// The field order, names and null vs "" distinction are part of fingerprint v1.
		data, err := json.Marshal(struct {
			Version             int
			Category, Kind, Day string
			Amount              int64
			Description         *string
		}{1, canonical, in.Kind, date.Format(time.DateOnly), in.AmountMinor, in.Description})
		if err != nil {
			return domain.Transaction{}, err
		}
		hash := sha256.Sum256(data)
		t.PayloadHash = hash[:]
	}
	return t, nil
}

func replay(ctx context.Context, tx Tx, t domain.Transaction) (Transaction, bool, error) {
	key := *t.IdempotencyKey
	if err := tx.Locks.LockIdempotency(ctx, t.UserID, key); err != nil {
		return Transaction{}, false, err
	}
	prev, err := tx.Transactions.GetByKey(ctx, t.UserID, key)
	if errors.Is(err, domain.ErrTransactionNotFound) {
		return Transaction{}, false, nil
	}
	if err != nil {
		return Transaction{}, false, err
	}
	if !bytes.Equal(prev.PayloadHash, t.PayloadHash) {
		return Transaction{}, false, domain.ErrIdempotencyConflict
	}
	category, err := tx.Categories.GetByID(ctx, t.UserID, prev.CategoryID)
	if err != nil {
		return Transaction{}, false, err
	}
	return Transaction{prev, category.Name}, true, nil
}

// Lock even an absent budget before reading it. Each read after the lock
// must see the preceding writer's commit, including expenses before the first limit.
func lockBudget(ctx context.Context, tx Tx, category domain.Category, month time.Time) (*domain.Budget, error) {
	scope := domain.BudgetScope{UserID: category.UserID, CategoryID: category.ID, Month: month}
	if err := tx.Locks.LockBudgets(ctx, scope); err != nil {
		return nil, err
	}
	b, err := tx.Budgets.GetByCategoryAndMonth(ctx, scope.UserID, scope.CategoryID, month)
	if errors.Is(err, domain.ErrBudgetNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (l *Ledger) CreateTransaction(ctx context.Context, user uuid.UUID, in CreateInput) (Transaction, bool, error) {
	t, err := in.prepare(user)
	if err != nil {
		return Transaction{}, false, err
	}
	return l.createPrepared(ctx, in.CategoryName, t)
}

// createPrepared is the only transaction writer for both POST and CSV.
func (l *Ledger) createPrepared(ctx context.Context, name string, t domain.Transaction) (Transaction, bool, error) {
	user := t.UserID
	var result Transaction
	var replayed bool
	err := l.work.Within(ctx, func(tx Tx) error {
		if t.IdempotencyKey != nil {
			var err error
			result, replayed, err = replay(ctx, tx, t)
			if err != nil || replayed {
				return err
			}
		}
		category, err := tx.Categories.GetOrCreate(ctx, user, name)
		if err != nil {
			return err
		}
		t.CategoryID = category.ID
		if t.Kind == "expense" {
			month := t.Date.AddDate(0, 0, 1-t.Date.Day())
			b, err := lockBudget(ctx, tx, category, month)
			if err != nil {
				return err
			}
			if b != nil {
				spent, err := tx.Transactions.SumByCategoryAndMonth(ctx, user, category.ID, month)
				if err != nil {
					return err
				}
				if err = b.CheckExpense(spent, t.AmountMinor); err != nil {
					return err
				}
			}
		}
		saved, err := tx.Transactions.Create(ctx, t)
		if err != nil {
			return err
		}
		result = Transaction{saved, category.Name}
		_, err = tx.Versions.Increment(ctx, user)
		return err
	})
	if err != nil {
		return Transaction{}, false, err
	}
	return result, replayed, nil
}

func (l *Ledger) UpsertBudget(ctx context.Context, user uuid.UUID, name string, month time.Time, limit int64) (Budget, bool, error) {
	if user == uuid.Nil {
		return Budget{}, false, domain.ErrInvalidTransaction
	}
	if limit <= 0 {
		return Budget{}, false, domain.ErrInvalidAmount
	}
	if _, _, err := domain.CategoryName(name); err != nil {
		return Budget{}, false, err
	}
	month, err := domain.Month(month)
	if err != nil {
		return Budget{}, false, err
	}
	var result Budget
	var created bool
	err = l.work.Within(ctx, func(tx Tx) error {
		category, err := tx.Categories.GetOrCreate(ctx, user, name)
		if err != nil {
			return err
		}
		current, err := lockBudget(ctx, tx, category, month)
		if err != nil {
			return err
		}
		spent, err := tx.Transactions.SumByCategoryAndMonth(ctx, user, category.ID, month)
		if err != nil {
			return err
		}
		if spent < 0 || (current != nil && (current.LimitMinor <= 0 || spent > current.LimitMinor)) {
			return domain.ErrBudgetState
		}
		if limit < spent {
			return domain.ErrLimitBelowSpent
		}
		if current != nil && current.LimitMinor == limit {
			result = Budget{*current, category.Name}
			return nil
		}
		saved, err := tx.Budgets.Upsert(ctx, user, category.ID, month, limit)
		if err != nil {
			return err
		}
		created = current == nil
		result = Budget{saved, category.Name}
		_, err = tx.Versions.Increment(ctx, user)
		return err
	})
	if err != nil {
		return Budget{}, false, err
	}
	return result, created, nil
}
