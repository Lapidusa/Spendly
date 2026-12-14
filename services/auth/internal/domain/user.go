package domain

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

var (
	ErrUserNotFound       = errors.New("user not found")
	ErrEmailAlreadyExists = errors.New("email already registered")
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrInvalidUser        = errors.New("invalid user")
)

type PasswordHash string

func (PasswordHash) MarshalJSON() ([]byte, error) { return []byte(`"[redacted]"`), nil }

func (PasswordHash) Format(s fmt.State, _ rune) { _, _ = io.WriteString(s, "[redacted]") }
func (PasswordHash) LogValue() slog.Value       { return slog.StringValue("[redacted]") }

type User struct {
	ID                   uuid.UUID
	Email                string
	PasswordHash         PasswordHash `json:"-"`
	CreatedAt, UpdatedAt time.Time
}
