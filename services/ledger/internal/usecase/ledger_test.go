package usecase

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

func purchase() CreateInput {
	key := uuid.New()
	return CreateInput{CategoryName: "Мой дом", Kind: "expense", AmountMinor: 1, Date: time.Date(2028, 2, 29, 23, 0, 0, 0, time.FixedZone("west", -9*3600)), Key: &key}
}
func TestPrepare(t *testing.T) {
	id := uuid.New()
	original, err := purchase().prepare(id)
	if err != nil || len(original.PayloadHash) != 32 || original.Date.Format(time.DateOnly) != "2028-02-29" {
		t.Fatal("fingerprint or local day")
	}
	for _, tc := range []struct {
		change       func(*CreateInput)
		valid, equal bool
	}{
		{func(in *CreateInput) { in.CategoryName = " МОИ\u0306   ДОМ " }, true, true},
		{func(in *CreateInput) { in.Kind = "income" }, true, false},
		{func(in *CreateInput) { in.AmountMinor = 2 }, true, false},
		{func(in *CreateInput) { in.Date = in.Date.AddDate(0, 0, 1) }, true, false},
		{func(in *CreateInput) { in.Description = new(string) }, true, false},
		{func(in *CreateInput) { in.CategoryName = "дом" }, true, false},
		{func(in *CreateInput) { in.Key = nil }, true, false},
		{func(in *CreateInput) { in.CategoryName = " \t " }, false, false},
		{func(in *CreateInput) { in.CategoryName = "a\x00b" }, false, false},
		{func(in *CreateInput) { in.Date = time.Time{} }, false, false},
		{func(in *CreateInput) { in.Kind = "other" }, false, false},
		{func(in *CreateInput) { in.AmountMinor = -1 }, false, false},
		{func(in *CreateInput) { in.Key = &uuid.Nil }, false, false},
		{func(in *CreateInput) { d := strings.Repeat("ж", 1001); in.Description = &d }, false, false},
	} {
		in := purchase()
		tc.change(&in)
		got, err := in.prepare(id)
		if (err == nil) != tc.valid || bytes.Equal(got.PayloadHash, original.PayloadHash) != tc.equal {
			t.Fatalf("validation or fingerprint mismatch for %s", in.CategoryName)
		}
	}
}

type work struct {
	Tx
	commit error
}

func (w work) Within(_ context.Context, fn func(Tx) error) error {
	if err := fn(w.Tx); err != nil {
		return err
	}
	return w.commit
}

type cats struct {
	CategoryRepository
	c domain.Category
}

func (r cats) GetOrCreate(context.Context, uuid.UUID, string) (domain.Category, error) {
	return r.c, nil
}
func (r cats) GetByID(context.Context, uuid.UUID, uuid.UUID) (domain.Category, error) {
	return r.c, nil
}
func (r cats) ByIDs(context.Context, uuid.UUID, []uuid.UUID) ([]domain.Category, error) {
	return []domain.Category{r.c}, nil
}

type budgets struct {
	BudgetRepository
	b      domain.Budget
	writes int
}

func (r *budgets) GetByCategoryAndMonth(context.Context, uuid.UUID, uuid.UUID, time.Time) (domain.Budget, error) {
	if r.b.ID == uuid.Nil {
		return domain.Budget{}, domain.ErrBudgetNotFound
	}
	return r.b, nil
}
func (r *budgets) Upsert(_ context.Context, user, cat uuid.UUID, month time.Time, limit int64) (domain.Budget, error) {
	r.writes++
	r.b = domain.Budget{UserID: user, CategoryID: cat, ID: uuid.New(), Month: month, LimitMinor: limit}
	return r.b, nil
}
func (r *budgets) ListByPeriod(context.Context, uuid.UUID, time.Time, time.Time) ([]domain.Budget, error) {
	return []domain.Budget{r.b}, nil
}

func (r *budgets) MonthPage(_ context.Context, user uuid.UUID, month time.Time, after uuid.UUID, limit int) ([]domain.Budget, error) {
	if after != uuid.Nil {
		return []domain.Budget{r.b}, nil
	}
	list := make([]domain.Budget, limit)
	for i := range list {
		list[i] = r.b
	}
	return list, nil
}

type entries struct {
	TransactionRepository
	rows  []domain.Transaction
	spent int64
	fail  error
}

func (r *entries) GetByKey(context.Context, uuid.UUID, uuid.UUID) (domain.Transaction, error) {
	if len(r.rows) == 0 {
		return domain.Transaction{}, domain.ErrTransactionNotFound
	}
	return r.rows[0], nil
}
func (r *entries) SumByCategoryAndMonth(context.Context, uuid.UUID, uuid.UUID, time.Time) (int64, error) {
	return r.spent, r.fail
}
func (r *entries) Create(_ context.Context, item domain.Transaction) (domain.Transaction, error) {
	item.ID = uuid.New()
	r.rows = append(r.rows, item)
	return item, nil
}
func (r *entries) List(context.Context, uuid.UUID, domain.Filter) ([]domain.Transaction, error) {
	return r.rows, nil
}

type counter struct {
	ReportVersionRepository
	n int64
}

func (r *counter) Get(context.Context, uuid.UUID) (int64, error)       { return r.n, nil }
func (r *counter) Increment(context.Context, uuid.UUID) (int64, error) { r.n++; return r.n, nil }

type locks struct{ names []string }

