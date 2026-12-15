//go:build integration

package postgres

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

func TestBudgetSnapshot(t *testing.T) {
	f := setup(t)
	writer := usecase.New(NewUnitOfWork(f.pool))
	if _, _, err := writer.UpsertBudget(f.ctx, f.user, f.cat.Name, f.month, 100); err != nil {
		t.Fatal(err)
	}
	snapshot := BudgetSnapshot{Pool: f.pool}
	for version := int64(1); version <= 2; version++ {
		err := snapshot.Within(f.ctx, func(tx usecase.Tx) error {
			v, err := tx.Versions.Get(f.ctx, f.user)
			if err != nil || v != version {
				return errors.New("unexpected snapshot version")
			}
			// The independent writer commits after version lookup and before fetching rows.
			if version == 1 {
				if _, _, err = writer.UpsertBudget(f.ctx, f.user, f.cat.Name, f.month, 200); err != nil {
					return err
				}
			}
			rows, err := tx.Budgets.MonthPage(f.ctx, f.user, f.month, uuid.Nil, 1001)
			if err != nil || len(rows) != 1 || rows[0].LimitMinor != 100*v {
				return errors.New("mixed budget snapshots")
			}
			names, err := tx.Categories.ByIDs(f.ctx, f.user, []uuid.UUID{rows[0].CategoryID})
			if err != nil || len(names) != 1 || names[0].Name != f.cat.Name {
				return errors.New("missing snapshot category")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
