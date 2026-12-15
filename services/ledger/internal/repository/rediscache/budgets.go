package rediscache

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

const budgetSchema = 1

type budgetValue struct {
	Schema    int
	Namespace string
	Key       usecase.BudgetKey
	Page      usecase.BudgetPage
}

func (c *Cache) budgetKey(k usecase.BudgetKey) string {
	mode := "all"
	if k.Paged {
		mode = "first"
		if k.After != uuid.Nil {
			mode = "after:" + k.After.String()
		}
	}
	return fmt.Sprintf("%s:budgets:all:v%d:%s:%s:%d:%s", c.namespace, budgetSchema, k.Owner, k.Month.Format("2006-01"), k.Version, mode)
}

func validPage(k usecase.BudgetKey, p usecase.BudgetPage) bool {
	month, err := domain.Month(k.Month)
	if err != nil || k.Month != month || k.Owner == uuid.Nil || k.Version < 0 || p.Items == nil {
		return false
	}
	if !k.Paged && (k.After != uuid.Nil || p.Next != nil) || k.Paged && len(p.Items) > usecase.BudgetPageSize {
		return false
	}
	prev := k.After
	seen := make(map[uuid.UUID]bool, len(p.Items))
	for _, b := range p.Items {
		if b.UserID != k.Owner || !b.Month.Equal(month) || b.ID == uuid.Nil || seen[b.ID] || b.LimitMinor <= 0 ||
			bytes.Compare(prev[:], b.CategoryID[:]) >= 0 || b.CreatedAt.IsZero() || b.UpdatedAt.IsZero() ||
			b.CreatedAt.Year() < 1 || b.UpdatedAt.Year() > 9999 || b.UpdatedAt.Before(b.CreatedAt) {
			return false
		}
		if name, _, err := domain.CategoryName(b.CategoryName); err != nil || name != b.CategoryName {
			return false
		}
		prev = b.CategoryID
		seen[b.ID] = true
	}
	return p.Next == nil || len(p.Items) == usecase.BudgetPageSize && *p.Next == k.Continuation(prev)
}

func (c *Cache) encodeBudgets(k usecase.BudgetKey, p usecase.BudgetPage) ([]byte, error) {
	// Each item alone carries three UUIDs. Skip obviously oversized full lists.
	if len(p.Items) > c.limit/108 {
		return nil, usecase.ErrCacheSize
	}
	if !validPage(k, p) {
		return nil, usecase.ErrCacheInvalid
	}
	return marshalChecked(budgetValue{budgetSchema, c.namespace, k, p}, c.limit)
}

func (c *Cache) decodeBudgets(k usecase.BudgetKey, raw []byte) (usecase.BudgetPage, error) {
	var v budgetValue
	if err := unmarshalChecked(raw, c.limit, &v); err != nil {
		return usecase.BudgetPage{}, err
	}
	if v.Schema != budgetSchema || v.Namespace != c.namespace || v.Key != k || !validPage(k, v.Page) {
		return usecase.BudgetPage{}, usecase.ErrCacheInvalid
	}
	return v.Page, nil
}

func (c *Cache) LoadBudgets(ctx context.Context, k usecase.BudgetKey) (usecase.BudgetPage, error) {
	// Read at most limit+1 bytes, including for unexpected oversized entries.
	raw, err := c.client.GetRange(ctx, c.budgetKey(k), 0, int64(c.limit)).Bytes()
	if err != nil {
		return usecase.BudgetPage{}, err
	}
	if len(raw) == 0 {
		return usecase.BudgetPage{}, usecase.ErrCacheMiss
	}
	return c.decodeBudgets(k, raw)
}

func (c *Cache) StoreBudgets(ctx context.Context, k usecase.BudgetKey, p usecase.BudgetPage) error {
	if c.budgetTTL < 10*time.Second || c.budgetTTL > 30*time.Second {
		return usecase.ErrCacheInvalid
	}
	raw, err := c.encodeBudgets(k, p)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return c.client.Set(ctx, c.budgetKey(k), raw, c.budgetTTL).Err()
}
