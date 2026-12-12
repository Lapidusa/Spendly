//go:build integration

package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/auth/internal/domain"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

func TestUserRepository(t *testing.T) {
	ctx := testdb.Context(t)
	pool := testdb.Pool(t, "auth", false)
	users := NewUsers(pool)
	email := uuid.NewString() + "@example.test"
	u, err := users.Create(ctx, "  "+email+"  ", "synthetic-test-hash")
	if err != nil || u.ID == uuid.Nil || u.CreatedAt.IsZero() || u.Email != email {
		t.Fatal("create", err)
	}
	byID, err := users.GetByID(ctx, u.ID)
	if err != nil || byID.PasswordHash != u.PasswordHash {
		t.Fatal("lookup", err)
	}
	byEmail, err := users.GetByEmail(ctx, " "+email+" ")
	if err != nil || byEmail.ID != u.ID {
		t.Fatal("email lookup", err)
	}
	for _, address := range []string{email, u.Email[:36] + "@EXAMPLE.TEST"} {
		if _, err := users.Create(ctx, address, "synthetic"); !errors.Is(err, domain.ErrEmailAlreadyExists) {
			t.Fatal("duplicate", err)
		}
	}
	for _, tc := range []struct{ email, hash string }{{" ", "synthetic"}, {"empty@example.test", " "}} {
		if _, err := users.Create(ctx, tc.email, domain.PasswordHash(tc.hash)); !errors.Is(err, domain.ErrInvalidUser) {
			t.Fatal(err)
		}
	}
	if _, err := users.GetByID(ctx, uuid.New()); !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatal(err)
	}
	if _, err := users.GetByEmail(ctx, "absent@example.test"); !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := users.GetByID(canceled, u.ID); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
