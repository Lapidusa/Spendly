package transportgrpc

import (
	"context"
	"errors"
	pb "github.com/Lapidusa/Spendly/gen/go/auth/v1"
	"github.com/Lapidusa/Spendly/internal/database"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/services/auth/internal/domain"
	"google.golang.org/grpc"
)

type Server struct {
	pb.UnimplementedAuthServiceServer
}

func Register(reg grpc.ServiceRegistrar) { pb.RegisterAuthServiceServer(reg, &Server{}) }
func MapError(err error) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, domain.ErrUserNotFound):
		return rpcfault.Named("USER_NOT_FOUND").Err()
	case errors.Is(err, domain.ErrEmailAlreadyExists):
		return rpcfault.Named("EMAIL_ALREADY_EXISTS").Err()
	case errors.Is(err, domain.ErrInvalidUser):
		return rpcfault.Named("VALIDATION_ERROR").Err()
	case errors.Is(err, database.ErrRetryable):
		return rpcfault.Named("CONFLICT").Err()
	}
	return err
}
