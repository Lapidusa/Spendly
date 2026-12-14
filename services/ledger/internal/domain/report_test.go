package domain

import (
	"errors"
	"math"
	"testing"
)

func TestBasisPoints(t *testing.T) {
	for _, tc := range []struct{ n, d, want int64 }{
		{1, 3, 3333}, {2, 3, 6666}, {0, 0, 0}, {1, 0, 0}, {math.MaxInt64, math.MaxInt64, 10000}, {75000, 200000, 3750},
	} {
		got, err := BasisPoints(tc.n, tc.d)
		if err != nil || got != tc.want {
			t.Fatalf("%d/%d got %d %v", tc.n, tc.d, got, err)
		}
	}
	if _, err := BasisPoints(math.MaxInt64, 1); !errors.Is(err, ErrAmountOverflow) {
		t.Fatal("percentage overflow")
	}
}

func TestReportTotals(t *testing.T) {
	for _, tc := range []struct {
		name             string
		pairs            []ReportPair
		covered, balance int64
		budget           *BudgetUsage
	}{
		{"no budget", []ReportPair{{Spent: 15, Income: 1}}, 0, -14, nil},
		{"exhausted", []ReportPair{{Spent: 15, Limit: 15}}, 15, -15, &BudgetUsage{15, 0, 10000}},
		{"only budget", []ReportPair{{Limit: 25}}, 0, 0, &BudgetUsage{25, 25, 0}},
		{"partial coverage", []ReportPair{{Limit: 100000, Spent: 60000}, {Spent: 40000}, {Limit: 50000}, {Limit: 30000, Spent: 15000}, {Limit: 20000}, {Spent: 10000}, {Income: 230000}}, 75000, 105000, &BudgetUsage{200000, 125000, 3750}},
		{"max", []ReportPair{{Limit: math.MaxInt64, Spent: math.MaxInt64}}, math.MaxInt64, -math.MaxInt64, &BudgetUsage{math.MaxInt64, 0, 10000}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var totals Totals
			for _, p := range tc.pairs {
				if err := totals.Add(p); err != nil {
					t.Fatal(err)
				}
			}
			got, err := totals.Report()
			if err != nil || totals.Covered != tc.covered || got.Balance != tc.balance || (got.Budget == nil) != (tc.budget == nil) || got.Budget != nil && *got.Budget != *tc.budget {
				t.Fatal("totals", totals, got, err)
			}
		})
	}
}

func TestReportBoundaries(t *testing.T) {
	for _, date := range []string{"0001-01-01", "0001-01-02", "2028-02-29", "9999-12-31"} {
		if _, err := ReportDate(date); err != nil {
			t.Fatal(date)
		}
	}
	for _, date := range []string{"", "0000-01-01", "2027-02-29", "2027-1-01", "10000-01-01"} {
		if _, err := ReportDate(date); !errors.Is(err, ErrInvalidDate) {
			t.Fatal(date)
		}
	}
}
