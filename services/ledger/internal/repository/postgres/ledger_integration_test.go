//go:build integration

package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Lapidusa/Spendly/internal/database"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

type fixture struct {
	ctx         context.Context
	pool        *pgxpool.Pool
	user, other uuid.UUID
	cat         domain.Category
	month       time.Time
}

func setup(t *testing.T) fixture {
	t.Helper()
	f := fixture{ctx: testdb.Context(t), pool: testdb.Pool(t, "ledger", false), user: uuid.New(), other: uuid.New(), month: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	var err error
	f.cat, err = NewCategories(f.pool).Create(f.ctx, f.user, "Продукты")
	if err != nil {
		t.Fatal(err)
	}
	return f
}
func (f fixture) expense(amount int64, date time.Time) domain.Transaction {
	return domain.Transaction{UserID: f.user, CategoryID: f.cat.ID, Kind: "expense", AmountMinor: amount, Date: date}
}
func TestCategories(t *testing.T) {
	f := setup(t)
	r := NewCategories(f.pool)
	cat, err := r.GetOrCreate(f.ctx, f.user, " ПРОДУКТЫ  ")
	if err != nil || cat.ID != f.cat.ID || cat.Name != f.cat.Name {
		t.Fatal(cat, err)
	}
	if _, err = r.Create(f.ctx, f.user, "продукты"); !errors.Is(err, domain.ErrCategoryAlreadyExists) {
		t.Fatal(err)
	}
	cat, err = r.GetByName(f.ctx, f.user, " продукты ")
	if err != nil || cat.ID != f.cat.ID {
		t.Fatal(cat, err)
	}
	if _, err = r.GetByID(f.ctx, f.other, cat.ID); !errors.Is(err, domain.ErrCategoryNotFound) {
		t.Fatal(err)
	}
	other, err := r.Create(f.ctx, f.other, "Продукты")
	if err != nil || other.ID == cat.ID {
		t.Fatal(other, err)
	}
	list, err := r.ListByUser(f.ctx, f.user)
	if err != nil || len(list) != 1 || list[0].ID != cat.ID {
		t.Fatal(list, err)
	}
}
func TestBudgets(t *testing.T) {
	f := setup(t)
	r := NewBudgets(f.pool)
	b, err := r.Upsert(f.ctx, f.user, f.cat.ID, f.month, 100)
	if err != nil {
		t.Fatal(err)
	}
	next, err := r.Upsert(f.ctx, f.user, f.cat.ID, f.month, 300)
	if err != nil || next.ID != b.ID || next.CreatedAt != b.CreatedAt || !next.UpdatedAt.After(b.UpdatedAt) || next.LimitMinor != 300 {
		t.Fatal(next, err)
	}
	if _, err = r.Upsert(f.ctx, f.user, f.cat.ID, f.month.AddDate(0, 1, 0), 25); err != nil {
		t.Fatal(err)
	}
	list, err := r.ListByUser(f.ctx, f.user)
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	list, err = r.ListByPeriod(f.ctx, f.user, f.month, f.month)
	if err != nil || len(list) != 1 || list[0].ID != b.ID {
		t.Fatal(list, err)
	}
	if _, err = r.GetByID(f.ctx, f.other, b.ID); !errors.Is(err, domain.ErrBudgetNotFound) {
		t.Fatal(err)
	}
	if _, err = r.Upsert(f.ctx, f.other, f.cat.ID, f.month, 5); !errors.Is(err, domain.ErrCategoryNotFound) {
		t.Fatal(err)
	}
	byMonth, err := r.GetByCategoryAndMonth(f.ctx, f.user, f.cat.ID, f.month)
	if err != nil || byMonth.LimitMinor != 300 {
		t.Fatal(byMonth, err)
	}
	for _, limit := range []int64{0, -1} {
		if _, err := r.Upsert(f.ctx, f.user, f.cat.ID, f.month, limit); !errors.Is(err, domain.ErrInvalidAmount) {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(f.ctx, "INSERT INTO public.budgets(user_id,category_id,month,limit_minor) VALUES($1,$2,$3,$4)", f.user, f.cat.ID, f.month, limit); err == nil {
			t.Fatal("DB accepted invalid limit")
		}
	}
	if _, err := r.Upsert(f.ctx, f.user, f.cat.ID, f.month.AddDate(0, 0, 2), 1); !errors.Is(err, domain.ErrInvalidDate) {
		t.Fatal(err)
	}
}
func TestTransactionFiltersAndTotals(t *testing.T) {
	f := setup(t)
	r := NewTransactions(f.pool)
	last := f.month.AddDate(0, 1, -1)
	next := last.AddDate(0, 0, 1)
	for _, date := range []time.Time{f.month, last, last, next} {
		if _, err := r.Create(f.ctx, f.expense(10, date)); err != nil {
			t.Fatal(err)
		}
	}
	income := f.expense(999, last)
	income.Kind = "income"
	if _, err := r.Create(f.ctx, income); err != nil {
		t.Fatal(err)
	}
	other, err := NewCategories(f.pool).Create(f.ctx, f.user, "Другое")
	if err != nil {
		t.Fatal(err)
	}
	extra := f.expense(90, last)
	extra.CategoryID = other.ID
	if _, err := r.Create(f.ctx, extra); err != nil {
		t.Fatal(err)
	}
	filter := domain.Filter{From: &f.month, To: &last, CategoryID: &f.cat.ID, Limit: 2}
	page, err := r.List(f.ctx, f.user, filter)
	if err != nil || len(page) != 2 {
		t.Fatal(page, err)
	}
	filter.After = &domain.Cursor{Date: page[1].Date, ID: page[1].ID}
	more, err := r.List(f.ctx, f.user, filter)
	if err != nil || len(more) != 2 {
		t.Fatal(more, err)
	}
	all := append(page, more...)
	for i := 1; i < len(all); i++ {
		prev, cur := all[i-1], all[i]
		if prev.Date.Before(cur.Date) || prev.Date.Equal(cur.Date) && bytes.Compare(prev.ID[:], cur.ID[:]) <= 0 {
			t.Fatal("unstable cursor order")
		}
	}
	if !all[len(all)-1].Date.Equal(f.month) {
		t.Fatal("missing inclusive start")
	}
	for _, tc := range []struct {
		month time.Time
		want  int64
	}{{f.month, 30}, {next, 10}, {f.month.AddDate(0, -1, 0), 0}} {
		sum, err := r.SumByCategoryAndMonth(f.ctx, f.user, f.cat.ID, tc.month)
		if err != nil || sum != tc.want {
			t.Fatal(sum, err)
		}
	}
	empty, err := r.List(f.ctx, f.other, domain.Filter{})
	if err != nil || len(empty) != 0 {
		t.Fatal(empty, err)
	}
	if _, err := r.GetByID(f.ctx, f.other, page[0].ID); !errors.Is(err, domain.ErrTransactionNotFound) {
		t.Fatal(err)
	}
	tx, err := r.GetByID(f.ctx, f.user, page[0].ID)
	if err != nil || tx.ID != page[0].ID {
		t.Fatal(tx, err)
	}
	for _, limit := range []int{-1, 101} {
		if _, err := r.List(f.ctx, f.user, domain.Filter{Limit: limit}); !errors.Is(err, domain.ErrInvalidPage) {
			t.Fatal(err)
		}
	}
}
func TestTransactionConstraints(t *testing.T) {
	f := setup(t)
	r := NewTransactions(f.pool)
	for _, n := range []int64{0, -1} {
		if _, err := r.Create(f.ctx, f.expense(n, f.month)); !errors.Is(err, domain.ErrInvalidAmount) {
			t.Fatal(err)
		}
	}
	tx := f.expense(1, f.month)
	tx.UserID = f.other
	if _, err := r.Create(f.ctx, tx); !errors.Is(err, domain.ErrCategoryNotFound) {
		t.Fatal(err)
	}
	tx = f.expense(1, f.month)
	key := uuid.New()
	tx.IdempotencyKey = &key
	if _, err := r.Create(f.ctx, tx); !errors.Is(err, database.ErrConstraint) {
		t.Fatal("missing paired hash", err)
	}
	hash := sha256.Sum256([]byte("canonical test input"))
	tx.PayloadHash = hash[:]
	original, err := r.Create(f.ctx, tx)
	if err != nil {
		t.Fatal(err)
	}
	tx.AmountMinor = 2
	changed := sha256.Sum256([]byte("changed canonical input"))
	tx.PayloadHash = changed[:]
	if _, err = r.Create(f.ctx, tx); !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatal(err)
	}
	prior, err := r.GetByKey(f.ctx, f.user, key)
	if err != nil || prior.ID != original.ID || bytes.Equal(prior.PayloadHash, changed[:]) || !bytes.Equal(prior.PayloadHash, hash[:]) || prior.AmountMinor != 1 {
		t.Fatal(prior, err)
	}
	cat, err := NewCategories(f.pool).Create(f.ctx, f.other, "Продукты")
	if err != nil {
		t.Fatal(err)
	}
	tx.UserID, tx.CategoryID = f.other, cat.ID
	if _, err := r.Create(f.ctx, tx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Create(f.ctx, f.expense(math.MaxInt64, f.month)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SumByCategoryAndMonth(f.ctx, f.user, f.cat.ID, f.month); !errors.Is(err, domain.ErrAmountOverflow) {
		t.Fatal(err)
	}
}
