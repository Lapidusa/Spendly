//go:build integration

package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Lapidusa/Spendly/internal/database"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

func TestTransactionManager(t *testing.T) {
	f := setup(t)
	work := NewUnitOfWork(f.pool)
	versions := NewVersions(f.pool)
	failed := errors.New("stop transaction")
	initial, err := versions.Get(f.ctx, f.user)
	if err != nil || initial != 0 {
		t.Fatal(initial, err)
	}
	for _, mode := range []string{"error", "panic", "cancel", "commit"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(f.ctx)
			defer cancel()
			var recovered any
			var err error
			func() {
				defer func() { recovered = recover() }()
				err = work.Within(ctx, func(tx usecase.Tx) error {
					if _, err := tx.Transactions.Create(ctx, f.expense(10, f.month)); err != nil {
						return err
					}
					if v, err := tx.Versions.Increment(ctx, f.user); err != nil || v != 1 {
						return fmt.Errorf("increment: %d %v", v, err)
					}
					// Outside the transaction neither insert may be visible.
					if v, err := versions.Get(ctx, f.user); err != nil || v != 0 {
						return fmt.Errorf("uncommitted version: %d %v", v, err)
					}
					switch mode {
					case "error":
						return failed
					case "panic":
						panic(failed)
					case "cancel":
						cancel()
					}
					return nil
				})
			}()
			want := int64(0)
			switch mode {
			case "error":
				if !errors.Is(err, failed) {
					t.Fatal(err)
				}
			case "panic":
				if recovered != failed {
					t.Fatal("panic not propagated")
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case "commit":
				if err != nil {
					t.Fatal(err)
				}
				want = 1
			}
			sum, err := NewTransactions(f.pool).SumByCategoryAndMonth(f.ctx, f.user, f.cat.ID, f.month)
			if err != nil || sum != 10*want {
				t.Fatal("partial transaction", sum, err)
			}
			v, err := versions.Get(f.ctx, f.user)
			if err != nil || v != want {
				t.Fatal(v, err)
			}
			if n := f.pool.Stat().AcquiredConns(); n != 0 {
				t.Fatalf("%d leased connections", n)
			}
		})
	}
	v, err := versions.Increment(f.ctx, f.user)
	if err != nil || v != 2 {
		t.Fatal(v, err)
	}
	v, err = versions.Get(f.ctx, f.other)
	if err != nil || v != 0 {
		t.Fatal(v, err)
	}
}

