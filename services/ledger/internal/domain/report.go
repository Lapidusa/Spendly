package domain

import (
	"math"
	"math/big"
	"time"

	"github.com/google/uuid"
)

// A period boundary is explicit. Unlike a missing transaction date,
// "0001-01-01" is a valid lower or upper bound.
func ReportDate(s string) (time.Time, error) {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil || d.Year() < 1 {
		return time.Time{}, ErrInvalidDate
	}
	return d, nil
}

// ReportPair is one owner's single category and month. Only activity
// inside the selected dates is counted. A zero limit denotes no budget.
type ReportPair struct {
	CategoryID           uuid.UUID
	Name, Canonical      string
	Month                time.Time
	Income, Spent, Limit int64
}

// Totals keeps covered spending separate even for a category that has
// a budget in only some months.
type Totals struct{ Income, Spent, Limit, Covered int64 }

func (t *Totals) Add(p ReportPair) error {
	if p.Income < 0 || p.Spent < 0 || p.Limit < 0 {
		return ErrBudgetState
	}
	// All inputs are nonnegative. Check before adding. Covered is bounded by
	// Spent, and differences of two nonnegative int64 amounts always fit.
	if p.Income > math.MaxInt64-t.Income || p.Spent > math.MaxInt64-t.Spent || p.Limit > math.MaxInt64-t.Limit {
		return ErrAmountOverflow
	}
	t.Income += p.Income
	t.Spent += p.Spent
	t.Limit += p.Limit
	if p.Limit > 0 {
		t.Covered += p.Spent
	}
	return nil
}

func BasisPoints(amount, total int64) (int64, error) {
	if amount < 0 || total < 0 {
		return 0, ErrBudgetState
	}
	if total == 0 {
		return 0, nil
	}
	var points big.Int
	points.Mul(big.NewInt(amount), big.NewInt(10000))
	points.Quo(&points, big.NewInt(total))
	if !points.IsInt64() {
		return 0, ErrAmountOverflow
	}
	return points.Int64(), nil
}

type BudgetUsage struct{ Limit, Remaining, UsageBasisPoints int64 }
type ReportTotals struct {
	Income, Spent, Balance int64
	Budget                 *BudgetUsage
}

func (t Totals) Report() (ReportTotals, error) {
	result := ReportTotals{Income: t.Income, Spent: t.Spent, Balance: t.Income - t.Spent}
	if t.Limit > 0 {
		points, err := BasisPoints(t.Covered, t.Limit)
		if err != nil {
			return ReportTotals{}, err
		}
		result.Budget = &BudgetUsage{Limit: t.Limit, Remaining: t.Limit - t.Covered, UsageBasisPoints: points}
	}
	return result, nil
}
