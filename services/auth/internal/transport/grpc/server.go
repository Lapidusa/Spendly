package transportgrpc

import (
	"context"
	"errors"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/Lapidusa/Spendly/gen/go/auth/v1"
	"github.com/Lapidusa/Spendly/internal/database"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/services/auth/internal/domain"
	"github.com/Lapidusa/Spendly/services/auth/internal/usecase"
)

type Server struct {
	pb.UnimplementedAuthServiceServer
	auth  *usecase.Auth
	ready func() bool
}

func Bind(reg grpc.ServiceRegistrar, auth *usecase.Auth, ready func() bool) {
	pb.RegisterAuthServiceServer(reg, &Server{auth: auth, ready: ready})
}

func (s *Server) Register(ctx context.Context, in *pb.RegisterRequest) (*pb.RegisterResponse, error) {
	if !s.ready() {
		return nil, rpcfault.Named("SERVICE_UNAVAILABLE").Err()
	}
	user, err := s.auth.Register(ctx, in.GetEmail(), in.GetPassword())
	if err != nil {
		return nil, err
	}
	return &pb.RegisterResponse{User: &pb.User{Id: user.ID.String(), Email: user.Email, CreatedAt: timestamppb.New(user.CreatedAt.UTC())}}, nil
}

func (s *Server) Login(ctx context.Context, in *pb.LoginRequest) (*pb.LoginResponse, error) {
	if !s.ready() {
		return nil, rpcfault.Named("SERVICE_UNAVAILABLE").Err()
	}
	value, ttl, err := s.auth.Login(ctx, in.GetEmail(), in.GetPassword())
	if err != nil {
		return nil, err
	}
	return &pb.LoginResponse{Token: &pb.AccessToken{AccessToken: value, TokenType: "Bearer", ExpiresIn: int64(ttl / time.Second)}}, nil
}

func MapError(err error) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, domain.ErrInvalidCredentials):
		return rpcfault.Named("INVALID_CREDENTIALS").Err()
	case errors.Is(err, domain.ErrUserNotFound):
		return rpcfault.Named("USER_NOT_FOUND").Err()
	case errors.Is(err, domain.ErrEmailAlreadyExists):
		return rpcfault.Named("EMAIL_ALREADY_EXISTS").Err()
	case errors.Is(err, domain.ErrInvalidUser):
		return rpcfault.Named("VALIDATION_ERROR").Err()
	case errors.Is(err, database.ErrUnavailable):
		return rpcfault.Named("SERVICE_UNAVAILABLE").Err()
	case errors.Is(err, database.ErrRetryable):
		return rpcfault.Named("CONFLICT").Err()
	}
	return err
}
