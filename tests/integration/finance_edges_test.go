//go:build integration

package integration_test

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

func TestFinanceEdges(t *testing.T) {
	p := testdb.Pool(t, "ledger", false)
	a := newAccount(t)
	for _, c := range []call{get("transactions?category_id=" + uuid.NewString()), get("transactions?to=2025-01-01"), get(december)} {
		if len(a.unchanged(t, p, c, 200, "").Items) != 0 {
			t.Fatal("empty result expected")
		}
	}
	a.unchanged(t, p, budget(strings.Repeat("я", 101), 1), 400, "VALIDATION_ERROR")
	raw := expense(food, 50000, "")
	x := a.expect(t, raw, 201, "")
	y := a.expect(t, raw, 201, "")
	if x.ID == y.ID || x.Description != nil {
		t.Fatal("unkeyed transactions merged")
	}
	a.unchanged(t, p, budget(food, 99999), 409, "LIMIT_BELOW_SPENT")
	a.expect(t, budget(food, 100000), 201, "")
	income := expense(food, math.MaxInt64, "")
	income.body = strings.Replace(income.body, "expense", "income", 1)
	credit := a.expect(t, income, 201, "")
	if credit.Amount != math.MaxInt64 || credit.Kind != "income" {
		t.Fatal("income precision")
	}
	if a.unchanged(t, p, expense(food, 1, ""), 409, "BUDGET_EXCEEDED").Error.Details["spent_minor"] != 100000 {
		t.Fatal("income changed spending")
	}
	leap := expense(food, 1, uuid.NewString())
	leap.body = strings.Replace(leap.body, "2026-12-31", "2028-02-29", 1)
	leap.body = strings.Replace(leap.body, "}", `,"description":""}`, 1)
	feb := a.expect(t, leap, 201, "")
	if feb.Day != "2028-02-29" || feb.Description == nil || *feb.Description != "" {
		t.Fatal("leap day or empty description")
	}
	leap.body = strings.Replace(leap.body, `,"description":""`, "", 1)
	a.unchanged(t, p, leap, 409, "IDEMPOTENCY_CONFLICT")
	if rows := a.expect(t, get("transactions?from=2028-02-29&to=2028-02-29&category_id="+feb.CategoryID), 200, "").Items; len(rows) != 1 || rows[0].ID != feb.ID {
		t.Fatal("inclusive date filter")
	}
	a.expect(t, budget("Max", math.MaxInt64), 201, "")
	a.expect(t, expense("Max", math.MaxInt64, ""), 201, "")
	a.unchanged(t, p, expense("Max", 1, ""), 409, "BUDGET_EXCEEDED")
	a.expect(t, expense("Overflow", math.MaxInt64, ""), 201, "")
	a.expect(t, expense("Overflow", 1, ""), 201, "")
	a.unchanged(t, p, budget("Overflow", math.MaxInt64), 400, "OUT_OF_RANGE")
	a.version(t, p, 9)

	// Force a real UPDATE overflow in the last statement of each unit of work.
	if _, err := p.Exec(t.Context(), "UPDATE report_versions SET version=$2 WHERE user_id=$1", a.ID, int64(math.MaxInt64)); err != nil {
		t.Fatal("cannot install rollback fixture")
	}
	bad := expense("rollback", 5, uuid.NewString())
	bad.body = strings.Replace(bad.body, "}", `,"description":"private-finance-marker"}`, 1)
	a.unchanged(t, p, bad, 500, "INTERNAL_ERROR")
	a.unchanged(t, p, budget("rollback", 1), 500, "INTERNAL_ERROR")
	t.Log("MaxInt64 preserved, aggregate overflow 400, Increment failure 500 rolled back both writes and categories")
}

func TestExpenseMonthBounds(t *testing.T) {
	a := newAccount(t)
	for _, day := range []string{"0001-01-02", "9999-12-31"} {
		month := day[:7]
		b := budget(food, 1)
		b.body = strings.Replace(b.body, "2026-12", month, 1)
		a.expect(t, b, 201, "")
		c := expense(food, 1, "")
		c.body = strings.Replace(c.body, "2026-12-31", day, 1)
		if saved := a.expect(t, c, 201, ""); saved.Day != day {
			t.Fatal("calendar day changed")
		}
		a.expect(t, c, 409, "BUDGET_EXCEEDED")
		if list := a.expect(t, get("budgets?month="+month), 200, ""); len(list.Items) != 1 || list.Items[0].Month != month {
			t.Fatal("calendar month changed")
		}
	}
	a.version(t, testdb.Pool(t, "ledger", false), 4)
}

