//go:build integration

package integration_test

import (
	"math"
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
