package password

import (
	"crypto/rand"
	"errors"
	"strconv"

	"golang.org/x/crypto/bcrypt"

	"github.com/Lapidusa/Spendly/internal/settings"
	"github.com/Lapidusa/Spendly/services/auth/internal/domain"
)

type Bcrypt struct {
	cost  int
	dummy domain.PasswordHash
}

func Load() (*Bcrypt, error) {
	cost, err := strconv.Atoi(settings.String("BCRYPT_COST", "12"))
	if err != nil || cost < 10 || cost > 14 {
		return nil, errors.New("BCRYPT_COST must be between 10 and 14")
	}
	b := &Bcrypt{cost: cost}
	b.dummy, err = b.Hash(rand.Text())
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (b *Bcrypt) Hash(password string) (domain.PasswordHash, error) {
	data, err := bcrypt.GenerateFromPassword([]byte(password), b.cost)
	if err != nil {
		return "", errors.New("password hashing failed")
	}
	return domain.PasswordHash(data), nil
}

func (b *Bcrypt) Compare(hash domain.PasswordHash, password string) error {
	// Reject malformed or impractically expensive records before hashing.
	encoded := []byte(hash)
	cost, err := bcrypt.Cost(encoded)
	if err != nil || cost > 14 || len(encoded) != 60 {
		return errors.New("invalid stored password hash")
	}
	err = bcrypt.CompareHashAndPassword(encoded, []byte(password))
	if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
		return domain.ErrInvalidCredentials
	}
	if err != nil {
		return errors.New("password verification failed")
	}
	return nil
}

// DummyHash is computed once at startup at the same cost as new registrations.
func (b *Bcrypt) DummyHash() domain.PasswordHash { return b.dummy }
