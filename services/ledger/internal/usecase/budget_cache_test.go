package usecase

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

type budgetDB struct {
	BudgetRepository
	ReportVersionRepository
	row                         domain.Budget
	version                     int64
	versions, all, pages, names int
	fails                       bool
}

func (d *budgetDB) Get(context.Context, uuid.UUID) (int64, error) {
	d.versions++
	if d.fails {
		return 0, domain.ErrBudgetState
	}
	return d.version, nil
}

type budgetNames struct {
	CategoryRepository
	*budgetDB
}

func (d budgetNames) ByIDs(context.Context, uuid.UUID, []uuid.UUID) ([]domain.Category, error) {
	d.names++
	return []domain.Category{{ID: d.row.CategoryID, Name: "Еда"}}, nil
}
func (d *budgetDB) ListByPeriod(context.Context, uuid.UUID, time.Time, time.Time) ([]domain.Budget, error) {
	d.all++
	return []domain.Budget{d.row}, nil
}
func (d *budgetDB) MonthPage(context.Context, uuid.UUID, time.Time, uuid.UUID, int) ([]domain.Budget, error) {
	d.pages++
	return []domain.Budget{d.row}, nil
}

type budgetMemory struct {
	values            sync.Map
	loads, stores     int
	onLoad            func()
	onStore           func(BudgetKey)
	loadErr, storeErr error
}

func (m *budgetMemory) LoadBudgets(_ context.Context, k BudgetKey) (BudgetPage, error) {
	m.loads++
	if m.onLoad != nil {
		m.onLoad()
	}
	if m.loadErr != nil {
		return BudgetPage{}, m.loadErr
	}
	if p, ok := m.values.Load(k); ok {
		return p.(BudgetPage), nil
	}
	return BudgetPage{}, ErrCacheMiss
}
func (m *budgetMemory) StoreBudgets(_ context.Context, k BudgetKey, p BudgetPage) error {
	m.stores++
	if m.onStore != nil {
		m.onStore(k)
	}
	if m.storeErr != nil {
		return m.storeErr
	}
	m.values.Store(k, p)
	return nil
}

func budgetFixture() (*budgetDB, *budgetMemory, *Ledger) {
	d := &budgetDB{row: domain.Budget{ID: uuid.New(), UserID: uuid.New(), CategoryID: uuid.New(), Month: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), LimitMinor: 100}, version: 1}
	m := &budgetMemory{}
	w := work{Tx: Tx{Versions: d, Budgets: d, Categories: budgetNames{budgetDB: d}}}
	return d, m, NewWithBudgetCache(w, w, d, m, nil)
}

func TestBudgetHitCost(t *testing.T) {
	for _, paged := range []bool{false, true} {
		d, m, l := budgetFixture()
		var token *string
		if paged {
			token = new(string)
		}
		get := func() []Budget {
			rows, next, err := l.ListBudgets(t.Context(), d.row.UserID, d.row.Month, token)
			if err != nil || next != nil || len(rows) != 1 || rows[0].LimitMinor != 100 || rows[0].CategoryName != "Еда" {
				t.Fatal("unexpected response", err)
			}
			return rows
		}
		first := get()
		if d.versions != 2 || d.names != 1 || d.pages+d.all != 1 || (d.pages == 1) != paged {
			t.Fatal("miss cost")
		}
		v, p, a, n := d.versions, d.pages, d.all, d.names
		if !reflect.DeepEqual(first, get()) || d.versions != v+1 || d.pages != p || d.all != a || d.names != n || m.stores != 1 || m.loads != 2 {
			t.Fatal("HIT did not save list and category queries")
		}
		t.Logf("budget HIT paged=%t versions=%d MonthPage=%d ListByPeriod=%d ByIDs=%d", paged, d.versions-v, d.pages-p, d.all-a, d.names-n)
		d.fails = true
		if _, _, err := l.ListBudgets(t.Context(), d.row.UserID, d.row.Month, token); err != domain.ErrBudgetState || m.loads != 2 {
			t.Fatal("version error served cached data")
		}
		d.fails = false
		l.budgetCache = nil
		d.versions = 0
		get()
		if m.loads != 2 || d.versions != map[bool]int{false: 0, true: 1}[paged] {
			t.Fatal("disabled path")
		}
	}
}