func TestFinanceReadback(t *testing.T) {
	a := newAccount(t)
	p := testdb.Pool(t, "ledger", false)
	c := expense("  Новый   РАЗДЕЛ ", 1, uuid.NewString())
	c.body = strings.Replace(c.body, "2026-12-31", "2026-12-15", 1)
	// Discard the first completed response. Recover the identity solely from
	// storage and the repeat, without simulating a connection failure at COMMIT.
	if _, err := a.send(t.Context(), "gateway", c); err != nil {
		t.Fatal("first request failed")
	}
	var savedID string
	if err := p.QueryRow(t.Context(), "SELECT id::text FROM transactions WHERE user_id=$1", a.ID).Scan(&savedID); err != nil {
		t.Fatal("missing initial write")
	}
	c.body = strings.Replace(c.body, "  Новый   РАЗДЕЛ ", "новый раздел", 1)
	replay := a.unchanged(t, p, c, 200, "")
	if replay.ID != savedID || !replay.Replayed {
		t.Fatal("lost response replay mismatch")
	}
	for _, edit := range [][2]string{{"2026-12-15", "2026-12-16"}, {"expense", "income"}, {"}", `,"description":"changed"}`}} {
		changed := c
		changed.body = strings.Replace(c.body, edit[0], edit[1], 1)
		a.unchanged(t, p, changed, 409, "IDEMPOTENCY_CONFLICT")
	}
	a.version(t, p, 1)
	t.Logf("discarded response, replay 200, date/kind/description conflicts 409, v1, transaction=%s", savedID)
	ids := []string{savedID}
	c.key = ""
	for range 100 {
		ids = append(ids, a.expect(t, c, 201, "").ID)
	}
	slices.Sort(ids)
	slices.Reverse(ids)
	if len(slices.Compact(slices.Clone(ids))) != 101 {
		t.Fatal("duplicate transaction UUID")
	}
	route := purchases + "&category_id=" + replay.CategoryID
	for _, size := range []int{50, 100} {
		path := fmt.Sprintf("%s&limit=%d", route, size)
		next := path
		for start := 0; start < len(ids); start += size {
			page := a.expect(t, get(next), 200, "")
			end := min(start+size, len(ids))
			if len(page.Items) != end-start || (page.Next == nil) != (end == len(ids)) {
				t.Fatal("incorrect page size or termination")
			}
			for i, item := range page.Items {
				if item.ID != ids[start+i] || item.Day != "2026-12-15" {
					t.Fatal("incorrect same-day order")
				}
			}
			if page.Next != nil {
				next = path + "&cursor=" + *page.Next
			}
		}
	}
	a.version(t, p, 101)
	first := a.expect(t, get(route+"&limit=50"), 200, "")
	cursor := "&cursor=" + *first.Next
	a.expect(t, get(purchases+cursor), 400, "VALIDATION_ERROR")
	a.expect(t, get(route+cursor+"x"), 400, "VALIDATION_ERROR")
	for _, day := range []string{"2026-12-16", "2026-12-14"} {
		inserted := c
		inserted.body = strings.Replace(c.body, "2026-12-15", day, 1)
		a.expect(t, inserted, 201, "")
	}
	rest := a.expect(t, get(route+"&limit=100"+cursor), 200, "")
	if len(rest.Items) != 52 || rest.Items[51].Day != "2026-12-14" || rest.Next != nil {
		t.Fatal("unexpected inserts around keyset boundary")
	}
	for i, row := range rest.Items[:51] {
		if row.ID != ids[50+i] {
			t.Fatal("shifted cursor")
		}
	}
	a.version(t, p, 103)
	t.Log("101 same-day UUIDs match for limits 50 and 100; only later page includes newly inserted earlier day")
}

func TestBudgetWriteDeadline(t *testing.T) {
	a := newAccount(t)
	p := testdb.Pool(t, "ledger", false)
	b := a.expect(t, budget(food, 10), 201, "")
	tx, err := p.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if tag, err := tx.Exec(t.Context(), "SELECT id FROM budgets WHERE user_id=$1 AND id=$2 FOR UPDATE", a.ID, b.ID); err != nil || tag.RowsAffected() != 1 {
		t.Fatal("could not lock budget")
	}
	a.unchanged(t, p, budget(food, 20), 504, "DEADLINE_EXCEEDED")
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	a.version(t, p, 1)
	a.expect(t, budget(food, 20), 200, "")
	a.version(t, p, 2)
}
