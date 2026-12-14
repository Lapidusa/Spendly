//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

func TestCSVConcurrency(t *testing.T) {
	p := testdb.Pool(t, "ledger", false)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	for _, both := range []bool{false, true} {
		a := newAccount(t)
		a.expect(t, budget(food, 100000), 201, "")
		key := uuid.NewString()
		data := "kind,amount_minor,occurred_on,category_name,idempotency_key\nexpense,70000,2026-12-15," + food + "," + key + "\n"
		start := make(chan struct{})
		type result struct {
			accepted, replayed, rejected int
			err                          error
		}
		done := make(chan result, 2)
		load := func(host string) {
			<-start
			out, _, err := a.sendCSV(ctx, host, strings.NewReader(data), 200)
			if out.Rejected != 0 && (len(out.Errors) != 1 || out.Errors[0].Code != "BUDGET_EXCEEDED") {
				err = fmt.Errorf("wrong CSV conflict")
			}
			done <- result{out.Imported, out.Replayed, out.Rejected, err}
		}
		go load("gateway")
		if both {
			go load("gateway2")
		} else {
			go func() {
				<-start
				got, err := a.send(ctx, "gateway2", expense(food, 70000, uuid.NewString()))
				switch {
				case err == nil && got.Status == 201:
					done <- result{accepted: 1}
				case err == nil && got.Status == 409 && got.Error.Code == "BUDGET_EXCEEDED":
					done <- result{rejected: 1}
				default:
					done <- result{err: fmt.Errorf("unexpected POST result %d", got.Status)}
				}
			}()
		}
		close(start)
		x, y := <-done, <-done
		if x.err != nil || y.err != nil || x.accepted+y.accepted != 1 || (both && x.replayed+y.replayed != 1) || (!both && x.rejected+y.rejected != 1) {
			t.Fatal("concurrent CSV outcomes", x.err, y.err)
		}
		a.version(t, p, 2)
		if rows, _, _ := a.exportCSV(t, "gateway", ""); len(rows) != 1 || rows[0][1] != "70000" {
			t.Fatal("duplicate purchase")
		}
	}
	t.Log("CSV vs POST and CSV vs CSV: one 70000 commit, v2 each")
	testPartialCancel(t)
}

// The third row attempts to insert a category held by an independent transaction.
// Observe its actual wait in PostgreSQL before canceling the HTTP request.
func testPartialCancel(t *testing.T) {
	a := newAccount(t)
	p := testdb.Pool(t, "ledger", false)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	tx, err := p.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(ctx, "INSERT INTO categories(user_id,name,normalized_name) VALUES($1,'Blocked','blocked')", a.ID); err != nil {
		t.Fatal("lock fixture")
	}
	data := strings.TrimSpace(csvHeader) + ",idempotency_key\n"
	for _, name := range []string{"One", "Two", "Blocked", "Four"} {
		data += "expense,100,2026-12-15," + name + "," + uuid.NewString() + "\n"
	}
	wait := func(blocked bool) {
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			var active bool
			if err := p.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1::int=ANY(pg_blocking_pids(pid)))", int(tx.Conn().PgConn().PID())).Scan(&active); err != nil {
				t.Fatal("wait query")
			}
			if active == blocked {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatal("CSV lock wait", blocked)
			case <-tick.C:
			}
		}
	}
	call, stop := context.WithCancel(ctx)
	defer stop()
	finished := make(chan error, 1)
	go func() { _, _, err := a.sendCSV(call, "gateway", strings.NewReader(data), 200); finished <- err }()
	wait(true)
	a.version(t, p, 2)
	stop()
	if <-finished == nil {
		t.Fatal("canceled request succeeded")
	}
	wait(false)
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal("unlock")
	}
	a.version(t, p, 2)
	retried, _ := a.importCSV(t, "gateway2", data, 200)
	if retried.Imported != 2 || retried.Replayed != 2 || retried.Rejected != 0 {
		t.Fatal("partial retry")
	}
	a.version(t, p, 4)
	t.Log("CSV cancellation: 2 commits, blocked writer released, keyed retry imported=2 replayed=2 version=4")
}