func TestBudgetPageBeforeLookup(t *testing.T) {
	d, m, l := budgetFixture()
	key := BudgetKey{Owner: d.row.UserID, Month: d.row.Month, Version: 1, Paged: true}
	good := key.Continuation(uuid.New())
	for _, tc := range []struct {
		owner uuid.UUID
		month time.Time
		token string
		want  error
	}{
		{uuid.Nil, key.Month, good, domain.ErrInvalidTransaction},
		{uuid.New(), key.Month, good, domain.ErrInvalidPage},
		{key.Owner, key.Month.AddDate(0, 1, 0), good, domain.ErrInvalidPage},
		{key.Owner, key.Month.AddDate(0, 0, 1), good, domain.ErrInvalidDate},
		{key.Owner, key.Month, "garbage", domain.ErrInvalidPage},
		{key.Owner, key.Month, key.Continuation(uuid.Nil), domain.ErrInvalidPage},
		{key.Owner, key.Month, key.scope() + "-1/" + uuid.NewString(), domain.ErrInvalidPage},
	} {
		if _, _, err := l.ListBudgets(t.Context(), tc.owner, tc.month, &tc.token); !errors.Is(err, tc.want) || m.loads != 0 || d.versions != 0 {
			t.Fatal("validation before lookup", err)
		}
	}
	d.version++
	if _, _, err := l.ListBudgets(t.Context(), key.Owner, key.Month, &good); err != domain.ErrPageChanged || m.loads != 0 || d.pages != 0 {
		t.Fatal("stale continuation")
	}
}

func TestBudgetVersionDuringLookup(t *testing.T) {
	for _, mode := range []string{"all", "first", "after"} {
		d, m, l := budgetFixture()
		k := BudgetKey{Owner: d.row.UserID, Month: d.row.Month, Version: 1, Paged: mode != "all"}
		var token *string
		if k.Paged {
			token = new(string)
		}
		if mode == "after" {
			k.After = uuid.New()
			*token = k.Continuation(k.After)
		}
		// Force a commit after the initial version read, before the snapshot.
		m.onLoad = func() { d.version = 2; d.row.LimitMinor = 200 }
		rows, _, err := l.ListBudgets(t.Context(), k.Owner, k.Month, token)
		if mode == "after" {
			if err != domain.ErrPageChanged || rows != nil || m.stores != 0 || d.pages != 0 {
				t.Fatal("crossed page versions")
			}
			continue
		}
		if err != nil || rows[0].LimitMinor != 200 {
			t.Fatal("snapshot not returned")
		}
		if _, ok := m.values.Load(k); ok {
			t.Fatal("published new rows under old key")
		}
		k.Version = 2
		if _, ok := m.values.Load(k); !ok {
			t.Fatal("missing snapshot version")
		}
	}
}

func TestBudgetLateSet(t *testing.T) {
	d, m, l := budgetFixture()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	blocked, resume := make(chan struct{}), make(chan struct{})
	m.onStore = func(k BudgetKey) {
		if k.Version == 1 {
			close(blocked)
			select {
			case <-resume:
			case <-ctx.Done():
			}
		}
	}
	owner, month := d.row.UserID, d.row.Month
	read := func(limit int64) error {
		rows, _, err := l.ListBudgets(ctx, owner, month, new(string))
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].LimitMinor != limit {
			return errors.New("wrong version")
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { done <- read(100) }()
	select {
	case <-blocked:
	case <-ctx.Done():
		t.Fatal("no old SET")
	}
	d.version = 2
	d.row.LimitMinor = 200
	if err := read(200); err != nil {
		t.Fatal(err)
	}
	close(resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := read(200); err != nil || d.pages != 2 || m.stores != 2 {
		t.Fatal("old SET corrupted current value", err)
	}
}

func TestBudgetFallbackAndCancel(t *testing.T) {
	for _, stage := range []string{"before", "load", "store", "unavailable", "invalid", "oversized", "writeFailure"} {
		t.Run(stage, func(t *testing.T) {
			d, m, l := budgetFixture()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch stage {
			case "before":
				cancel()
			case "load":
				m.onLoad = cancel
			case "store":
				m.onStore = func(BudgetKey) { cancel() }
			case "unavailable":
				m.loadErr = context.DeadlineExceeded
			case "invalid":
				m.loadErr = ErrCacheInvalid
			case "oversized":
				m.loadErr = ErrCacheSize
			case "writeFailure":
				m.storeErr = errors.New("set failed")
			}
			rows, _, err := l.ListBudgets(ctx, d.row.UserID, d.row.Month, new(string))
			if ctx.Err() != nil {
				if err != context.Canceled || rows != nil || stage != "store" && d.pages != 0 || stage == "before" && d.versions != 0 {
					t.Fatal("ignored cancellation")
				}
				return
			}
			if err != nil || len(rows) != 1 || rows[0].LimitMinor != 100 || d.pages != 1 || d.names != 1 || (m.stores == 0) != (stage == "unavailable") {
				t.Fatal("fallback", err)
			}
		})
	}
}
