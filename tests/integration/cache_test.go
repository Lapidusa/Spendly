//go:build integration

package integration_test

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

const cacheFrom, cacheTo = "2026-12-15", "2027-01-10"

// The host checks these exact HTTP IDs against both services' JSON logs.
func cacheEvidence(t *testing.T, step, host, id string) {
	t.Helper()
	f, err := os.OpenFile("/state/cache", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal("cache evidence file")
	}
	_, err = fmt.Fprintln(f, step, host, id)
	if f.Close() != nil || err != nil {
		t.Fatal("cache evidence write")
	}
}

func (a account) observed(t *testing.T, step, host, from, to string) reportResult {
	t.Helper()
	got, id := a.summaryAt(t, host, from, to)
	cacheEvidence(t, step, host, id)
	return got
}

func TestCacheFlow(t *testing.T) {
	p := testdb.Pool(t, "ledger", false)
	a, b := newAccount(t), newAccount(t)
	a.foreign, b.foreign = b.ID, a.ID
	seedSummary(t, a)
	const travel = "Транспорт"
	type totals struct{ version, income, expense, balance, limit, remaining, points int64 }
	v13 := totals{13, 230000, 125000, 105000, 200000, 125000, 3750}
	v14 := totals{14, 230000, 125000, 105000, 220000, 145000, 3409}
	v15 := totals{15, 230000, 126000, 104000, 220000, 144000, 3454}
	var prev reportResult
	check := func(step, host string, w totals) {
		t.Helper()
		a.version(t, p, w.version)
		r := a.observed(t, step, host, cacheFrom, cacheTo)
		if r.Budget == nil || len(r.Categories) != 4 || len(r.Months) != 2 {
			t.Fatal("missing cached breakdown", step)
		}
		got := totals{w.version, r.Income, r.Expense, r.Balance, r.Budget.Limit, r.Budget.Remaining, r.Budget.Usage}
		if got != w {
			t.Fatalf("step %s: got %+v expected %+v", step, got, w)
		}
		if prev.Income == r.Income && prev.Expense == r.Expense && prev.Budget.Limit == r.Budget.Limit && !reflect.DeepEqual(prev, r) {
			t.Fatal("breakdown changed", step)
		}
		if w.version >= 15 {
			jan := r.Categories[1].Months[1]
			if r.Categories[1].Name != travel || jan.Spent != 16000 || jan.Budget.Remaining != 34000 {
				t.Fatal("interval transport mismatch")
			}
		}
		prev = r
		t.Logf("cache control %s v%d %d/%d/%d limit=%d remaining=%d bp=%d", step, w.version, r.Income, r.Expense, r.Balance, r.Budget.Limit, r.Budget.Remaining, r.Budget.Usage)
	}
	check("first", "gateway", v13)
	check("repeat", "gateway2", v13)
	a.unchanged(t, p, monthBudget(travel, "2027-01", 30000), 200, "")
	check("same", "gateway", v13)
	a.expect(t, monthBudget(travel, "2027-01", 50000), 200, "")
	check("raise", "gateway2", v14)
	check("raised", "gateway", v14)
	key := uuid.NewString()
	op := dated(travel, "expense", "2027-01-09", 1000, key)
	a.expect(t, op, 201, "")
	check("expense", "gateway2", v15)
	if !a.unchanged(t, p, op, 200, "").Replayed {
		t.Fatal("not a replay")
	}
	check("replay", "gateway", v15)
	a.unchanged(t, p, dated(travel, "expense", "2027-01-09", 1001, key), 409, "IDEMPOTENCY_CONFLICT")
	check("conflict", "gateway2", v15)
	fail := a.unchanged(t, p, dated(travel, "expense", "2027-01-09", 30000, ""), 409, "BUDGET_EXCEEDED")
	if fail.Error.Details["spent_minor"] != 21000 || fail.Error.Details["remaining_minor"] != 29000 {
		t.Fatal("full month transport mismatch")
	}
	check("reject", "gateway", v15)
	jan := a.observed(t, "january", "gateway", "2027-01-01", "2027-01-31")
	if jan.Categories[1].Spent != 21000 || jan.Categories[1].Budget.Remaining != 29000 {
		t.Fatal("full January")
	}
	if !reflect.DeepEqual(jan, a.observed(t, "january2", "gateway2", "2027-01-01", "2027-01-31")) {
		t.Fatal("changed January")
	}
	check("return", "gateway2", v15)
	b.expect(t, dated(food, "expense", cacheFrom, 870000, ""), 201, "")
	if b.observed(t, "other", "gateway2", cacheFrom, cacheTo).Expense != 870000 {
		t.Fatal("owner isolation")
	}
	b.expect(t, dated(food, "expense", cacheFrom, 100, ""), 201, "")
	if b.observed(t, "other2", "gateway", cacheFrom, cacheTo).Expense != 870100 {
		t.Fatal("other owner stale")
	}
	check("isolated", "gateway", v15)
	a.expect(t, dated("Зарплата", "income", cacheTo, 5000, ""), 201, "")
	v16 := totals{16, 235000, 126000, 109000, 220000, 144000, 3454}
	check("income", "gateway2", v16)
	check("income2", "gateway", v16)
	a.expect(t, dated("Кафе", "expense", "2027-02-01", 300, ""), 201, "")
	v17 := v16
	v17.version++
	check("outside", "gateway", v17)
	check("outside2", "gateway2", v17)
}

