package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/auth/internal/domain"
)

type repository struct {
	UserRepository
	user    domain.User
	failure error
	created bool
}

func (r *repository) Create(_ context.Context, email string, hash domain.PasswordHash) (domain.User, error) {
	if r.failure != nil {
		return domain.User{}, r.failure
	}
	r.created = true
	r.user = domain.User{ID: uuid.New(), Email: strings.ToLower(email), PasswordHash: hash, CreatedAt: time.Now()}
	return r.user, nil
}
func (r *repository) GetByEmail(_ context.Context, email string) (domain.User, error) {
	if r.failure != nil {
		return domain.User{}, r.failure
	}
	if !strings.EqualFold(email, r.user.Email) {
		return domain.User{}, domain.ErrUserNotFound
	}
	return r.user, nil
}

type passwords struct {
	seen     string
	compared domain.PasswordHash
	fail     error
}

func (p *passwords) Hash(s string) (domain.PasswordHash, error) { p.seen = s; return "encoded", p.fail }
func (p *passwords) Compare(hash domain.PasswordHash, s string) error {
	p.compared = hash
	if p.fail != nil {
		return p.fail
	}
	if hash != "encoded" || p.seen != s {
		return domain.ErrInvalidCredentials
	}
	return nil
}
func (*passwords) DummyHash() domain.PasswordHash { return "placeholder" }

type issuer struct {
	id  uuid.UUID
	err error
}

func (i *issuer) Issue(id uuid.UUID) (string, time.Duration, error) {
	i.id = id
	return "issued", time.Minute, i.err
}

func TestRegistration(t *testing.T) {
	valid := "user@example.test"
	edge := strings.Repeat("ж", 36)
	for _, tc := range []struct {
		name, email, password string
		ok                    bool
	}{
		{"expands after lowercase", strings.Repeat("İ", 90) + "@example.test", "password", false},
		{"ordinary", " User@EXAMPLE.test ", " pass word ", true}, {"unicode", valid, "пароль для теста", true}, {"72 bytes", valid, edge, true},
		{"73 bytes", valid, edge + "a", false}, {"short", valid, "1234567", false}, {"empty", valid, "", false},
		{"bad address", "missing", "12345678", false}, {"display name", "Name <user@example.test>", "12345678", false}, {"blank address", " ", "12345678", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			users := new(repository)
			p := new(passwords)
			result, err := New(users, p, new(issuer)).Register(t.Context(), tc.email, tc.password)
			if tc.ok {
				if err != nil || result.Email != valid || result.ID == uuid.Nil || p.seen != tc.password || users.user.PasswordHash != "encoded" {
					t.Fatal("registration or hashing mismatch")
				}
			} else if !errors.Is(err, domain.ErrInvalidUser) || users.created || p.seen != "" {
				t.Fatal("invalid input reached hashing or persistence")
			}
		})
	}
}
func TestLogin(t *testing.T) {
	infra := errors.New("internal")
	for _, tc := range []struct {
		name                        string
		lookup, compare, sign, want error
		compared                    domain.PasswordHash
	}{
		{"ok", nil, nil, nil, nil, "encoded"},
		{"unknown", domain.ErrUserNotFound, nil, nil, domain.ErrInvalidCredentials, "placeholder"},
		{"wrong password", nil, domain.ErrInvalidCredentials, nil, domain.ErrInvalidCredentials, "encoded"},
		{"damaged hash", nil, infra, nil, infra, "encoded"}, {"repository error", infra, nil, nil, infra, ""}, {"signer error", nil, nil, infra, infra, "encoded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			users := &repository{user: domain.User{ID: uuid.New(), Email: "user@example.test", PasswordHash: "encoded"}, failure: tc.lookup}
			p := &passwords{seen: " pass word ", fail: tc.compare}
			tokens := &issuer{err: tc.sign}
			raw, ttl, err := New(users, p, tokens).Login(t.Context(), " USER@example.test ", p.seen)
			if !errors.Is(err, tc.want) || p.compared != tc.compared {
				t.Fatal("login classification or dummy check")
			}
			if err == nil && (raw != "issued" || ttl != time.Minute || tokens.id != users.user.ID) {
				t.Fatal("token identity")
			}
			if err != nil && (raw != "" || ttl != 0 || tc.sign == nil && tokens.id != uuid.Nil) {
				t.Fatal("token issued on failure")
			}
		})
	}
}
func TestAuthCancellationAndFailure(t *testing.T) {
	users := new(repository)
	p := new(passwords)
	a := New(users, p, new(issuer))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.Register(ctx, "user@example.test", "password"); !errors.Is(err, context.Canceled) {
		t.Fatal("register cancellation")
	}
	if _, _, err := a.Login(ctx, "user@example.test", "password"); !errors.Is(err, context.Canceled) {
		t.Fatal("login cancellation")
	}
	if _, _, err := a.Login(t.Context(), "", ""); !errors.Is(err, domain.ErrInvalidUser) {
		t.Fatal("invalid login")
	}
	p.fail = errors.New("hashing")
	if _, err := a.Register(t.Context(), "user@example.test", "password"); !errors.Is(err, p.fail) || users.created {
		t.Fatal("write after hashing failure")
	}
	p.fail = nil
	users.failure = domain.ErrEmailAlreadyExists
	if _, err := a.Register(t.Context(), "user@example.test", "password"); !errors.Is(err, users.failure) {
		t.Fatal("missing conflict")
	}
}
func TestLoginLegacyNormalizedAddress(t *testing.T) {
	email := strings.Repeat("i\u0307", 90) + "@example.test"
	users := &repository{user: domain.User{ID: uuid.New(), Email: email, PasswordHash: "encoded"}}
	a := New(users, &passwords{seen: "password"}, new(issuer))
	if _, _, err := a.Login(t.Context(), email, "password"); err != nil {
		t.Fatal("existing normalized address rejected")
	}
	if _, err := a.Register(t.Context(), email, "password"); !errors.Is(err, domain.ErrInvalidUser) {
		t.Fatal("oversized registration accepted")
	}
}
