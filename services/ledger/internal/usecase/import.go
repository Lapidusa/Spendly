package usecase

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/internal/settings"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

var (
	ErrCSVFormat = errors.New("invalid CSV file")
	ErrCSVLimit  = errors.New("CSV limit exceeded")
)

const MaxRowErrors = 100

type RowError struct {
	Row           int32
	Code, Message string
}
type ImportResult struct {
	Processed, Imported, Replayed, Rejected int32
	Errors                                  []RowError
	Truncated                               bool
}

type CSV struct {
	limits settings.CSV
	write  func(context.Context, string, domain.Transaction) (Transaction, bool, error)
	source ExportSource
}

func NewCSV(l *Ledger, source ExportSource, limits settings.CSV) *CSV {
	return &CSV{limits: limits, write: l.createPrepared, source: source}
}
func (c *CSV) MaxBytes() int { return c.limits.Bytes }

func newReader(data []byte) *csv.Reader {
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	return r
}

type columns map[string]int

func checkFile(ctx context.Context, data []byte, maxRows int) (columns, error) {
	if !utf8.Valid(data) {
		return nil, ErrCSVFormat
	}
	r := newReader(data)
	r.ReuseRecord = true
	header, err := r.Read()
	if err != nil {
		return nil, ErrCSVFormat
	}
	if line, _ := r.FieldPos(0); line != 1 {
		return nil, ErrCSVFormat
	}
	cols := make(columns)
	for i, name := range header {
		switch name {
		case "kind", "amount_minor", "occurred_on", "category_name", "description", "idempotency_key":
		default:
			return nil, ErrCSVFormat
		}
		if _, ok := cols[name]; ok {
			return nil, ErrCSVFormat
		}
		cols[name] = i
	}
	for _, name := range []string{"kind", "amount_minor", "occurred_on", "category_name"} {
		if _, ok := cols[name]; !ok {
			return nil, ErrCSVFormat
		}
	}
	for count := 0; ; count++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		_, err := r.Read()
		if err == io.EOF {
			return cols, nil
		}
		if err != nil {
			return nil, ErrCSVFormat
		}
		if count >= maxRows {
			return nil, ErrCSVLimit
		}
	}
}

type prepared struct {
	name        string
	transaction domain.Transaction
	problem     string
}

func (cols columns) prepare(owner uuid.UUID, fields []string) prepared {
	if len(fields) != len(cols) {
		return prepared{problem: "Неверное количество полей"}
	}
	amount := fields[cols["amount_minor"]]
	n, err := strconv.ParseInt(amount, 10, 64)
	if err != nil || n <= 0 || amount[0] == '+' {
		return prepared{problem: "Сумма должна быть положительным целым числом в копейках"}
	}
	day, err := time.Parse(time.DateOnly, fields[cols["occurred_on"]])
	if err != nil {
		return prepared{problem: "Некорректная дата операции"}
	}
	in := CreateInput{Kind: fields[cols["kind"]], AmountMinor: n, CategoryName: fields[cols["category_name"]], Date: day}
	if i, ok := cols["description"]; ok {
		in.Description = &fields[i]
	}
	if i, ok := cols["idempotency_key"]; ok && fields[i] != "" {
		key, err := uuid.Parse(fields[i])
		if err != nil || key == uuid.Nil || key.String() != fields[i] {
			return prepared{problem: "Некорректный ключ идемпотентности"}
		}
		in.Key = &key
	}
	t, err := in.prepare(owner)
	switch {
	case errors.Is(err, domain.ErrInvalidCategory):
		return prepared{problem: "Некорректная категория"}
	case errors.Is(err, domain.ErrInvalidDate):
		return prepared{problem: "Некорректная дата операции"}
	case err != nil:
		return prepared{problem: "Некорректный тип операции или описание"}
	}
	return prepared{name: in.CategoryName, transaction: t}
}

func (s *ImportResult) reject(line int, code, message string) {
	s.Rejected++
	if len(s.Errors) < MaxRowErrors {
		s.Errors = append(s.Errors, RowError{int32(line), code, message})
	} else {
		s.Truncated = true
	}
}

func (c *CSV) Import(ctx context.Context, owner uuid.UUID, data []byte) (ImportResult, error) {
	if owner == uuid.Nil {
		return ImportResult{}, domain.ErrInvalidTransaction
	}
	if len(data) > c.limits.Bytes {
		return ImportResult{}, ErrCSVLimit
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	cols, err := checkFile(ctx, data, c.limits.Rows)
	if err != nil {
		return ImportResult{}, err
	}
	// A second pass over the same bounded, immutable bytes cannot discover a
	// malformed final record after an earlier transaction has committed.
	r := newReader(data)
	if _, err = r.Read(); err != nil {
		return ImportResult{}, ErrCSVFormat
	}
	var out ImportResult
	err = orderedRows(ctx, r, c.limits.Workers, func(fields []string) prepared { return cols.prepare(owner, fields) }, func(line int, p prepared) error {
		out.Processed++
		if p.problem != "" {
			out.reject(line, "VALIDATION_ERROR", p.problem)
			return nil
		}
		_, replayed, err := c.write(ctx, p.name, p.transaction)
		var budget *domain.BudgetExceeded
		switch {
		case errors.As(err, &budget):
			out.reject(line, "BUDGET_EXCEEDED", "Превышен лимит бюджета")
		case errors.Is(err, domain.ErrIdempotencyConflict):
			out.reject(line, "IDEMPOTENCY_CONFLICT", "Ключ уже использован для других данных")
		case errors.Is(err, domain.ErrAmountOverflow):
			out.reject(line, "OUT_OF_RANGE", "Сумма вне допустимого диапазона")
		case err != nil:
			return err
		case replayed:
			out.Replayed++
		default:
			out.Imported++
		}
		return nil
	})
	if err != nil {
		return ImportResult{}, err
	}
	return out, nil
}