const cacheIdentity = "/state/cache-owner.json"

func cacheOwner(t *testing.T) account {
	var saved identity
	data, err := os.ReadFile(cacheIdentity)
	if err != nil || json.Unmarshal(data, &saved) != nil {
		t.Fatal("cache owner session")
	}
	return account{saved, uuid.NewString()}
}
func verifyCacheExpense(t *testing.T, a account, step string, amount int64) {
	t.Helper()
	start := time.Now()
	s := a.observed(t, step, "gateway", cacheFrom, cacheTo)
	elapsed := time.Since(start)
	if s.Expense != amount || s.Balance != -amount || elapsed >= 2*time.Second {
		t.Fatal("wrong fallback or latency", step, elapsed)
	}
	t.Logf("cache availability %s HTTP 200 in %v", step, elapsed)
}
func TestCacheColdStart(t *testing.T) {
	a := newAccount(t)
	data, err := json.Marshal(a.identity)
	if err != nil || os.WriteFile(cacheIdentity, data, 0600) != nil {
		t.Fatal("cache owner session")
	}
	a.expect(t, expense(food, 100, ""), 201, "")
	verifyCacheExpense(t, a, "cold", 100)
	a.expect(t, budget(food, 100000), 201, "")
	a.checkBudget(t, "cold", "gateway", december, 100000)
}
func TestCacheWarm(t *testing.T) {
	a := cacheOwner(t)
	verifyCacheExpense(t, a, "warm", 100)
	verifyCacheExpense(t, a, "hot", 100)
	a.checkBudget(t, "warm", "gateway", december, 100000)
	a.checkBudget(t, "hot", "gateway2", december, 100000)
}
func TestCacheOffline(t *testing.T) {
	a := cacheOwner(t)
	verifyCacheExpense(t, a, "offline", 100)
	a.checkBudget(t, "offline", "gateway", december, 100000)
	a.expect(t, budget(food, 120000), 200, "")
	a.checkBudget(t, "updated", "gateway2", december, 120000)
	a.expect(t, expense(food, 100, ""), 201, "")
	other := newAccount(t)
	data, err := json.Marshal(other.identity)
	if err != nil || os.WriteFile("/state/offline-csv", data, 0600) != nil {
		t.Fatal("offline csv owner")
	}
	if got, _ := other.importCSV(t, "gateway2", csvHeader+"expense,123,2026-12-21,Food\n", 200); got.Imported != 1 {
		t.Fatal("CSV during Redis outage")
	}
	if other.summary(t, cacheFrom, cacheTo).Expense != 123 {
		t.Fatal("offline CSV report")
	}
	verifyCacheExpense(t, a, "updated", 200)
}
func TestCacheRestored(t *testing.T) {
	a := cacheOwner(t)
	verifyCacheExpense(t, a, "restored", 200)
	verifyCacheExpense(t, a, "restored2", 200)
	a.checkBudget(t, "restored", "gateway", december, 120000)
	a.checkBudget(t, "restoredHit", "gateway2", december, 120000)
	var other account
	data, err := os.ReadFile("/state/offline-csv")
	if err != nil || json.Unmarshal(data, &other.identity) != nil || other.summary(t, cacheFrom, cacheTo).Expense != 123 {
		t.Fatal("CSV after Redis recovery")
	}
	t.Log("CSV import with Redis stopped, updated report verified after recovery")
}
func TestCacheBeforeDBStop(t *testing.T) {
	verifyCacheExpense(t, cacheOwner(t), "beforedb", 200)
	a := cacheOwner(t)
	a.expect(t, get(december), 200, "")
	a.checkBudget(t, "beforedb", "gateway2", december, 120000)
}
func TestCacheDBOffline(t *testing.T) {
	cacheOwner(t).expect(t, get(reportPath+cacheFrom+"&to="+cacheTo), 503, "SERVICE_UNAVAILABLE")
	a := cacheOwner(t)
	a.expect(t, get(december), 503, "SERVICE_UNAVAILABLE")
	a.importCSV(t, "gateway", csvHeader+"expense,123,2026-12-21,Food\n", 503)
	a.expect(t, get("transactions/export.csv"), 503, "SERVICE_UNAVAILABLE")
	t.Log("cache PostgreSQL offline: HTTP 503 with warm Redis")
}
func TestCacheDBRestored(t *testing.T) {
	verifyCacheExpense(t, cacheOwner(t), "afterdb", 200)
	cacheOwner(t).expect(t, get(december), 200, "")
}
