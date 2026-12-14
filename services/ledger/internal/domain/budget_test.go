package domain

import (
	"errors"
	"math"
	"testing"
)

func TestExpenseBoundary(t *testing.T) {
	for _, tc := range []struct {
		limit, spent, amount int64
		want                 error
	}{
		{0, 0, 1, ErrBudgetState}, {1, -1, 1, ErrBudgetState}, {1, 2, 1, ErrBudgetState},
		{1, 0, 0, ErrInvalidAmount}, {math.MaxInt64, 1, math.MaxInt64 - 1, nil}, {100000, 70000, 30000, nil},
	} {
		if err := (Budget{LimitMinor: tc.limit}).CheckExpense(tc.spent, tc.amount); !errors.Is(err, tc.want) {
			t.Fatalf("%v: %v", tc, err)
		}
	}
	for _, spent := range []int64{1, math.MaxInt64} {
		err := (Budget{LimitMinor: math.MaxInt64}).CheckExpense(spent, math.MaxInt64)
		var e *BudgetExceeded
		if !errors.As(err, &e) || e.RemainingMinor != math.MaxInt64-spent || e.RequestedMinor != math.MaxInt64 || e.SpentMinor != spent || e.LimitMinor != math.MaxInt64 {
			t.Fatal("overflow or wrong budget detail")
		}
	}
}
