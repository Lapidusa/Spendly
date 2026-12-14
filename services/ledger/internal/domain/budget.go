package domain

import "errors"

var (
	ErrLimitBelowSpent    = errors.New("limit below spent")
	ErrInvalidTransaction = errors.New("invalid transaction")
	ErrBudgetState        = errors.New("inconsistent budget state")
)

type BudgetExceeded struct {
	LimitMinor, SpentMinor, RemainingMinor, RequestedMinor int64
}

func (*BudgetExceeded) Error() string { return "budget exceeded" }

func (b Budget) CheckExpense(spent, amount int64) error {
	if b.LimitMinor <= 0 || spent < 0 || spent > b.LimitMinor {
		return ErrBudgetState
	}
	if amount <= 0 {
		return ErrInvalidAmount
	}
	remaining := b.LimitMinor - spent
	if amount > remaining {
		return &BudgetExceeded{LimitMinor: b.LimitMinor, SpentMinor: spent, RemainingMinor: remaining, RequestedMinor: amount}
	}
	return nil
}
