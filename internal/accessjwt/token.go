// Package accessjwt handles the signed identity exchanged by Auth and Gateway.
package accessjwt

import (
	"crypto/rsa"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/internal/keypair"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/internal/settings"
)

type Signer struct {
	key              *rsa.PrivateKey
	issuer, audience string
	ttl              time.Duration
	now              func() time.Time
}

func scope() (string, string, error) {
	issuer := settings.String("JWT_ISSUER", "spendly-auth")
	audience := settings.String("JWT_AUDIENCE", "spendly-gateway")
	if strings.TrimSpace(issuer) == "" || strings.TrimSpace(audience) == "" {
		return "", "", errors.New("JWT_ISSUER and JWT_AUDIENCE must be nonempty")
	}
	return issuer, audience, nil
}

func LoadSigner() (*Signer, error) {
	issuer, audience, err := scope()
	if err != nil {
		return nil, err
	}
	ttl, err := settings.Duration("JWT_ACCESS_TTL", 15*time.Minute)
	if err != nil || ttl%time.Second != 0 {
		return nil, errors.New("JWT_ACCESS_TTL must be a positive whole number of seconds")
	}
	key, err := keypair.Private(os.Getenv("JWT_PRIVATE_KEY_BASE64"))
	if err != nil {
		return nil, err
	}
	return &Signer{key: key, issuer: issuer, audience: audience, ttl: ttl, now: time.Now}, nil
}

func (s *Signer) Issue(id uuid.UUID) (string, time.Duration, error) {
	if id == uuid.Nil {
		return "", 0, errors.New("missing token subject")
	}
	issued := s.now().UTC().Truncate(time.Second)
	claims := jwt.RegisteredClaims{
		Issuer: s.issuer, Audience: jwt.ClaimStrings{s.audience}, Subject: id.String(),
		IssuedAt: jwt.NewNumericDate(issued), ExpiresAt: jwt.NewNumericDate(issued.Add(s.ttl)),
	}
	value, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(s.key)
	if err != nil {
		return "", 0, errors.New("token signing failed")
	}
	return value, s.ttl, nil
}

type Verifier struct {
	key    *rsa.PublicKey
	parser *jwt.Parser
}

func LoadVerifier(now func() time.Time) (*Verifier, error) {
	issuer, audience, err := scope()
	if err != nil {
		return nil, err
	}
	key, err := keypair.Public(os.Getenv("JWT_PUBLIC_KEY_BASE64"))
	if err != nil {
		return nil, err
	}
	parser := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(issuer), jwt.WithAudience(audience),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithTimeFunc(now), jwt.WithStrictDecoding())
	return &Verifier{key: key, parser: parser}, nil
}

func (v *Verifier) Verify(raw string) (uuid.UUID, bool) {
	claims := new(jwt.RegisteredClaims)
	token, err := v.parser.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return v.key, nil })
	if err != nil || !token.Valid || claims.IssuedAt == nil || claims.ExpiresAt == nil || !claims.ExpiresAt.After(claims.IssuedAt.Time) {
		return uuid.Nil, false
	}
	return rpcmeta.ParseID(claims.Subject)
}
