//go:build integration

package postgres

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

func TestCSVExportRelease(t *testing.T) {
	f := setup(t)
	store := NewTransactions(f.pool)
	for range 3 {
		if _, err := store.Create(f.ctx, f.expense(10, f.month)); err != nil {
			t.Fatal(err)
		}
	}
	for _, cancelRead := range []bool{false, true} {
		read, stop := context.WithCancel(f.ctx)
		err := store.StreamTransactions(read, f.user, nil, nil, func(usecase.Transaction) error {
			if cancelRead {
				stop()
				return read.Err()
			}
			return io.ErrClosedPipe
		})
		stop()
		want := io.ErrClosedPipe
		if cancelRead {
			want = context.Canceled
		}
		if !errors.Is(err, want) {
			t.Fatal("masked write failure", err)
		}
		if f.pool.Stat().AcquiredConns() != 0 {
			t.Fatal("held connection")
		}
		probe, cancel := context.WithTimeout(f.ctx, time.Second)
		err = f.pool.Ping(probe)
		cancel()
		if err != nil {
			t.Fatal("pool not usable after cancellation")
		}
	}
	// Commit another row from a distinct connection during the scan.
	n := 0
	err := store.StreamTransactions(f.ctx, f.user, nil, nil, func(usecase.Transaction) error {
		n++
		if n == 1 {
			_, err := store.Create(f.ctx, f.expense(10, f.month))
			return err
		}
		return nil
	})
	if err != nil || n != 3 {
		t.Fatal("export snapshot", n, err)
	}
	rows, err := store.List(f.ctx, f.user, domain.Filter{})
	if err != nil || len(rows) != 4 {
		t.Fatal("next snapshot", err)
	}
}
