package database

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestAvailabilityAndCancellation(t *testing.T) {
	for _, cause := range []error{
		&pgconn.PgError{Code: "57P01"}, &pgconn.PgError{Code: "08006"}, &pgconn.PgError{Code: "53300"},
		&net.OpError{Op: "read", Err: io.ErrUnexpectedEOF}, io.EOF,
	} {
		got := Classify(t.Context(), cause)
		if !errors.Is(got, ErrUnavailable) || !errors.Is(got, cause) || errors.Is(got, ErrRetryable) {
			t.Fatal("incorrect availability classification")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := Classify(ctx, io.EOF); !errors.Is(got, context.Canceled) || errors.Is(got, ErrUnavailable) {
		t.Fatal("cancellation lost")
	}
	if errors.Is(Classify(t.Context(), errors.New("connection failed")), ErrUnavailable) {
		t.Fatal("matched an error by text")
	}
}