func (r *locks) LockIdempotency(context.Context, uuid.UUID, uuid.UUID) error {
	r.names = append(r.names, "key")
	return nil
}
func (r *locks) LockBudgets(context.Context, ...domain.BudgetScope) error {
	r.names = append(r.names, "budget")
	return nil
}

func TestLedgerWrites(t *testing.T) {
	ctx, user := t.Context(), uuid.New()
	c := domain.Category{ID: uuid.New(), UserID: user, Name: "Мой дом"}
	month := time.Date(2028, 2, 1, 0, 0, 0, 0, time.UTC)
	failure := errors.New("commit failed")
	for _, tc := range []struct {
		mode      string
		want      error
		lockOrder string
		writes    int64
	}{
		{"new", nil, "key,budget", 1}, {"absent", nil, "key,budget", 1}, {"replay", nil, "key", 0}, {"income", nil, "key", 1}, {"conflict", domain.ErrIdempotencyConflict, "key", 0}, {"aggregate", domain.ErrAmountOverflow, "key,budget", 0}, {"commit", failure, "key,budget", 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			in := purchase()
			b := &budgets{b: domain.Budget{ID: uuid.New(), LimitMinor: 1}}
			rows, v, trace := &entries{}, &counter{}, &locks{}
			u := work{Tx: Tx{cats{c: c}, b, rows, v, trace}}
			switch tc.mode {
			case "absent":
				b.b = domain.Budget{}
			case "income":
				in.Kind = "income"
				rows.spent = 1
			case "replay", "conflict":
				prev, _ := in.prepare(user)
				prev.ID = uuid.New()
				rows.rows = []domain.Transaction{prev}
				rows.spent = 1
				if tc.mode == "conflict" {
					in.AmountMinor++
				}
			case "aggregate":
				rows.fail = domain.ErrAmountOverflow
			case "commit":
				u.commit = failure
			}
			got, repeated, err := New(u).CreateTransaction(ctx, user, in)
			if !errors.Is(err, tc.want) || repeated != (tc.mode == "replay") || strings.Join(trace.names, ",") != tc.lockOrder || v.n != tc.writes || (err == nil) != (got.ID != uuid.Nil) {
				t.Fatalf("unexpected result, err %v, locks %v, increments %d", err, trace.names, v.n)
			}
		})
	}
	b, rows, v := &budgets{}, &entries{spent: 10}, &counter{}
	l := New(work{Tx: Tx{cats{c: c}, b, rows, v, &locks{}}})
	for _, tc := range []struct {
		limit   int64
		created bool
		err     error
		writes  int
	}{
		{9, false, domain.ErrLimitBelowSpent, 0}, {10, true, nil, 1}, {10, false, nil, 1}, {11, false, nil, 2}, {9, false, domain.ErrLimitBelowSpent, 2},
	} {
		_, created, err := l.UpsertBudget(ctx, user, c.Name, month, tc.limit)
		if !errors.Is(err, tc.err) || created != tc.created || b.writes != tc.writes || v.n != int64(tc.writes) {
			t.Fatal("unexpected upsert result")
		}
	}
	items, _, err := l.ListBudgets(ctx, user, month, nil)
	if err != nil || len(items) != 1 || items[0].CategoryName != c.Name {
		t.Fatal("budget list")
	}
	for range 2 {
		rows.rows = append(rows.rows, domain.Transaction{ID: uuid.New(), CategoryID: c.ID, Date: month})
	}
	page, next, err := l.ListTransactions(ctx, user, ListInput{Limit: 1})
	if err != nil || len(page) != 1 || next == nil || page[0].CategoryName != c.Name {
		t.Fatal("transaction page")
	}
	in := ListInput{Cursor: next}
	f, err := in.filter(user)
	if err != nil || f.Limit != 50 || f.After.ID != page[0].ID {
		t.Fatal("cursor position")
	}
	if _, err = in.filter(uuid.New()); !errors.Is(err, domain.ErrInvalidPage) {
		t.Fatal("foreign cursor")
	}
	in.CategoryID = &c.ID
	if _, err = in.filter(user); !errors.Is(err, domain.ErrInvalidPage) {
		t.Fatal("changed filter")
	}
}

func TestBudgetContinuation(t *testing.T) {
	user := uuid.New()
	month := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	c := domain.Category{ID: uuid.New(), UserID: user, Name: "Еда"}
	v := &counter{n: 10}
	b := &budgets{b: domain.Budget{CategoryID: c.ID, Month: month}}
	ledger := New(work{Tx: Tx{Categories: cats{c: c}, Budgets: b, Versions: v}})
	_, next, err := ledger.ListBudgets(t.Context(), user, month, new(string))
	if err != nil || next == nil {
		t.Fatal("missing continuation")
	}
	items, end, err := ledger.ListBudgets(t.Context(), user, month, next)
	if err != nil || len(items) != 1 || end != nil {
		t.Fatal("last page")
	}
	for _, bad := range []string{"bad", strings.Replace(*next, "/10/", "/-1/", 1), strings.Replace(*next, c.ID.String(), uuid.Nil.String(), 1)} {
		if _, _, err := ledger.ListBudgets(t.Context(), user, month, &bad); !errors.Is(err, domain.ErrInvalidPage) {
			t.Fatal("invalid continuation accepted")
		}
	}
	v.n++
	if page, _, err := ledger.ListBudgets(t.Context(), user, month, next); !errors.Is(err, domain.ErrPageChanged) || page != nil {
		t.Fatal("mixed versions")
	}
}
