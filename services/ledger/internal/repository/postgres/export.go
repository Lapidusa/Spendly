package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

// StreamTransactions holds one read snapshot and only the current row.
// A failed downstream write cancels the query before rows.Close drains it.
func (r *Transactions) StreamTransactions(ctx context.Context, user uuid.UUID, from, to *time.Time, emit func(usecase.Transaction) error) error {
	query := `SELECT t.kind,t.amount_minor,t.transaction_date,c.name,t.description
 FROM public.transactions t JOIN public.categories c ON c.user_id=t.user_id AND c.id=t.category_id
 WHERE t.user_id=$1`
	args := []any{user}
	if from != nil {
		query += " AND t.transaction_date >= $2"
		args = append(args, *from)
	}
	if to != nil {
		if from == nil {
			query += " AND t.transaction_date <= $2"
		} else {
			query += " AND t.transaction_date <= $3"
		}
		args = append(args, *to)
	}
	query += " ORDER BY t.transaction_date DESC,t.id DESC"
	read, cancel := context.WithCancel(ctx)
	rows, err := r.db.Query(read, query, args...)
	if err != nil {
		cancel()
		return classify(ctx, err)
	}
	defer rows.Close()
	defer cancel()
	for rows.Next() {
		var row usecase.Transaction
		if err := rows.Scan(&row.Kind, &row.AmountMinor, &row.Date, &row.CategoryName, &row.Description); err != nil {
			return classify(ctx, err)
		}
		if err := emit(row); err != nil {
			return err
		}
	}
	return classify(ctx, rows.Err())
}
