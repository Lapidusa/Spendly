package usecase

import (
	"bufio"
	"context"
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

type ExportSource interface {
	StreamTransactions(context.Context, uuid.UUID, *time.Time, *time.Time, func(Transaction) error) error
}

// Spreadsheet applications may ignore leading whitespace and control marks.
// Escape an existing apostrophe too, so it remains visible as data.
func spreadsheetText(s string) string {
	visible := strings.TrimLeftFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
	if len(visible) > 0 && strings.ContainsRune("=+-@'", rune(visible[0])) {
		return "'" + s
	}
	return s
}

func (c *CSV) Export(ctx context.Context, user uuid.UUID, from, to *time.Time, dst io.Writer) error {
	if user == uuid.Nil {
		return domain.ErrInvalidTransaction
	}
	if from != nil && to != nil && from.After(*to) {
		return domain.ErrInvalidDate
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	w := csv.NewWriter(bufio.NewWriterSize(dst, 64<<10))
	if err := w.Write([]string{"kind", "amount_minor", "occurred_on", "category_name", "description"}); err != nil {
		return err
	}
	err := c.source.StreamTransactions(ctx, user, from, to, func(t Transaction) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		description := ""
		if t.Description != nil {
			description = spreadsheetText(*t.Description)
		}
		return w.Write([]string{t.Kind, strconv.FormatInt(t.AmountMinor, 10), t.Date.Format(time.DateOnly), spreadsheetText(t.CategoryName), description})
	})
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	w.Flush()
	return w.Error()
}
