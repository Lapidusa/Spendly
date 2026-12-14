package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

type ListInput struct {
	From, To   *time.Time
	CategoryID *uuid.UUID
	Cursor     *string
	Limit      int
}

// The checksum detects damaged or misplaced cursors. Access control is always
// enforced separately by the owner predicate on every query.
func (in ListInput) cursor(user uuid.UUID, pos domain.Cursor) string {
	boundary := pos.Date.Format(time.DateOnly) + pos.ID.String()
	day := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.Format(time.DateOnly)
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("v1|%s|%s|%s|%v|%s", user, day(in.From), day(in.To), in.CategoryID, boundary)))
	return base64.RawURLEncoding.EncodeToString(append([]byte(boundary), digest[:]...))
}

func (in ListInput) filter(user uuid.UUID) (domain.Filter, error) {
	f := domain.Filter{From: in.From, To: in.To, CategoryID: in.CategoryID, Limit: in.Limit, LookAhead: true}
	if f.Limit == 0 {
		f.Limit = 50
	}
	if f.Limit < 1 || f.Limit > 100 || (f.CategoryID != nil && *f.CategoryID == uuid.Nil) {
		return f, domain.ErrInvalidPage
	}
	if f.From != nil && f.To != nil && f.From.After(*f.To) {
		return f, domain.ErrInvalidDate
	}
	if in.Cursor == nil {
		return f, nil
	}
	const size = 10 + 36 + sha256.Size
	if len(*in.Cursor) != base64.RawURLEncoding.EncodedLen(size) {
		return f, domain.ErrInvalidPage
	}
	data, err := base64.RawURLEncoding.DecodeString(*in.Cursor)
	if err != nil || len(data) != size {
		return f, domain.ErrInvalidPage
	}
	date, err := time.Parse(time.DateOnly, string(data[:10]))
	if err != nil || date.IsZero() || date.Year() < 1 {
		return f, domain.ErrInvalidPage
	}
	id, err := uuid.ParseBytes(data[10:46])
	pos := domain.Cursor{Date: date, ID: id}
	if err != nil || id == uuid.Nil || in.cursor(user, pos) != *in.Cursor {
		return f, domain.ErrInvalidPage
	}
	f.After = &pos
	return f, nil
}

func categoryNames(ctx context.Context, tx Tx, user uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	cats, err := tx.Categories.ByIDs(ctx, user, ids)
	if err != nil {
		return nil, err
	}
	names := make(map[uuid.UUID]string, len(cats))
	for _, c := range cats {
		names[c.ID] = c.Name
	}
	for _, id := range ids {
		if names[id] == "" {
			return nil, domain.ErrCategoryNotFound
		}
	}
	return names, nil
}

func (l *Ledger) ListTransactions(ctx context.Context, user uuid.UUID, in ListInput) ([]Transaction, *string, error) {
	f, err := in.filter(user)
	if err != nil {
		return nil, nil, err
	}
	var page []Transaction
	var next *string
	err = l.work.Within(ctx, func(tx Tx) error {
		rows, err := tx.Transactions.List(ctx, user, f)
		if err != nil {
			return err
		}
		if len(rows) > f.Limit {
			rows = rows[:f.Limit]
			last := rows[len(rows)-1]
			token := in.cursor(user, domain.Cursor{Date: last.Date, ID: last.ID})
			next = &token
		}
		ids := make([]uuid.UUID, len(rows))
		for i, t := range rows {
			ids[i] = t.CategoryID
		}
		names, err := categoryNames(ctx, tx, user, ids)
		if err != nil {
			return err
		}
		page = make([]Transaction, len(rows))
		for i, t := range rows {
			page[i] = Transaction{t, names[t.CategoryID]}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return page, next, nil
}

// Even with 100 four-byte characters per name, 1000 budgets fit in one
// 1 MiB RPC. The public HTTP response still contains the entire month.
const budgetPageSize = 1000

func budgetRows(ctx context.Context, tx Tx, user uuid.UUID, month time.Time, token *string) ([]domain.Budget, *string, error) {
	if token == nil {
		rows, err := tx.Budgets.ListByPeriod(ctx, user, month, month)
		return rows, nil, err
	}
	var after uuid.UUID
	var version int64
	var err error
	scope := user.String() + "/" + month.Format("2006-01") + "/"
	if *token == "" {
		// Bracket the entire multi-call read with the owner's version. Every
		// budget write and its increment commit together.
		version, err = tx.Versions.Get(ctx, user)
		if err != nil {
			return nil, nil, err
		}
	} else {
		rest, ok := strings.CutPrefix(*token, scope)
		v, id, found := strings.Cut(rest, "/")
		if !ok || !found {
			return nil, nil, domain.ErrInvalidPage
		}
		version, err = strconv.ParseInt(v, 10, 64)
		if err != nil || version < 0 {
			return nil, nil, domain.ErrInvalidPage
		}
		after, err = uuid.Parse(id)
		if err != nil || after == uuid.Nil || id != after.String() {
			return nil, nil, domain.ErrInvalidPage
		}
	}
	rows, err := tx.Budgets.MonthPage(ctx, user, month, after, budgetPageSize+1)
	if err != nil {
		return nil, nil, err
	}
	if *token != "" {
		current, err := tx.Versions.Get(ctx, user)
		if err != nil {
			return nil, nil, err
		}
		if current != version {
			return nil, nil, domain.ErrPageChanged
		}
	}
	if len(rows) <= budgetPageSize {
		return rows, nil, nil
	}
	rows = rows[:budgetPageSize]
	next := scope + strconv.FormatInt(version, 10) + "/" + rows[len(rows)-1].CategoryID.String()
	return rows, &next, nil
}

func (l *Ledger) ListBudgets(ctx context.Context, user uuid.UUID, month time.Time, token *string) ([]Budget, *string, error) {
	month, err := domain.Month(month)
	if err != nil {
		return nil, nil, err
	}
	var result []Budget
	var next *string
	err = l.work.Within(ctx, func(tx Tx) error {
		rows, continuation, err := budgetRows(ctx, tx, user, month, token)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, len(rows))
		for i, b := range rows {
			ids[i] = b.CategoryID
		}
		names, err := categoryNames(ctx, tx, user, ids)
		if err != nil {
			return err
		}
		result = make([]Budget, len(rows))
		for i, b := range rows {
			result[i] = Budget{b, names[b.CategoryID]}
		}
		next = continuation
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return result, next, nil
}
