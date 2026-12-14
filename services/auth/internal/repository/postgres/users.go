package postgres

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Lapidusa/Spendly/internal/database"
	"github.com/Lapidusa/Spendly/services/auth/internal/domain"
	"github.com/Lapidusa/Spendly/services/auth/internal/usecase"
)

type Users struct{ db database.DBTX }

var _ usecase.UserRepository = (*Users)(nil)

func NewUsers(db database.DBTX) *Users { return &Users{db} }

const fields = "id,email,password_hash,created_at,updated_at"
const normalizedEmail = `lower($1::text COLLATE "und-x-icu")`

func (r *Users) Create(ctx context.Context, email string, hash domain.PasswordHash) (domain.User, error) {
	email = strings.TrimSpace(email)
	if email == "" || strings.TrimSpace(string(hash)) == "" {
		return domain.User{}, domain.ErrInvalidUser
	}
	// The normal duplicate-registration path must not emit the email in a
	// PostgreSQL unique-violation DETAIL. The constraint still decides races.
	user, err := scan(ctx, r.db.QueryRow(ctx, "INSERT INTO public.users(email,password_hash) VALUES ("+normalizedEmail+",$2) ON CONFLICT ON CONSTRAINT users_email_unique DO NOTHING RETURNING "+fields, email, string(hash)))
	if errors.Is(err, domain.ErrUserNotFound) {
		return domain.User{}, domain.ErrEmailAlreadyExists
	}
	return user, err
}
func (r *Users) GetByID(ctx context.Context, id uuid.UUID) (domain.User, error) {
	return scan(ctx, r.db.QueryRow(ctx, "SELECT "+fields+" FROM public.users WHERE id=$1", id))
}
func (r *Users) GetByEmail(ctx context.Context, email string) (domain.User, error) {
	return scan(ctx, r.db.QueryRow(ctx, "SELECT "+fields+" FROM public.users WHERE email="+normalizedEmail, strings.TrimSpace(email)))
}
func scan(ctx context.Context, row pgx.Row) (domain.User, error) {
	var u domain.User
	err := row.Scan(&u.ID, &u.Email, &u.PasswordHash, &u.CreatedAt, &u.UpdatedAt)
	var pg *pgconn.PgError
	switch {
	case err == nil:
		return u, nil
	case errors.Is(err, pgx.ErrNoRows):
		return domain.User{}, domain.ErrUserNotFound
	case errors.As(err, &pg) && (pg.Code == "23514" || pg.Code == "23502"):
		return domain.User{}, domain.ErrInvalidUser
	default:
		return domain.User{}, database.Classify(ctx, err)
	}
}
