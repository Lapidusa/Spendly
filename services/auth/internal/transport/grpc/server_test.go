package transportgrpc

import (
	"context"
	"fmt"
	"time"

	pb "github.com/Lapidusa/Spendly/gen/go/auth/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/services/auth/internal/domain"
	"github.com/Lapidusa/Spendly/services/auth/internal/usecase"
	"github.com/google/uuid"
	"testing"
)

func TestAuthDomainErrors(t *testing.T) {
	for err, reason := range map[error]string{domain.ErrUserNotFound: "USER_NOT_FOUND", domain.ErrEmailAlreadyExists: "EMAIL_ALREADY_EXISTS", domain.ErrInvalidUser: "VALIDATION_ERROR", domain.ErrInvalidCredentials: "INVALID_CREDENTIALS"} {
		if got := rpcfault.From(MapError(fmt.Errorf("private: %w", err))).Reason; got != reason {
			t.Fatal(got, reason)
		}
	}
}

type accounts struct {
	usecase.UserRepository
	user domain.User
}

func (a *accounts) Create(_ context.Context, email string, hash domain.PasswordHash) (domain.User, error) {
	a.user = domain.User{ID: uuid.New(), Email: email, PasswordHash: hash, CreatedAt: time.Now()}
	return a.user, nil
}
func (a *accounts) GetByEmail(context.Context, string) (domain.User, error) { return a.user, nil }

type testPasswords struct{}

func (testPasswords) Hash(string) (domain.PasswordHash, error)  { return "encoded", nil }
func (testPasswords) Compare(domain.PasswordHash, string) error { return nil }
func (testPasswords) DummyHash() domain.PasswordHash            { return "placeholder" }

type testIssuer struct{}

func (testIssuer) Issue(uuid.UUID) (string, time.Duration, error) {
	return "test-token", 15 * time.Minute, nil
}

func TestAuthMessages(t *testing.T) {
	repo := new(accounts)
	server := Server{ready: func() bool { return true }, auth: usecase.New(repo, testPasswords{}, testIssuer{})}
	ctx := t.Context()
	if _, err := server.Register(ctx, &pb.RegisterRequest{}); err != domain.ErrInvalidUser {
		t.Fatal("empty registration")
	}
	if _, err := server.Login(ctx, &pb.LoginRequest{}); err != domain.ErrInvalidUser {
		t.Fatal("empty login")
	}
	const email = "user@example.test"
	user, err := server.Register(ctx, &pb.RegisterRequest{Email: email, Password: "example-password"})
	if err != nil || user.User.Id != repo.user.ID.String() || user.User.Email != email || !user.User.CreatedAt.AsTime().Equal(repo.user.CreatedAt) {
		t.Fatal("user mapping")
	}
	result, err := server.Login(ctx, &pb.LoginRequest{Email: email, Password: "example-password"})
	if err != nil || result.Token.TokenType != "Bearer" || result.Token.ExpiresIn != 900 || result.Token.AccessToken == "" {
		t.Fatal("token mapping")
	}
}
func TestUnavailableAuthStorage(t *testing.T) {
	server := Server{ready: func() bool { return false }}
	_, registerErr := server.Register(t.Context(), &pb.RegisterRequest{})
	_, loginErr := server.Login(t.Context(), &pb.LoginRequest{})
	for _, err := range []error{registerErr, loginErr} {
		if rpcfault.From(err).Reason != "SERVICE_UNAVAILABLE" {
			t.Fatal("request reached unavailable storage")
		}
	}
}
