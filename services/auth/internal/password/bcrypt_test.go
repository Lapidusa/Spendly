package password

import (
	"crypto/rand"
	"errors"
	"github.com/Lapidusa/Spendly/services/auth/internal/domain"
	"golang.org/x/crypto/bcrypt"
	"testing"
)

func TestBcryptPolicy(t *testing.T) {
	for _, cost := range []string{"", "x", "4", "9", "15", "32"} {
		t.Setenv("BCRYPT_COST", cost)
		if _, err := Load(); err == nil {
			t.Fatal("invalid cost")
		}
	}
	t.Setenv("BCRYPT_COST", "10")
	p, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	secret := " " + rand.Text() + " "
	hash, err := p.Hash(secret)
	if err != nil || string(hash) == secret || p.Compare(hash, secret) != nil {
		t.Fatal("bcrypt round trip")
	}
	if !errors.Is(p.Compare(hash, secret[1:]), domain.ErrInvalidCredentials) {
		t.Fatal("changed password accepted")
	}
	if err := p.Compare("bad hash", secret); err == nil || errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatal("hash corruption classified as a mismatch")
	}
	cost, err := bcrypt.Cost([]byte(p.DummyHash()))
	if err != nil || cost != 10 || p.DummyHash() != p.DummyHash() {
		t.Fatal("dummy hash")
	}
}
