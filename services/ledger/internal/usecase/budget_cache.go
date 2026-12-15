package usecase

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

// Even with 100 four-byte characters per name a page fits the 1 MiB RPC.
const BudgetPageSize = 1000

type BudgetKey struct {
	Owner   uuid.UUID
	Month   time.Time
	Version int64
	Paged   bool
	After   uuid.UUID
}

type BudgetPage struct {
	Items []Budget
	Next  *string
}

type BudgetCache interface {
	LoadBudgets(context.Context, BudgetKey) (BudgetPage, error)
	StoreBudgets(context.Context, BudgetKey, BudgetPage) error
}

// snapshot must provide a consistent read-only view of all three repositories.
func NewWithBudgetCache(work, snapshot UnitOfWork, versions VersionReader, cache BudgetCache, log *slog.Logger) *Ledger {
	return &Ledger{work: work, budgetSnapshot: snapshot, versions: versions, budgetCache: cache, log: log}
}

func (k BudgetKey) scope() string { return k.Owner.String() + "/" + k.Month.Format("2006-01") + "/" }

func (k BudgetKey) Continuation(id uuid.UUID) string {
	return k.scope() + strconv.FormatInt(k.Version, 10) + "/" + id.String()
}

func budgetKey(user uuid.UUID, month time.Time, token *string) (BudgetKey, error) {
	if user == uuid.Nil {
		return BudgetKey{}, domain.ErrInvalidTransaction
	}
	month, err := domain.Month(month)
	if err != nil {
		return BudgetKey{}, err
	}
	k := BudgetKey{Owner: user, Month: month, Paged: token != nil}
	if token == nil || *token == "" {
		return k, nil
	}
	rest, ok := strings.CutPrefix(*token, k.scope())
	v, id, found := strings.Cut(rest, "/")
	if !ok || !found {
		return BudgetKey{}, domain.ErrInvalidPage
	}
	k.Version, err = strconv.ParseInt(v, 10, 64)
	if err != nil || k.Version < 0 {
		return BudgetKey{}, domain.ErrInvalidPage
	}
	k.After, err = uuid.Parse(id)
	if err != nil || k.After == uuid.Nil || k.After.String() != id {
		return BudgetKey{}, domain.ErrInvalidPage
	}
	return k, nil
}

func (k *BudgetKey) checkVersion(ctx context.Context, versions VersionReader) error {
	v, err := versions.Get(ctx, k.Owner)
	if err != nil {
		return err
	}
	if k.After != uuid.Nil && v != k.Version {
		return domain.ErrPageChanged
	}
	k.Version = v
	return ctx.Err()
}

func budgetRows(ctx context.Context, tx Tx, k BudgetKey) ([]domain.Budget, *string, error) {
	if !k.Paged {
		rows, err := tx.Budgets.ListByPeriod(ctx, k.Owner, k.Month, k.Month)
		return rows, nil, err
	}
	rows, err := tx.Budgets.MonthPage(ctx, k.Owner, k.Month, k.After, BudgetPageSize+1)
	if err != nil || len(rows) <= BudgetPageSize {
		return rows, nil, err
	}
	rows = rows[:BudgetPageSize]
	next := k.Continuation(rows[len(rows)-1].CategoryID)
	return rows, &next, nil
}

func (l *Ledger) ListBudgets(ctx context.Context, user uuid.UUID, month time.Time, token *string) ([]Budget, *string, error) {
	start := time.Now()
	status, reason, store := "BYPASS", "disabled", "skipped"
	listSQL := false
	if l.log != nil {
		defer func() {
			l.log.InfoContext(ctx, "budget cache", "request_id", rpcmeta.RequestID(ctx), "cache_status", status,
				"cache_reason", reason, "cache_store", store, "budget_sql", listSQL, "duration_ms", time.Since(start).Milliseconds())
		}()
	}
	k, err := budgetKey(user, month, token)
	if err != nil {
		reason = "invalid_request"
		return nil, nil, err
	}
	if err = ctx.Err(); err != nil {
		reason = "canceled"
		return nil, nil, err
	}
	read := l.work
	enabled := l.budgetCache != nil
	if enabled {
		read = l.budgetSnapshot
		if err = k.checkVersion(ctx, l.versions); err != nil {
			reason = "version_error"
			if err == domain.ErrPageChanged {
				reason = "page_changed"
			}
			return nil, nil, err
		}
		lookup, cancel := context.WithTimeout(ctx, cacheTimeout)
		cached, loadErr := l.budgetCache.LoadBudgets(lookup, k)
		cancel()
		if err = ctx.Err(); err != nil {
			reason = "canceled"
			return nil, nil, err
		}
		status, reason = lookupStatus(loadErr)
		if loadErr == nil {
			return cached.Items, cached.Next, nil
		}
	}

	var result BudgetPage
	err = read.Within(ctx, func(tx Tx) error {
		// The snapshot may be newer than the lookup. Bind the SET and token to
		// its own version. Uncached reads retain the original page checks.
		if enabled || (k.Paged && k.After == uuid.Nil) {
			if err := k.checkVersion(ctx, tx.Versions); err != nil {
				return err
			}
		}
		listSQL = true
		rows, next, err := budgetRows(ctx, tx, k)
		if err != nil {
			return err
		}
		if !enabled && k.After != uuid.Nil {
			if err := k.checkVersion(ctx, tx.Versions); err != nil {
				return err
			}
		}
		ids := make([]uuid.UUID, len(rows))
		for i, b := range rows {
			ids[i] = b.CategoryID
		}
		names, err := categoryNames(ctx, tx, user, ids)
		if err != nil {
			return err
		}
		result = BudgetPage{Items: make([]Budget, len(rows)), Next: next}
		for i, b := range rows {
			result.Items[i] = Budget{b, names[b.CategoryID]}
		}
		return nil
	})
	if err != nil {
		if err == domain.ErrPageChanged {
			reason = "page_changed"
		}
		return nil, nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, nil, err
	}
	if status == "MISS" {
		save, cancel := context.WithTimeout(ctx, cacheTimeout)
		store = storeStatus(l.budgetCache.StoreBudgets(save, k, result))
		cancel()
		if err = ctx.Err(); err != nil {
			return nil, nil, err
		}
	}
	return result.Items, result.Next, nil
}
