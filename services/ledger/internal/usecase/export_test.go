package usecase

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

type exportFunc func(func(Transaction) error) error

func (f exportFunc) StreamTransactions(_ context.Context, _ uuid.UUID, _, _ *time.Time, emit func(Transaction) error) error {
	return f(emit)
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestCSVSpreadsheetText(t *testing.T) {
	for _, s := range []string{"=1+1", "+123", "-5", "@test", "  \t\r=1", "\u200b+1", "'quoted", " \u00a0'original"} {
		if spreadsheetText(s) != "'"+s {
			t.Fatal("unsafe cell")
		}
	}
	for _, s := range []string{"normal", "", "A=B", "Сыр, хлеб"} {
		if spreadsheetText(s) != s {
			t.Fatal("changed normal field")
		}
	}
	original := "  @cmd\nmore"
	src := exportFunc(func(emit func(Transaction) error) error {
		return emit(Transaction{CategoryName: "=X", Transaction: domain.Transaction{Kind: "expense", AmountMinor: 1, Description: &original}})
	})
	s := &CSV{source: src}
	var buf bytes.Buffer
	if err := s.Export(t.Context(), uuid.New(), nil, nil, &buf); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil || rows[1][3] != "'=X" || rows[1][4] != "'"+original || !strings.HasPrefix(original, "  ") {
		t.Fatal("text protection")
	}
	if err := s.Export(t.Context(), uuid.New(), nil, nil, brokenWriter{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("missing flush failure")
	}
	ctx, cancel := context.WithCancel(t.Context())
	s.source = exportFunc(func(emit func(Transaction) error) error { cancel(); return emit(Transaction{}) })
	if err := s.Export(ctx, uuid.New(), nil, nil, &buf); !errors.Is(err, context.Canceled) {
		t.Fatal("cancel")
	}
}
