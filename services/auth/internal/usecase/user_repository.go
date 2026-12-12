package usecase

import (
	"context"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/auth/internal/domain"
)

type UserRepository interface {
	Create(context.Context, string, domain.PasswordHash) (domain.User, error)
	GetByID(context.Context, uuid.UUID) (domain.User, error)
	GetByEmail(context.Context, string) (domain.User, error)
}
