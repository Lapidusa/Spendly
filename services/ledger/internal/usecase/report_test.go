package usecase

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

type snapshotReader struct {
	snap ReportSnapshot
	err  error
}

func (s snapshotReader) ReadSummary(context.Context, uuid.UUID, time.Time, time.Time) (ReportSnapshot, error) {
	return s.snap, s.err
}

func TestAggregateOrderAndPresence(t *testing.T) {
	dec := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	jan := dec.AddDate(0, 1, 0)
	ids := []uuid.UUID{{1}, {2}, {3}, {4}, {5}}
	in := []domain.ReportPair{
		{CategoryID: ids[1], Name: "B", Canonical: "b", Spent: 1, Month: jan},
		{CategoryID: ids[2], Name: "A", Canonical: "a", Spent: 1, Month: jan},
		{CategoryID: ids[0], Name: "A", Canonical: "a", Spent: 1, Month: jan},
		{CategoryID: ids[0], Name: "A", Canonical: "a", Limit: 100, Month: dec},
		{CategoryID: ids[3], Name: "Budget", Canonical: "budget", Limit: 20, Month: jan},
		{CategoryID: ids[4], Name: "Job", Canonical: "job", Income: 30, Month: dec},
	}
	got, err := NewReports(snapshotReader{snap: ReportSnapshot{17, in}}).GetSummary(t.Context(), uuid.New(), dec, jan)
	if err != nil || got.Version != 17 || got.Income != 30 || got.Spent != 3 || got.Balance != 27 || len(got.Months) != 2 || len(got.Categories) != 4 || got.Budget.Remaining != 120 {
		t.Fatal("unexpected report", err)
	}
	for i, want := range []int{0, 2, 1, 3} {
		row := got.Categories[i]
		if row.ID != ids[want] || row.ExpenseShareBasisPoints != []int64{3333, 3333, 3333, 0}[i] {
			t.Fatal("unstable order or shares")
		}
	}
	first := got.Categories[0]
	if first.Months[0].Month != dec || first.Months[1].Month != jan || first.Months[1].Budget != nil || got.Months[0].Income != 30 || got.Months[1].Spent != 3 {
		t.Fatal("monthly sums")
	}
}

func TestSummaryOverflow(t *testing.T) {
	for _, tc := range []struct {
		name        string
		first, last domain.ReportPair
	}{
		{"income", domain.ReportPair{Income: math.MaxInt64, Spent: 1}, domain.ReportPair{Income: 1}},
		{"expense", domain.ReportPair{Spent: math.MaxInt64, Income: 1}, domain.ReportPair{Spent: 1}},
		{"limits", domain.ReportPair{Limit: math.MaxInt64}, domain.ReportPair{Limit: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.first.CategoryID, tc.last.CategoryID = uuid.New(), uuid.New()
			tc.last.Month = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			r := NewReports(snapshotReader{snap: ReportSnapshot{4, []domain.ReportPair{tc.first, tc.last}}})
			got, err := r.GetSummary(t.Context(), uuid.New(), time.Time{}, tc.last.Month)
			if !errors.Is(err, domain.ErrAmountOverflow) || got.Version != 0 || len(got.Categories) != 0 {
				t.Fatal("partial report or missing overflow")
			}
		})
	}
}

func TestSummaryErrors(t *testing.T) {
	failure := errors.New("read error")
	u := uuid.New()
	r := NewReports(snapshotReader{err: failure})
	now := time.Now()
	if _, err := r.GetSummary(t.Context(), u, now, now); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if _, err := r.GetSummary(t.Context(), u, now, now.AddDate(0, 0, -1)); !errors.Is(err, domain.ErrInvalidDate) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := aggregate(ctx, []domain.ReportPair{{}}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
