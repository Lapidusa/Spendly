package usecase

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/internal/settings"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

const head = "kind,amount_minor,category_name,occurred_on"
const csvPurchase = "expense,1,Food,2026-12-01"

func TestCSVRecords(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		wantErr    error
		imported   int
		bad        []int32
	}{
		{"empty", "", ErrCSVFormat, 0, nil},
		{"headers only", head, nil, 0, nil},
		{"duplicate", head + ",kind", ErrCSVFormat, 0, nil},
		{"unexpected", head + ",user_id", ErrCSVFormat, 0, nil},
		{"missing", "kind,amount_minor", ErrCSVFormat, 0, nil},
		{"header line", "\n" + head, ErrCSVFormat, 0, nil},
		{"fatal last", head + "\n" + csvPurchase + "\n\"x", ErrCSVFormat, 0, nil},
		{"invalid utf8", head + "\n" + csvPurchase + "\n\xff", ErrCSVFormat, 0, nil},
		{"quoted", "\ufeff" + head + ",description\r\n" + csvPurchase + ",\"cake, \"\"tea\"\"\r\nline\"\r\n\r\nwrong,width\r\n" + csvPurchase + ",", nil, 2, []int32{5}},
		{"numbers", head + "\nincome,9223372036854775807,Счёт,9999-12-31\nexpense,9223372036854775808,X,2026-11-11\nexpense,0,X,2026-11-11\nexpense,1.1,X,2026-11-11\nexpense,+3,X,2026-11-11", nil, 1, []int32{3, 4, 5, 6}},
		{"dates and kind", head + "\nincome,1,A,0001-01-02\nincome,1,A,0001-01-01\nother,1,B,2026-12-31\nexpense,1, ,2026-12-31\nexpense,1,A,2026-02-29", nil, 1, []int32{3, 4, 5, 6}},
		{"key", head + ",idempotency_key\n" + csvPurchase + ",bad\n" + csvPurchase + ",00000000-0000-0000-0000-000000000000\n" + csvPurchase + ",", nil, 1, []int32{2, 3}},
		{"description", head + ",description\n" + csvPurchase + "," + strings.Repeat("ж", 1001) + "\n" + csvPurchase + ",\x00\n" + csvPurchase + ",", nil, 1, []int32{2, 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var saved []domain.Transaction
			s := &CSV{limits: settings.CSV{Bytes: 10000, Rows: 100, Workers: 4}, write: func(_ context.Context, _ string, tx domain.Transaction) (Transaction, bool, error) {
				saved = append(saved, tx)
				return Transaction{}, false, nil
			}}
			result, err := s.Import(t.Context(), uuid.New(), []byte(tc.data))
			if !errors.Is(err, tc.wantErr) || len(saved) != tc.imported || result.Imported != int32(tc.imported) || result.Processed != int32(tc.imported+len(tc.bad)) || len(result.Errors) != len(tc.bad) {
				t.Fatal(result, err)
			}
			for i, e := range result.Errors {
				if e.Row != tc.bad[i] || e.Code != "VALIDATION_ERROR" {
					t.Fatal(e)
				}
			}
			switch tc.name {
			case "quoted":
				if *saved[0].Description != "cake, \"tea\"\nline" || *saved[1].Description != "" {
					t.Fatal("quoted or empty description")
				}
			case "numbers":
				if saved[0].AmountMinor != math.MaxInt64 || saved[0].Description != nil {
					t.Fatal("amount or absent description")
				}
			}
		})
	}
}

func TestCSVLimitsBeforeCommit(t *testing.T) {
	data := head + "\n" + csvPurchase + "\n" + csvPurchase
	for _, tc := range []struct{ bytes, rows, writes int }{{len(data), 2, 2}, {len(data) - 1, 2, 0}, {len(data), 1, 0}} {
		writes := 0
		service := &CSV{limits: settings.CSV{Bytes: tc.bytes, Rows: tc.rows, Workers: 2}, write: func(context.Context, string, domain.Transaction) (Transaction, bool, error) {
			writes++
			return Transaction{}, false, nil
		}}
		_, err := service.Import(t.Context(), uuid.New(), []byte(data))
		if writes != tc.writes || (writes == 0 && !errors.Is(err, ErrCSVLimit)) || (writes > 0 && err != nil) {
			t.Fatal(writes, err)
		}
	}
}

func TestCSVWorkerOrder(t *testing.T) {
	for _, abort := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		first := make(chan struct{})
		windowFull := make(chan struct{})
		var active, preparedCount atomic.Int64
		data := "70000\n40000\n" + strings.Repeat("1\n", 1000)
		next := newReader([]byte(data))
		var order []string
		done := make(chan error, 1)
		go func() {
			done <- orderedRows(ctx, next, 2, func(f []string) prepared {
				active.Add(1)
				defer active.Add(-1)
				if f[0] == "70000" {
					select {
					case <-first:
					case <-ctx.Done():
					}
				} else if preparedCount.Add(1) == 3 {
					close(windowFull)
				}
				return prepared{name: f[0]}
			}, func(line int, row prepared) error {
				if line != len(order)+1 {
					return fmt.Errorf("unordered line %d", line)
				}
				order = append(order, row.name)
				return nil
			})
		}()
		select {
		case <-windowFull:
		case <-ctx.Done():
			t.Fatal("no overlap")
		}
		if abort {
			cancel()
		} else {
			close(first)
		}
		select {
		case err := <-done:
			if active.Load() != 0 {
				t.Fatal("workers still running")
			}
			if abort {
				if !errors.Is(err, context.Canceled) || len(order) > 0 || preparedCount.Load() != 3 {
					t.Fatal("cancellation or window", err)
				}
			} else if err != nil || len(order) != 1002 || !slices.Equal(order[:2], []string{"70000", "40000"}) {
				t.Fatal("incorrect order", err)
			}
		case <-time.After(6 * time.Second):
			t.Fatal("worker deadlock")
		}
		cancel()
	}
}

func TestCSVWorkersAndFailure(t *testing.T) {
	var reference ImportResult
	for _, n := range []int{1, 4, 16} {
		var spent int64
		s := &CSV{limits: settings.CSV{Bytes: 10000, Rows: 100, Workers: n}, write: func(_ context.Context, _ string, tx domain.Transaction) (Transaction, bool, error) {
			if err := (domain.Budget{LimitMinor: 100000}).CheckExpense(spent, tx.AmountMinor); err != nil {
				return Transaction{}, false, err
			}
			spent += tx.AmountMinor
			return Transaction{}, false, nil
		}}
		data := head + "\nexpense,70000,A,2026-12-01\nexpense,40000,A,2026-12-02\nexpense,30000,A,2026-12-03\n" + csvPurchase
		got, err := s.Import(t.Context(), uuid.New(), []byte(data))
		if err != nil || got.Imported != 2 || got.Rejected != 2 || got.Errors[0].Row != 3 || got.Errors[1].Row != 5 || spent != 100000 {
			t.Fatal(got, err)
		}
		if n != 1 && !reflect.DeepEqual(got, reference) {
			t.Fatal("worker count changed result")
		}
		reference = got
		writes := 0
		fail := errors.New("storage failed")
		s.write = func(context.Context, string, domain.Transaction) (Transaction, bool, error) {
			writes++
			if writes == 2 {
				return Transaction{}, false, fail
			}
			return Transaction{}, false, nil
		}
		got, err = s.Import(t.Context(), uuid.New(), []byte(data))
		if !errors.Is(err, fail) || writes != 2 || got.Processed != 0 {
			t.Fatal("continued after fatal error")
		}
	}
}
