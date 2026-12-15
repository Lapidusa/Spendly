package rediscache

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

const schema = 1

type value struct {
	Schema  int
	Owner   uuid.UUID
	Summary usecase.Summary
}

// SHA-256 detects accidental damage. It is not an authentication mechanism.
func encode(k usecase.ReportKey, s usecase.Summary, limit int) ([]byte, error) {
	// Each row contains at least a month or an ID. Avoid building a second
	// large representation for reports that cannot possibly fit.
	rows := len(s.Categories) + len(s.Months)
	for _, cat := range s.Categories {
		rows += len(cat.Months)
	}
	if rows > limit/64 {
		return nil, usecase.ErrCacheSize
	}
	if !valid(k, s) {
		return nil, usecase.ErrCacheInvalid
	}
	return marshalChecked(value{schema, k.Owner, s}, limit)
}

func marshalChecked(v any, limit int) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if sha256.Size+len(b) > limit {
		return nil, usecase.ErrCacheSize
	}
	sum := sha256.Sum256(b)
	return append(sum[:], b...), nil
}

func decode(k usecase.ReportKey, raw []byte, limit int) (usecase.Summary, error) {
	var v value
	if err := unmarshalChecked(raw, limit, &v); err != nil {
		return usecase.Summary{}, err
	}
	if v.Schema != schema || v.Owner != k.Owner || !valid(k, v.Summary) {
		return usecase.Summary{}, usecase.ErrCacheInvalid
	}
	return v.Summary, nil
}

func unmarshalChecked(raw []byte, limit int, v any) error {
	invalid := usecase.ErrCacheInvalid
	if len(raw) > limit {
		return usecase.ErrCacheSize
	}
	if len(raw) <= sha256.Size {
		return invalid
	}
	b := raw[sha256.Size:]
	sum := sha256.Sum256(b)
	if !bytes.Equal(raw[:sha256.Size], sum[:]) {
		return invalid
	}
	if json.Unmarshal(b, v) != nil {
		return invalid
	}
	// The writer uses a single canonical shape. Reject omitted zero fields,
	// duplicate or unknown keys and null scalars without decoding via float64.
	canonical, err := json.Marshal(v)
	if err != nil || !bytes.Equal(canonical, b) {
		return invalid
	}
	return nil
}

func validBudget(b *domain.BudgetUsage, spent int64) bool {
	return b == nil || (b.Limit > 0 && b.Remaining >= 0 && b.Remaining <= b.Limit &&
		b.Limit-b.Remaining <= spent && b.UsageBasisPoints >= 0 && b.UsageBasisPoints <= 10000)
}

func validTotals(t domain.ReportTotals) bool {
	return t.Income >= 0 && t.Spent >= 0 && t.Balance == t.Income-t.Spent && validBudget(t.Budget, t.Spent)
}

func valid(k usecase.ReportKey, s usecase.Summary) bool {
	if k.Owner == uuid.Nil || k.Version < 0 || s.Version != k.Version || !s.From.Equal(k.From) || !s.To.Equal(k.To) ||
		s.Categories == nil || s.Months == nil || !validTotals(s.ReportTotals) {
		return false
	}
	if len(s.Months) == 0 && (s.Income != 0 || s.Spent != 0 || s.Budget != nil || len(s.Categories) > 0) {
		return false
	}
	if len(s.Categories) == 0 && (s.Spent != 0 || s.Budget != nil) {
		return false
	}
	first := time.Date(k.From.Year(), k.From.Month(), 1, 0, 0, 0, 0, time.UTC)
	monthsOK := func(rows []usecase.MonthSummary) bool {
		for i, m := range rows {
			if m.Month.Day() != 1 || m.Month.Before(first) || m.Month.After(k.To) || (i > 0 && !rows[i-1].Month.Before(m.Month)) ||
				!validTotals(m.ReportTotals) {
				return false
			}
		}
		return true
	}
	if !monthsOK(s.Months) {
		return false
	}
	seen := make(map[uuid.UUID]bool, len(s.Categories))
	for i, c := range s.Categories {
		if c.ID == uuid.Nil || seen[c.ID] || c.Name == "" || c.Income < 0 || c.Spent < 0 || c.Spent > s.Spent ||
			c.ExpenseShareBasisPoints < 0 || c.ExpenseShareBasisPoints > 10000 || !validBudget(c.Budget, c.Spent) ||
			(c.Spent == 0 && c.Budget == nil) || (i > 0 && s.Categories[i-1].Spent < c.Spent) ||
			len(c.Months) == 0 || !monthsOK(c.Months) {
			return false
		}
		seen[c.ID] = true
	}
	return true
}
