package usecase

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/Lapidusa/Spendly/services/auth/internal/domain"
)

type Passwords interface {
	Hash(string) (domain.PasswordHash, error)
	Compare(domain.PasswordHash, string) error
	DummyHash() domain.PasswordHash
}

type TokenIssuer interface {
	Issue(uuid.UUID) (string, time.Duration, error)
}

type Auth struct {
	users     UserRepository
	passwords Passwords
	issuer    TokenIssuer
}

type RegisteredUser struct {
	ID        uuid.UUID
	Email     string
	CreatedAt time.Time
}

func New(users UserRepository, passwords Passwords, issuer TokenIssuer) *Auth {
	return &Auth{users: users, passwords: passwords, issuer: issuer}
}

const maxEmailBytes = 254

// Older registrations could expand in bytes after ICU lowercasing. Permit
// those stored spellings at login while still bounding the parsed input.
func valid(email, password string) bool {
	if len(email) > utf8.UTFMax*maxEmailBytes || utf8.RuneCountInString(email) > maxEmailBytes || len(password) == 0 || len(password) > 72 || !utf8.ValidString(password) || !utf8.ValidString(email) {
		return false
	}
	address, err := mail.ParseAddress(email)
	return err == nil && address.Address == email && !strings.ContainsRune(email, 0)
}

func (a *Auth) Register(ctx context.Context, email, password string) (RegisteredUser, error) {
	email = strings.TrimSpace(email)
	// Check both byte lengths before bcrypt. PostgreSQL remains the authority
	// for the persisted spelling and the unique constraint.
	if len(email) > maxEmailBytes || !valid(email, password) || len(password) < 8 ||
		len(cases.Lower(language.Und).String(email)) > maxEmailBytes {
		return RegisteredUser{}, domain.ErrInvalidUser
	}
	if err := ctx.Err(); err != nil {
		return RegisteredUser{}, err
	}
	hash, err := a.passwords.Hash(password)
	if err != nil {
		return RegisteredUser{}, err
	}
	if err := ctx.Err(); err != nil {
		return RegisteredUser{}, err
	}
	user, err := a.users.Create(ctx, email, hash)
	if err != nil {
		return RegisteredUser{}, err
	}
	return RegisteredUser{ID: user.ID, Email: user.Email, CreatedAt: user.CreatedAt}, nil
}

func (a *Auth) Login(ctx context.Context, email, password string) (string, time.Duration, error) {
	email = strings.TrimSpace(email)
	if !valid(email, password) {
		return "", 0, domain.ErrInvalidUser
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	user, err := a.users.GetByEmail(ctx, email)
	missing := errors.Is(err, domain.ErrUserNotFound)
	if err != nil && !missing {
		return "", 0, err
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	hash := user.PasswordHash
	if missing {
		hash = a.passwords.DummyHash()
	}
	err = a.passwords.Compare(hash, password)
	if ctx.Err() != nil {
		return "", 0, ctx.Err()
	}
	if err != nil {
		return "", 0, err
	}
	if missing {
		return "", 0, domain.ErrInvalidCredentials
	}
	token, ttl, err := a.issuer.Issue(user.ID)
	if err != nil {
		return "", 0, err
	}
	if ctx.Err() != nil {
		return "", 0, ctx.Err()
	}
	return token, ttl, nil
}
