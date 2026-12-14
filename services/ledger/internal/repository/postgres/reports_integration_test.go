//go:build integration

package postgres

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

func TestSummarySnapshot(t *testing.T) {
	pool := testdb.Pool(t, "ledger", false)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	// Reserve one physical connection for reads. The writer must use another.
	readConn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer readConn.Release()
	reports := usecase.NewReports(NewReports(readConn))
	writer := usecase.New(NewUnitOfWork(pool))
	day := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	owner := uuid.New()
	read := func() int64 {
		t.Helper()
		s, err := reports.GetSummary(ctx, owner, day, day)
		if err != nil || s.Spent != 100*s.Version || s.Balance != -s.Spent || s.Income != 0 || s.Budget != nil {
			t.Fatalf("inconsistent snapshot version=%d spent=%d err=%v", s.Version, s.Spent, err)
		}
		if s.Version == 0 && (len(s.Categories) != 0 || len(s.Months) != 0) {
			t.Fatal("nonempty initial snapshot")
		}
		return s.Version
	}
	if read() != 0 {
		t.Fatal("initial version")
	}
	const writes = 60
	first := make(chan struct{})
	resume := make(chan struct{})
	done := make(chan error, 1)
	var group sync.WaitGroup
	group.Go(func() {
		for n := 1; n <= writes; n++ {
			_, _, err := writer.CreateTransaction(ctx, owner, usecase.CreateInput{CategoryName: "Food", Date: day, AmountMinor: 100, Kind: "expense"})
			if err != nil {
				done <- err
				return
			}
			if n == 1 {
				close(first)
				select {
				case <-resume:
				case <-ctx.Done():
					return
				}
			}
		}
		done <- nil
	})
	defer func() { cancel(); group.Wait() }()
	select {
	case <-first:
	case err := <-done:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if read() != 1 {
		t.Fatal("first commit")
	}
	close(resume)
	checks := 2
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			if read() != writes {
				t.Fatal("final version")
			}
			empty, err := reports.GetSummary(ctx, owner, day.AddDate(0, 0, 1), day.AddDate(0, 0, 1))
			if err != nil || empty.Version != writes || len(empty.Months) != 0 {
				t.Fatal("empty interval lost owner version")
			}
			t.Logf("summary snapshots=%d, v0 to v%d, expense=100*version", checks+1, writes)
			return
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		default:
			read()
			checks++
		}
	}
}

func TestSummaryPostgresOverflow(t *testing.T) {
	f := setup(t)
	for _, amount := range []int64{math.MaxInt64, 1} {
		if _, err := NewTransactions(f.pool).Create(f.ctx, f.expense(amount, f.month)); err != nil {
			t.Fatal(err)
		}
	}
	_, err := NewReports(f.pool).ReadSummary(f.ctx, f.user, f.month, f.month)
	if !errors.Is(err, domain.ErrAmountOverflow) {
		t.Fatal("sum overflow not classified", err)
	}
}
