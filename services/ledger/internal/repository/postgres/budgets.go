package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

const budgetFields = "id,user_id,category_id,month,limit_minor,created_at,updated_at"

func (r *Budgets) Upsert(ctx context.Context, user, category uuid.UUID, month time.Time, limit int64) (domain.Budget, error) {
	month, err := domain.Month(month)
	if err != nil {
		return domain.Budget{}, err
	}
	if limit <= 0 {
		return domain.Budget{}, domain.ErrInvalidAmount
	}
	return one[domain.Budget](ctx, r.db, domain.ErrBudgetNotFound, `INSERT INTO public.budgets(user_id,category_id,month,limit_minor)
 VALUES($1,$2,$3,$4) ON CONFLICT ON CONSTRAINT budgets_owner_category_month
 DO UPDATE SET limit_minor=EXCLUDED.limit_minor, updated_at=clock_timestamp() RETURNING `+budgetFields, user, category, month, limit)
}
func (r *Budgets) GetByID(ctx context.Context, user, id uuid.UUID) (domain.Budget, error) {
	return one[domain.Budget](ctx, r.db, domain.ErrBudgetNotFound, "SELECT "+budgetFields+" FROM public.budgets WHERE user_id=$1 AND id=$2", user, id)
}
func (r *Budgets) GetByCategoryAndMonth(ctx context.Context, user, category uuid.UUID, month time.Time) (domain.Budget, error) {
	month, err := domain.Month(month)
	if err != nil {
		return domain.Budget{}, err
	}
	return one[domain.Budget](ctx, r.db, domain.ErrBudgetNotFound, "SELECT "+budgetFields+" FROM public.budgets WHERE user_id=$1 AND category_id=$2 AND month=$3", user, category, month)
}
func (r *Budgets) ListByUser(ctx context.Context, user uuid.UUID) ([]domain.Budget, error) {
	return many[domain.Budget](ctx, r.db, "SELECT "+budgetFields+" FROM public.budgets WHERE user_id=$1 ORDER BY month,category_id", user)
}
func (r *Budgets) ListByPeriod(ctx context.Context, user uuid.UUID, from, to time.Time) ([]domain.Budget, error) {
	from, err := domain.Month(from)
	if err != nil {
		return nil, err
	}
	to, err = domain.Month(to)
	if err != nil || from.After(to) {
		return nil, domain.ErrInvalidDate
	}
	return many[domain.Budget](ctx, r.db, "SELECT "+budgetFields+" FROM public.budgets WHERE user_id=$1 AND month BETWEEN $2 AND $3 ORDER BY month,category_id", user, from, to)
}

// MonthPage follows the budgets_owner_month index in category ID order.
func (r *Budgets) MonthPage(ctx context.Context, user uuid.UUID, month time.Time, after uuid.UUID, limit int) ([]domain.Budget, error) {
	month, err := domain.Month(month)
	if err != nil {
		return nil, err
	}
	if limit < 1 {
		return nil, domain.ErrInvalidPage
	}
	return many[domain.Budget](ctx, r.db, "SELECT "+budgetFields+` FROM public.budgets
 WHERE user_id=$1 AND month=$2 AND category_id>$3
 ORDER BY category_id LIMIT $4`, user, month, after, limit)
}
