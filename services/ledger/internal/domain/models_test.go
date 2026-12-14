package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCategoryName(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{{"  ПРОДУКТЫ\t питания ", "продукты питания"}, {"продукты\u00a0питания", "продукты питания"}, {" Cafe\u0301", "café"}, {" Straße ", "strasse"}} {
		_, key, err := CategoryName(tc.raw)
		if err != nil || key != tc.want {
			t.Fatalf("%q: %q, %v", tc.raw, key, err)
		}
	}
	for _, raw := range []string{"\t", strings.Repeat("ё", 101), string([]byte{0xff})} {
		if _, _, err := CategoryName(raw); !errors.Is(err, ErrInvalidCategory) {
			t.Fatal("invalid name accepted")
		}
	}
}
func TestCalendarDay(t *testing.T) {
	t1 := time.Date(2026, 1, 1, 1, 0, 0, 0, time.FixedZone("MSK", 10800))
	month, err := Month(t1)
	if err != nil || month.Day() != 1 || month.Month() != 1 || month.Location() != time.UTC {
		t.Fatal(month, err)
	}
	if _, err := Month(t1.AddDate(0, 0, 1)); !errors.Is(err, ErrInvalidDate) {
		t.Fatal(err)
	}
}

func TestFirstExpenseMonth(t *testing.T) {
	day, err := Date(time.Date(1, 1, 2, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	first := day.AddDate(0, 0, 1-day.Day())
	if month, err := Month(first); err != nil || month.Format("2006-01") != "0001-01" {
		t.Fatal("valid expense has no lockable calendar month")
	}
}
