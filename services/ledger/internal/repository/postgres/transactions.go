package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

const txnFields = "id,user_id,category_id,kind,amount_minor,transaction_date,description,idempotency_key,payload_hash,created_at"

func (r *Transactions) Create(ctx context.Context, t domain.Transaction) (domain.Transaction, error) {
	date, err := domain.Date(t.Date)
	if err != nil {
		return domain.Transaction{}, err
	}
	if t.AmountMinor <= 0 {
		return domain.Transaction{}, domain.ErrInvalidAmount
	}
	return one[domain.Transaction](ctx, r.db, domain.ErrTransactionNotFound, `INSERT INTO public.transactions
 (user_id,category_id,kind,amount_minor,transaction_date,description,idempotency_key,payload_hash)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+txnFields, t.UserID, t.CategoryID, t.Kind, t.AmountMinor, date, t.Description, t.IdempotencyKey, t.PayloadHash)
}
func (r *Transactions) GetByID(ctx context.Context, user, id uuid.UUID) (domain.Transaction, error) {
	return one[domain.Transaction](ctx, r.db, domain.ErrTransactionNotFound, "SELECT "+txnFields+" FROM public.transactions WHERE user_id=$1 AND id=$2", user, id)
}
func (r *Transactions) GetByKey(ctx context.Context, user, key uuid.UUID) (domain.Transaction, error) {
	return one[domain.Transaction](ctx, r.db, domain.ErrTransactionNotFound, "SELECT "+txnFields+" FROM public.transactions WHERE user_id=$1 AND idempotency_key=$2", user, key)
}
func optionalDate(t *time.Time) (*time.Time, error) {
	if t == nil {
		return nil, nil
	}
	date, err := domain.Date(*t)
	return &date, err
}
func (r *Transactions) List(ctx context.Context, user uuid.UUID, f domain.Filter) ([]domain.Transaction, error) {
	if f.Limit == 0 {
		f.Limit = 50
	}
	if f.Limit < 1 || f.Limit > 100 {
		return nil, domain.ErrInvalidPage
	}
	from, err := optionalDate(f.From)
	if err != nil {
		return nil, err
	}
	to, err := optionalDate(f.To)
	if err != nil || (from != nil && to != nil && from.After(*to)) {
		return nil, domain.ErrInvalidDate
	}
	var after *time.Time
	var id uuid.UUID
	if f.After != nil {
		after, err = optionalDate(&f.After.Date)
		if err != nil || f.After.ID == uuid.Nil {
			return nil, domain.ErrInvalidPage
		}
		id = f.After.ID
	}
	if f.LookAhead {
		f.Limit++
	}
	return many[domain.Transaction](ctx, r.db, "SELECT "+txnFields+` FROM public.transactions
 WHERE user_id=$1 AND ($2::date IS NULL OR transaction_date >= $2)
 AND ($3::date IS NULL OR transaction_date <= $3)
 AND ($4::uuid IS NULL OR category_id=$4)
 AND ($5::date IS NULL OR (transaction_date,id)<($5,$6::uuid))
 ORDER BY transaction_date DESC,id DESC LIMIT $7`, user, from, to, f.CategoryID, after, id, f.Limit)
}
func (r *Transactions) SumByCategoryAndMonth(ctx context.Context, user, category uuid.UUID, month time.Time) (int64, error) {
	month, err := domain.Month(month)
	if err != nil {
		return 0, err
	}
	var total int64
	err = r.db.QueryRow(ctx, `SELECT coalesce(sum(amount_minor),0)::bigint FROM public.transactions
 WHERE user_id=$1 AND category_id=$2 AND kind='expense' AND transaction_date >= $3 AND transaction_date < $4`, user, category, month, month.AddDate(0, 1, 0)).Scan(&total)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "22003" {
		return 0, domain.ErrAmountOverflow
	}
	return total, classify(ctx, err)
}
