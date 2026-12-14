//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

func compete(t *testing.T, a account, left, right call) [2]financeResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	type reply struct {
		index int
		value financeResult
		err   error
	}
	start := make(chan struct{})
	ready := make(chan struct{}, 2)
	out := make(chan reply, 2)
	for i, c := range []call{left, right} {
		go func() {
			ready <- struct{}{}
			<-start
			value, err := a.send(ctx, []string{"gateway", "gateway2"}[i], c)
			out <- reply{i, value, err}
		}()
	}
	<-ready
	<-ready
	close(start)
	var responses [2]financeResult
	for range 2 {
		select {
		case r := <-out:
			if r.err != nil {
				t.Fatal("concurrent HTTP request failed", r.err)
			}
			responses[r.index] = r.value
		case <-ctx.Done():
			t.Fatal("concurrent requests timed out")
		}
	}
	return responses
}

func TestFinanceRaces(t *testing.T) {
	p := testdb.Pool(t, "ledger", false)
	a := newAccount(t)
	var evidence strings.Builder
	var version int64
	for repeat := 1; repeat <= 3; repeat++ {
		for _, mode := range []string{"two-expenses", "replay", "key-conflict", "first-budget", "lower-budget"} {
			name := fmt.Sprintf("%s-%d", mode, repeat)
			initial := 100000
			if mode == "first-budget" {
				initial = 0
			} else {
				a.expect(t, budget(name, 100000), 201, "")
				version++
			}
			if version > 0 {
				a.version(t, p, version)
			}
			left := expense(name, 70000, uuid.NewString())
			right := expense(name, 70000, uuid.NewString())
			switch mode {
			case "replay":
				right = left
			case "key-conflict":
				right = expense(name, 60000, left.key)
			case "first-budget", "lower-budget":
				left = budget(name, 50000)
			}
			pair := compete(t, a, left, right)
			x, y := pair[0], pair[1]
			fmt.Fprintf(&evidence, "%s\t%d\t%s\t%s\t%s\t%s\n", mode, repeat, x.RequestID, y.RequestID, left.key, right.key)
			if x.Status != 201 && y.Status == 201 && mode != "first-budget" && mode != "lower-budget" {
				x, y = y, x
			}
			expectedLimit, rows, total := initial, 1, 70000
			var code string
			switch mode {
			case "two-expenses":
				code = "BUDGET_EXCEEDED"
			case "replay":
				if x.Status != 201 || y.Status != 200 || x.ID != y.ID || x.Replayed || !y.Replayed {
					t.Fatal("same-key race did not replay")
				}
			case "key-conflict":
				code = "IDEMPOTENCY_CONFLICT"
				if pair[1].Status == 201 {
					total = 60000
				}
			case "first-budget", "lower-budget":
				if x.Status == 409 {
					code = "LIMIT_BELOW_SPENT"
					x, y = y, x
				} else {
					code = "BUDGET_EXCEEDED"
					expectedLimit, rows, total = 50000, 0, 0
				}
			}
			if code != "" {
				success := 201
				if mode == "lower-budget" && code == "BUDGET_EXCEEDED" {
					success = 200
				}
				if x.Status != success || y.Status != 409 || y.Error.Code != code {
					t.Fatalf("%s: got HTTP %d/%d %s", name, x.Status, y.Status, y.Error.Code)
				}
			}
			version++
			a.version(t, p, version)
			var gotRows, gotTotal, gotLimit int
			var savedID string
			err := p.QueryRow(t.Context(), `SELECT count(t.id),coalesce(sum(t.amount_minor),0)::bigint,coalesce(max(b.limit_minor),0),coalesce(min(t.id::text),'')
    FROM categories c LEFT JOIN transactions t ON (t.user_id,t.category_id)=(c.user_id,c.id)
    LEFT JOIN budgets b ON (b.user_id,b.category_id)=(c.user_id,c.id) AND b.month='2026-12-01'
    WHERE c.user_id=$1 AND c.name=$2`, a.ID, name).Scan(&gotRows, &gotTotal, &gotLimit, &savedID)
			if err != nil || gotRows != rows || gotTotal != total || gotLimit != expectedLimit || rows == 1 && savedID != x.ID {
				t.Fatalf("%s: incorrect final state %d %d %d", name, gotRows, gotTotal, gotLimit)
			}
			t.Logf("%s HTTP %d/%d %s limit %d -> %d, rows=%d sum=%d v%d object=%s", name, pair[0].Status, pair[1].Status, code, initial, gotLimit, gotRows, gotTotal, version, x.ID)
		}
	}
	if os.WriteFile("/state/dispatch", []byte(evidence.String()), 0600) != nil {
		t.Fatal("cannot store dispatch evidence")
	}
}
