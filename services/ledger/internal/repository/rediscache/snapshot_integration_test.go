//go:build integration

package rediscache

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/repository/postgres"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

type countedSource struct {
	db            *postgres.Reports
	versions      *postgres.Versions
	reads, checks atomic.Int64
}

func (s *countedSource) Get(ctx context.Context, u uuid.UUID) (int64, error) {
	s.checks.Add(1)
	return s.versions.Get(ctx, u)
}
func (s *countedSource) ReadSummary(ctx context.Context, u uuid.UUID, f, to time.Time) (usecase.ReportSnapshot, error) {
	s.reads.Add(1)
	return s.db.ReadSummary(ctx, u, f, to)
}

func TestCachedSnapshot(t *testing.T) {
	cfg, err := LoadConfig()
	if err != nil || cfg.Namespace != "spendly-test" {
		t.Fatal("requires integration runner")
	}
	c := New(cfg)
	defer c.Close()
	pool := testdb.Pool(t, "ledger", false)
	source := &countedSource{db: postgres.NewReports(pool), versions: postgres.NewVersions(pool)}
	r := usecase.NewReportService(source, source, c, nil)
	writer := usecase.New(postgres.NewUnitOfWork(pool))
	owner := uuid.New()
	day := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	read := func(min int64) error {
		result, err := r.GetSummary(ctx, owner, day, day)
		if err != nil {
			return err
		}
		if result.Version < min || result.Spent != 100*result.Version || result.Balance != -result.Spent {
			return fmt.Errorf("inconsistent cached snapshot v%d", result.Version)
		}
		return nil
	}
	for range 2 {
		if err := read(0); err != nil {
			t.Fatal(err)
		}
	}
	if source.checks.Load() != 2 || source.reads.Load() != 1 {
		t.Fatal("empty report was not cached")
	}
	const writes = 60
	var committed atomic.Int64
	var wg sync.WaitGroup
	ready := make(chan struct{}, 2)
	done := make(chan struct{})
	failures := make(chan error, 2)
	defer func() { close(done); wg.Wait() }()
	for range 2 {
		wg.Go(func() {
			ready <- struct{}{}
			for {
				select {
				case <-done:
					return
				default:
					min := committed.Load()
					if err := read(min); err != nil {
						failures <- err
						return
					}
					if min == writes {
						return
					}
				}
			}
		})
	}
	<-ready
	<-ready
	for n := int64(1); n <= writes; n++ {
		_, _, err := writer.CreateTransaction(ctx, owner, usecase.CreateInput{CategoryName: "Food", Date: day, AmountMinor: 100, Kind: "expense"})
		if err != nil {
			t.Fatal(err)
		}
		committed.Store(n)
		if err := read(n); err != nil {
			t.Fatal(err)
		}
	}
	// Readers stop after observing the final commit.
	wg.Wait()
	select {
	case err := <-failures:
		t.Fatal(err)
	default:
	}
	count := source.reads.Load()
	if err := read(writes); err != nil || source.reads.Load() != count {
		t.Fatal("final HIT", err)
	}
	t.Logf("cached snapshots: version reads=%d aggregates=%d commits=%d, expense=100*version", source.checks.Load(), count, writes)
}