func TestCommitFailure(t *testing.T) {
	f := setup(t)
	// Defer a foreign-key violation to COMMIT in an isolated maintenance transaction.
	pool := testdb.Pool(t, "ledger", true)
	err := database.InTx(f.ctx, pool, func(tx pgx.Tx) error {
		for _, q := range []string{"CREATE TEMP TABLE parent(id int PRIMARY KEY) ON COMMIT DROP", "CREATE TEMP TABLE child(id int REFERENCES parent DEFERRABLE INITIALLY DEFERRED) ON COMMIT DROP", "INSERT INTO child VALUES(1)"} {
			if _, err := tx.Exec(f.ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
	if !errors.Is(err, database.ErrConstraint) || pool.Stat().AcquiredConns() != 0 {
		t.Fatal("commit error or leaked lease", err)
	}
}

func TestConcurrentWrites(t *testing.T) {
	f := setup(t)
	cats, budgets, versions := NewCategories(f.pool), NewBudgets(f.pool), NewVersions(f.pool)
	const workers = 8
	start := make(chan struct{})
	type result struct {
		category, budget uuid.UUID
		err              error
	}
	done := make(chan result, workers)
	for i := range workers {
		go func() {
			<-start
			c, err := cats.GetOrCreate(f.ctx, f.user, " Новая категория ")
			if err != nil {
				done <- result{err: err}
				return
			}
			b, err := budgets.Upsert(f.ctx, f.user, c.ID, f.month, int64(i+1))
			if err == nil {
				_, err = versions.Increment(f.ctx, f.user)
			}
			done <- result{c.ID, b.ID, err}
		}()
	}
	close(start)
	var first result
	for i := range workers {
		select {
		case got := <-done:
			if got.err != nil {
				t.Fatal(got.err)
			}
			if i == 0 {
				first = got
			} else if first != got {
				t.Fatal("different IDs for one category or budget")
			}
		case <-f.ctx.Done():
			t.Fatal(f.ctx.Err())
		}
	}
	v, err := versions.Get(f.ctx, f.user)
	if err != nil || v != workers {
		t.Fatal("lost update", v, err)
	}
}

func TestConcurrentBudgetLocks(t *testing.T) {
	for _, release := range []string{"commit", "rollback", "cancel waiter"} {
		t.Run(release, func(t *testing.T) {
			f := setup(t)
			scope := domain.BudgetScope{UserID: f.user, CategoryID: f.cat.ID, Month: f.month}
			holder, err := f.pool.Begin(f.ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Rollback(f.ctx)
			if err = (txLocks{holder}).LockBudgets(f.ctx, scope); err != nil {
				t.Fatal(err)
			}
			// There is no budget row for this scope yet.
			waiter, err := f.pool.Begin(f.ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer waiter.Rollback(f.ctx)
			pid := waiter.Conn().PgConn().PID()
			if pid == holder.Conn().PgConn().PID() {
				t.Fatal("expected independent connections")
			}
			others := []domain.BudgetScope{scope, scope, scope}
			others[0].Month = f.month.AddDate(0, 1, 0)
			others[1].CategoryID = uuid.New()
			others[2].UserID = uuid.New()
			if err = (txLocks{waiter}).LockBudgets(f.ctx, others...); err != nil {
				t.Fatal("independent scopes", err)
			}
			waitCtx, cancel := context.WithCancel(f.ctx)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- (txLocks{waiter}).LockBudgets(waitCtx, scope) }()
			// Observe PostgreSQL's actual wait graph before releasing the holder.
			tick := time.NewTicker(5 * time.Millisecond)
			defer tick.Stop()
			for {
				var waiting bool
				if err := f.pool.QueryRow(f.ctx, "SELECT $1::int = ANY(pg_blocking_pids($2::int))", holder.Conn().PgConn().PID(), pid).Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				if waiting {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("lock returned before release: %v", err)
				case <-tick.C:
				case <-f.ctx.Done():
					t.Fatal(f.ctx.Err())
				}
			}
			if _, err := NewTransactions(holder).Create(f.ctx, f.expense(70000, f.month)); err != nil {
				t.Fatal(err)
			}
			switch release {
			case "commit":
				err = holder.Commit(f.ctx)
			case "rollback":
				err = holder.Rollback(f.ctx)
			case "cancel waiter":
				cancel()
			}
			if err != nil {
				t.Fatal(err)
			}
			select {
			case err = <-done:
			case <-f.ctx.Done():
				t.Fatal(f.ctx.Err())
			}
			if release == "cancel waiter" {
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				// A separate READ COMMITTED statement sees the holder's final outcome.
				sum, err := NewTransactions(waiter).SumByCategoryAndMonth(f.ctx, f.user, f.cat.ID, f.month)
				want := int64(0)
				if release == "commit" {
					want = 70000
				}
				if err != nil || sum != want {
					t.Fatalf("sum after lock: %d, want %d, err=%v", sum, want, err)
				}
			}
		})
	}
}

func TestCancelWaitingExpense(t *testing.T) {
	f := setup(t)
	holder, err := f.pool.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(f.ctx)
	scope := domain.BudgetScope{UserID: f.user, CategoryID: f.cat.ID, Month: f.month}
	if err = (txLocks{holder}).LockBudgets(f.ctx, scope); err != nil {
		t.Fatal(err)
	}
	ledger := usecase.New(NewUnitOfWork(f.pool))
	key := uuid.New()
	input := usecase.CreateInput{CategoryName: f.cat.Name, Kind: "expense", AmountMinor: 1, Date: f.month, Key: &key}
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, _, err := ledger.CreateTransaction(ctx, f.user, input); done <- err }()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		if err := f.pool.QueryRow(f.ctx, "SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1::int=ANY(pg_blocking_pids(pid)))", holder.Conn().PgConn().PID()).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case <-ticker.C:
		case <-f.ctx.Done():
			t.Fatal(f.ctx.Err())
		case <-done:
			t.Fatal("expense did not wait")
		}
	}
	cancel()
	select {
	case err = <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("cancellation lost")
		}
	case <-f.ctx.Done():
		t.Fatal("expense did not cancel")
	}
	if err = holder.Rollback(f.ctx); err != nil {
		t.Fatal(err)
	}
	if _, replayed, err := ledger.CreateTransaction(f.ctx, f.user, input); err != nil || replayed {
		t.Fatal("cannot reuse canceled key")
	}
	if v, err := NewVersions(f.pool).Get(f.ctx, f.user); err != nil || v != 1 {
		t.Fatal("invalid version after cancellation")
	}
}

// Hold the uncommitted unique entry until PostgreSQL confirms that the
// competing INSERT is actually waiting. Exercise both outcomes of the holder.
func TestConcurrentCategoryInsert(t *testing.T) {
	for _, commit := range []bool{true, false} {
		t.Run(fmt.Sprintf("commit=%t", commit), func(t *testing.T) {
			f := setup(t)
			holder, err := f.pool.Begin(f.ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Rollback(f.ctx)
			first, err := NewCategories(holder).GetOrCreate(f.ctx, f.user, " Новая   категория ")
			if err != nil {
				t.Fatal(err)
			}
			waiter, err := f.pool.Begin(f.ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer waiter.Rollback(f.ctx)
			pid := waiter.Conn().PgConn().PID()
			type result struct {
				cat domain.Category
				err error
			}
			done := make(chan result, 1)
			go func() {
				c, err := NewCategories(waiter).GetOrCreate(f.ctx, f.user, "  нОВАЯ КАТЕГОРИЯ ")
				done <- result{c, err}
			}()
			tick := time.NewTicker(5 * time.Millisecond)
			defer tick.Stop()
			for {
				var blocked bool
				if err := f.pool.QueryRow(f.ctx, "SELECT $1::int=ANY(pg_blocking_pids($2::int))", holder.Conn().PgConn().PID(), pid).Scan(&blocked); err != nil {
					holder.Rollback(f.ctx)
					<-done
					t.Fatal(err)
				}
				if blocked {
					break
				}
				select {
				case <-done:
					t.Fatal("competing insert did not wait")
				case <-tick.C:
				}
			}
			if commit {
				err = holder.Commit(f.ctx)
			} else {
				err = holder.Rollback(f.ctx)
			}
			got := <-done
			if err != nil || got.err != nil || (first.ID == got.cat.ID) != commit || got.cat.ID == uuid.Nil {
				t.Fatal("incorrect unique conflict result")
			}
			if err := waiter.Commit(f.ctx); err != nil {
				t.Fatal(err)
			}
			saved, err := NewCategories(f.pool).GetByName(f.ctx, f.user, "новая категория")
			if err != nil || saved.ID != got.cat.ID || saved.Name != got.cat.Name {
				t.Fatal("different category persisted")
			}
			t.Logf("observed INSERT wait, holder committed=%t, category=%s", commit, saved.ID)
		})
	}
}
