//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

func budgetEvidence(t *testing.T, step, host, id string) {
	t.Helper()
	f, err := os.OpenFile("/state/budgets", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal("budget evidence file")
	}
	_, err = fmt.Fprintln(f, step, host, id)
	if f.Close() != nil || err != nil {
		t.Fatal("budget evidence write")
	}
}

func (a account) financeAt(t *testing.T, host string, c call, status int) financeResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	got, err := a.send(ctx, host, c)
	if err != nil || got.Status != status {
		t.Fatalf("%s HTTP %d expected %d, transport failure=%t", host, got.Status, status, err != nil)
	}
	return got
}

func (a account) checkBudget(t *testing.T, step, host, path string, limit int64) []record {
	t.Helper()
	got := a.financeAt(t, host, get(path), 200)
	if limit == 0 {
		if got.Items == nil || len(got.Items) != 0 {
			t.Fatal("expected empty array", step)
		}
	} else if len(got.Items) != 1 || got.Items[0].Limit != limit || got.Items[0].Category != food || got.Items[0].Month != "2026-12" {
		t.Fatal("wrong budget", step)
	}
	budgetEvidence(t, step, host, got.RequestID)
	return got.Items
}

func TestBudgetCacheFlow(t *testing.T) {
	p := testdb.Pool(t, "ledger", false)
	a, b := newAccount(t), newAccount(t)
	a.foreign, b.foreign = b.ID, a.ID
	ctx := t.Context()
	verify := func(step, host string, version, limit int64) []record {
		t.Helper()
		var v int64
		if p.QueryRow(ctx, "SELECT COALESCE((SELECT version FROM report_versions WHERE user_id=$1),0)", a.ID).Scan(&v) != nil || v != version {
			t.Fatal("version mismatch", step, v)
		}
		rows := a.checkBudget(t, step, host, december, limit)
		t.Logf("budget control %s %s v%d limit=%d", step, host, v, limit)
		return rows
	}
	verify("empty", "gateway", 0, 0)
	verify("emptyHit", "gateway2", 0, 0)
	a.expect(t, budget(food, 100000), 201, "")
	first := verify("created", "gateway2", 1, 100000)
	if !reflect.DeepEqual(first, verify("createdHit", "gateway", 1, 100000)) {
		t.Fatal("cache field loss")
	}
	a.unchanged(t, p, budget(food, 100000), 200, "")
	if !reflect.DeepEqual(first, verify("same", "gateway", 1, 100000)) {
		t.Fatal("same limit changed response")
	}
	a.financeAt(t, "gateway2", budget(food, 120000), 200)
	raised := verify("raised", "gateway", 2, 120000)
	if !reflect.DeepEqual(raised, verify("raisedHit", "gateway2", 2, 120000)) {
		t.Fatal("changed budget response")
	}
	op := expense(food, 25000, uuid.NewString())
	a.expect(t, op, 201, "")
	verify("expense", "gateway2", 3, 120000)
	if !a.unchanged(t, p, op, 200, "").Replayed {
		t.Fatal("missing replay")
	}
	verify("replay", "gateway", 3, 120000)
	a.unchanged(t, p, budget(food, 20000), 409, "LIMIT_BELOW_SPENT")
	verify("reject", "gateway2", 3, 120000)

	const jan = "budgets?month=2027-01"
	a.checkBudget(t, "january", "gateway", jan, 0)
	a.checkBudget(t, "januaryHit", "gateway2", jan, 0)
	b.expect(t, budget(food, 70000), 201, "")
	b.checkBudget(t, "other", "gateway2", december, 70000)
	b.checkBudget(t, "otherHit", "gateway", december, 70000)
	b.expect(t, budget(food, 71000), 200, "")
	b.checkBudget(t, "otherRaised", "gateway", december, 71000)
	verify("isolated", "gateway", 3, 120000)
	account{foreign: a.ID}.expect(t, get(december), 401, "UNAUTHENTICATED")
	a.expect(t, get("budgets?month=2026-13"), 400, "VALIDATION_ERROR")
	var spent, limit int64
	if p.QueryRow(ctx, `SELECT sum(t.amount_minor)::bigint,b.limit_minor FROM transactions t JOIN budgets b
 ON t.category_id=b.category_id AND t.user_id=b.user_id WHERE t.user_id=$1 AND t.kind='expense'
 AND b.month='2026-12-01' AND t.transaction_date BETWEEN '2026-12-01' AND '2026-12-31' GROUP BY b.limit_minor`, a.ID).Scan(&spent, &limit) != nil || spent != 25000 || limit != 120000 {
		t.Fatal("SQL totals")
	}
	r := a.observed(t, "budgetSummary", "gateway", "2026-12-01", "2026-12-31")
	if r.Budget == nil || r.Expense != spent || r.Budget.Limit != limit || r.Budget.Remaining != 95000 || r.Budget.Usage != 2083 ||
		!reflect.DeepEqual(r, a.observed(t, "budgetSummaryHit", "gateway2", "2026-12-01", "2026-12-31")) {
		t.Fatal("report mismatch")
	}
	t.Log("budget report SQL=HTTP expense=25000 limit=120000 remaining=95000 bp=2083")

	// Fill a fresh key through a real CSV write, without changing the limit.
	a.importCSV(t, "gateway", csvHeader+"income,1,2026-12-10,Other\n", 200)
	verify("csv", "gateway", 4, 120000)
	client := redis.NewClient(&redis.Options{Addr: "redis:6379", Password: os.Getenv("REDIS_PASSWORD"), MaxRetries: -1})
	defer client.Close()
	key := "spendly-test:budgets:all:v1:" + a.ID + ":2026-12:4:first"
	wait, cancel := context.WithTimeout(ctx, 14*time.Second)
	defer cancel()
	ttl := func() time.Duration {
		d, err := client.PTTL(wait, key).Result()
		if err != nil {
			t.Fatal("PTTL failed")
		}
		return d
	}
	until := func(want func(time.Duration) bool) {
		tick := time.NewTicker(30 * time.Millisecond)
		defer tick.Stop()
		for !want(ttl()) {
			select {
			case <-wait.Done():
				t.Fatal("TTL timeout")
			case <-tick.C:
			}
		}
	}
	initial := ttl()
	if initial <= 0 || initial > 10*time.Second {
		t.Fatal("bad TTL", initial)
	}
	until(func(d time.Duration) bool { return d <= initial-200*time.Millisecond })
	verify("csvHit", "gateway2", 4, 120000)
	hit := ttl()
	if hit <= 0 || hit > initial-200*time.Millisecond {
		t.Fatal("TTL extended")
	}
	until(func(d time.Duration) bool { return d == -2*time.Nanosecond })
	verify("expired", "gateway2", 4, 120000)
	refill := ttl()
	if refill <= 0 || refill > 10*time.Second {
		t.Fatal("refill TTL")
	}
	verify("refill", "gateway", 4, 120000)
	t.Logf("budget PTTL ms SET=%d HIT=%d expired=-2 refill=%d", initial.Milliseconds(), hit.Milliseconds(), refill.Milliseconds())
}
