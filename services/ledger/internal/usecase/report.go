package usecase

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

type ReportSnapshot struct {
	Version int64
	Pairs   []domain.ReportPair
}

// SummaryReader must obtain the version and aggregates from one DB snapshot.
type SummaryReader interface {
	ReadSummary(context.Context, uuid.UUID, time.Time, time.Time) (ReportSnapshot, error)
}

type Reports struct {
	reader   SummaryReader
	versions VersionReader
	cache    SummaryCache
	log      *slog.Logger
}

func NewReports(reader SummaryReader) *Reports { return &Reports{reader: reader} }

type Summary struct {
	From, To time.Time
	Version  int64 // Internal to Ledger, never sent to the client.
	domain.ReportTotals
	Categories []CategorySummary
	Months     []MonthSummary
}
type CategorySummary struct {
	ID                                     uuid.UUID
	Name                                   string
	Income, Spent, ExpenseShareBasisPoints int64
	Budget                                 *domain.BudgetUsage
	Months                                 []MonthSummary
}
type MonthSummary struct {
	Month time.Time
	domain.ReportTotals
}

func (r *Reports) calculate(ctx context.Context, user uuid.UUID, from, to time.Time) (Summary, error) {
	snap, err := r.reader.ReadSummary(ctx, user, from, to)
	if err != nil {
		return Summary{}, err
	}
	result, err := aggregate(ctx, snap.Pairs)
	if err != nil {
		return Summary{}, err
	}
	result.Version, result.From, result.To = snap.Version, from, to
	return result, nil
}

func aggregate(ctx context.Context, pairs []domain.ReportPair) (Summary, error) {
	type category struct {
		summary   CategorySummary
		totals    domain.Totals
		canonical string
	}
	categories := make(map[uuid.UUID]*category)
	months := make(map[time.Time]domain.Totals)
	var total domain.Totals
	for _, p := range pairs {
		if err := ctx.Err(); err != nil {
			return Summary{}, err
		}
		c := categories[p.CategoryID]
		if c == nil {
			c = &category{summary: CategorySummary{ID: p.CategoryID, Name: p.Name}, canonical: p.Canonical}
			categories[p.CategoryID] = c
		}
		month := months[p.Month]
		var pair domain.Totals
		for _, dst := range []*domain.Totals{&pair, &c.totals, &month, &total} {
			if err := dst.Add(p); err != nil {
				return Summary{}, err
			}
		}
		months[p.Month] = month
		values, err := pair.Report()
		if err != nil {
			return Summary{}, err
		}
		c.summary.Months = append(c.summary.Months, MonthSummary{p.Month, values})
	}
	totals, err := total.Report()
	if err != nil {
		return Summary{}, err
	}
	result := Summary{ReportTotals: totals, Months: make([]MonthSummary, 0, len(months)), Categories: []CategorySummary{}}
	byMonth := func(a, b MonthSummary) int { return a.Month.Compare(b.Month) }
	for date, m := range months {
		values, err := m.Report()
		if err != nil {
			return Summary{}, err
		}
		result.Months = append(result.Months, MonthSummary{date, values})
	}
	slices.SortFunc(result.Months, byMonth)
	for _, c := range categories {
		// Income-only categories contribute to period and month totals.
		if c.totals.Spent == 0 && c.totals.Limit == 0 {
			continue
		}
		values, err := c.totals.Report()
		if err != nil {
			return Summary{}, err
		}
		share, err := domain.BasisPoints(values.Spent, total.Spent)
		if err != nil {
			return Summary{}, err
		}
		row := c.summary
		row.Income, row.Spent, row.Budget, row.ExpenseShareBasisPoints = values.Income, values.Spent, values.Budget, share
		slices.SortFunc(row.Months, byMonth)
		result.Categories = append(result.Categories, row)
	}
	slices.SortFunc(result.Categories, func(a, b CategorySummary) int {
		if n := cmp.Compare(b.Spent, a.Spent); n != 0 {
			return n
		}
		if n := cmp.Compare(categories[a.ID].canonical, categories[b.ID].canonical); n != 0 {
			return n
		}
		return slices.Compare(a.ID[:], b.ID[:])
	})
	if err := ctx.Err(); err != nil {
		return Summary{}, err
	}
	return result, nil
}
