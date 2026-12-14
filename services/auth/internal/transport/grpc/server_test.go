package transportgrpc

import (
	"fmt"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/services/auth/internal/domain"
	"testing"
)

func TestAuthDomainErrors(t *testing.T) {
	for err, reason := range map[error]string{domain.ErrUserNotFound: "USER_NOT_FOUND", domain.ErrEmailAlreadyExists: "EMAIL_ALREADY_EXISTS", domain.ErrInvalidUser: "VALIDATION_ERROR"} {
		if got := rpcfault.From(MapError(fmt.Errorf("private: %w", err))).Reason; got != reason {
			t.Fatal(got, reason)
		}
	}
}
