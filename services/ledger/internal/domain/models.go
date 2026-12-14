package domain

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var (
	ErrCategoryNotFound      = errors.New("category not found")
	ErrCategoryAlreadyExists = errors.New("category already exists")
	ErrBudgetNotFound        = errors.New("budget not found")
	ErrTransactionNotFound   = errors.New("transaction not found")
	ErrIdempotencyConflict   = errors.New("idempotency key already used")
	ErrInvalidAmount         = errors.New("amount must be positive")
	ErrInvalidDate           = errors.New("invalid calendar date")
	ErrInvalidCategory       = errors.New("invalid category name")
	ErrInvalidPage           = errors.New("invalid page")
	ErrPageChanged           = errors.New("data changed during pagination")
	ErrAmountOverflow        = errors.New("total exceeds int64")
)

type Category struct {
	ID, UserID           uuid.UUID
	Name, NormalizedName string
	CreatedAt, UpdatedAt time.Time
}
type Budget struct {
	ID, UserID, CategoryID uuid.UUID
	Month                  time.Time
	LimitMinor             int64
	CreatedAt, UpdatedAt   time.Time
}
type Transaction struct {
	ID, UserID, CategoryID uuid.UUID
	Kind                   string
	AmountMinor            int64
	Date                   time.Time
	Description            *string
	IdempotencyKey         *uuid.UUID
	PayloadHash            []byte
	CreatedAt              time.Time
}
type Cursor struct {
	Date time.Time
	ID   uuid.UUID
}
type Filter struct {
	From, To   *time.Time
	CategoryID *uuid.UUID
	After      *Cursor
	Limit      int
	LookAhead  bool // Ask for one extra row to decide whether another page exists.
}
type BudgetScope struct {
	UserID, CategoryID uuid.UUID
	Month              time.Time
}

func CategoryName(raw string) (display, key string, err error) {
	display = norm.NFC.String(strings.Join(strings.Fields(raw), " "))
	if display == "" || strings.ContainsRune(display, 0) || !utf8.ValidString(display) || utf8.RuneCountInString(display) > 100 {
		return "", "", ErrInvalidCategory
	}
	return display, norm.NFC.String(cases.Fold().String(display)), nil
}

// Date preserves the caller's calendar day even if its zone differs from UTC.
func Date(t time.Time) (time.Time, error) {
	if t.IsZero() || t.Year() < 1 || t.Year() > 9999 {
		return time.Time{}, ErrInvalidDate
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), nil
}
func Month(t time.Time) (time.Time, error) {
	// The month of a valid day such as 0001-01-02 starts at Go's zero time.
	if t.Day() != 1 || t.Year() < 1 || t.Year() > 9999 {
		return time.Time{}, ErrInvalidDate
	}
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC), nil
}
