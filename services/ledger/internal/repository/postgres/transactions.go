package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	// Only include active predicates. In generic prepared plans, nullable OR
	// guards turn a deep cursor into a scan from the start of the owner's history.
	query := "SELECT " + txnFields + " FROM public.transactions WHERE user_id=@user"
	args := pgx.NamedArgs{"user": user}
	if from != nil {
		query += " AND transaction_date>=@from"
		args["from"] = *from
	}
	if to != nil {
		query += " AND transaction_date<=@to"
		args["to"] = *to
	}
	if f.CategoryID != nil {
		query += " AND category_id=@category"
		args["category"] = *f.CategoryID
	}
	if f.After != nil {
		after, err := domain.Date(f.After.Date)
		if err != nil || f.After.ID == uuid.Nil {
			return nil, domain.ErrInvalidPage
		}
		query += " AND (transaction_date,id)<(@after,@id)"
		args["after"] = after
		args["id"] = f.After.ID
	}
	if f.LookAhead {
		f.Limit++
	}
	args["limit"] = f.Limit
	return many[domain.Transaction](ctx, r.db, query+" ORDER BY transaction_date DESC,id DESC LIMIT @limit", args)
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
