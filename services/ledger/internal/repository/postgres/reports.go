package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Lapidusa/Spendly/internal/database"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

type Reports struct{ db database.DBTX }

func NewReports(db database.DBTX) *Reports { return &Reports{db} }

// One statement, including the owner's version. The final LEFT JOIN always
// returns the version even when the period contains no financial data.
const summarySQL = `
WITH activity AS (
 SELECT user_id,category_id,date_trunc('month',transaction_date::timestamp)::date AS month,
        sum(amount_minor) FILTER (WHERE kind='income') AS income,
        sum(amount_minor) FILTER (WHERE kind='expense') AS spent
 FROM public.transactions
 WHERE user_id=$1 AND transaction_date BETWEEN $2::date AND $3::date
 GROUP BY user_id,category_id,month
), limits AS (
 SELECT user_id,category_id,month,limit_minor
 FROM public.budgets
 WHERE user_id=$1 AND month BETWEEN date_trunc('month',$2::date::timestamp)::date
                                AND date_trunc('month',$3::date::timestamp)::date
), pairs AS (
 SELECT user_id,category_id,month,income,spent,limit_minor
 FROM activity FULL JOIN limits USING (user_id,category_id,month)
), revision AS (
 SELECT coalesce((SELECT version FROM public.report_versions WHERE user_id=$1),0) AS version
)
SELECT v.version,c.id,c.name,c.normalized_name,p.month,
       coalesce(p.income,0)::bigint,coalesce(p.spent,0)::bigint,coalesce(p.limit_minor,0)
FROM revision v
LEFT JOIN pairs p ON true
LEFT JOIN public.categories c ON c.user_id=$1 AND c.user_id=p.user_id AND c.id=p.category_id`

func (r *Reports) ReadSummary(ctx context.Context, user uuid.UUID, from, to time.Time) (usecase.ReportSnapshot, error) {
	rows, err := r.db.Query(ctx, summarySQL, user, from, to)
	if err != nil {
		return usecase.ReportSnapshot{}, summaryError(ctx, err)
	}
	defer rows.Close()
	var snap usecase.ReportSnapshot
	for rows.Next() {
		var pair domain.ReportPair
		var id uuid.NullUUID
		var name, canonical *string
		var month *time.Time
		if err := rows.Scan(&snap.Version, &id, &name, &canonical, &month, &pair.Income, &pair.Spent, &pair.Limit); err != nil {
			return usecase.ReportSnapshot{}, summaryError(ctx, err)
		}
		if month == nil {
			continue
		}
		if !id.Valid || name == nil || canonical == nil {
			return usecase.ReportSnapshot{}, domain.ErrBudgetState
		}
		pair.CategoryID, pair.Name, pair.Canonical, pair.Month = id.UUID, *name, *canonical, *month
		snap.Pairs = append(snap.Pairs, pair)
	}
	if err := rows.Err(); err != nil {
		return usecase.ReportSnapshot{}, summaryError(ctx, err)
	}
	return snap, nil
}

func summaryError(ctx context.Context, err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "22003" {
		return domain.ErrAmountOverflow
	}
	return fmt.Errorf("read summary: %w", classify(ctx, err))
}
