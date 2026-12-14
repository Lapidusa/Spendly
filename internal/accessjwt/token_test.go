package accessjwt

import (
	"crypto/rand"
	"crypto/rsa"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/internal/keypair"
)

func configure(t *testing.T) {
	t.Helper()
	private, public, err := keypair.Complete("", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("JWT_PRIVATE_KEY_BASE64", private)
	t.Setenv("JWT_PUBLIC_KEY_BASE64", public)
	t.Setenv("JWT_ISSUER", "test-issuer")
	t.Setenv("JWT_AUDIENCE", "test-audience")
	t.Setenv("JWT_ACCESS_TTL", "15m")
}

func TestClaimsAndSignature(t *testing.T) {
	configure(t)
	now := time.Unix(1800000000, 0).UTC()
	signer, err := LoadSigner()
	if err != nil {
		t.Fatal(err)
	}
	signer.now = func() time.Time { return now }
	verifier, err := LoadVerifier(signer.now)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	raw, ttl, err := signer.Issue(id)
	if err != nil || ttl != 15*time.Minute {
		t.Fatal("signing")
	}
	if got, ok := verifier.Verify(raw); !ok || got != id {
		t.Fatal("invalid identity")
	}
	if _, _, err := signer.Issue(uuid.Nil); err == nil {
		t.Fatal("signed empty UUID")
	}
	now = now.Add(ttl - time.Second)
	if _, ok := verifier.Verify(raw); !ok {
		t.Fatal("premature expiration")
	}
	now = now.Add(time.Second)
	if _, ok := verifier.Verify(raw); ok {
		t.Fatal("accepted at expiration")
	}
	now = now.Add(-ttl)
	foreign, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal("test key generation")
	}
	valid := jwt.MapClaims{"sub": id.String(), "iss": signer.issuer, "aud": signer.audience, "iat": now.Unix(), "exp": now.Add(ttl).Unix()}
	for _, tc := range []struct {
		name, claim string
		value       any
	}{
		{"missing sub", "sub", nil}, {"missing exp", "exp", nil}, {"missing iat", "iat", nil}, {"missing iss", "iss", nil}, {"missing aud", "aud", nil},
		{"empty sub", "sub", ""}, {"nil UUID", "sub", uuid.Nil.String()}, {"invalid sub", "sub", "not-a-uuid"}, {"noncanonical sub", "sub", strings.ReplaceAll(id.String(), "-", "")},
		{"wrong audience", "aud", "other"}, {"wrong issuer", "iss", "other"}, {"expired", "exp", now.Unix() - 1}, {"future issue", "iat", now.Unix() + 1}, {"future activation", "nbf", now.Unix() + 1},
		{"malformed issued at", "iat", "yesterday"}, {"null subject", "sub", 123},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := jwt.MapClaims{}
			for k, v := range valid {
				claims[k] = v
			}
			if tc.value == nil {
				delete(claims, tc.claim)
			} else {
				claims[tc.claim] = tc.value
			}
			value, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(signer.key)
			if err != nil {
				t.Fatal("test signing failed")
			}
			if _, ok := verifier.Verify(value); ok {
				t.Fatal("invalid claim accepted")
			}
		})
	}
	for _, tc := range []struct {
		name   string
		method jwt.SigningMethod
		key    any
	}{
		{"foreign key", jwt.SigningMethodRS256, foreign}, {"wrong algorithm", jwt.SigningMethodRS512, signer.key}, {"symmetric", jwt.SigningMethodHS256, []byte(rand.Text())},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value, err := jwt.NewWithClaims(tc.method, valid).SignedString(tc.key)
			if err != nil {
				t.Fatal("test signing failed")
			}
			if _, ok := verifier.Verify(value); ok {
				t.Fatal("signature accepted")
			}
		})
	}
	parts := strings.Split(raw, ".")
	parts[2] = "AAAA" + parts[2][4:]
	if _, ok := verifier.Verify(strings.Join(parts, ".")); ok {
		t.Fatal("modified signature accepted")
	}
}

func TestInvalidConfiguration(t *testing.T) {
	configure(t)
	for _, tc := range []struct {
		key, value   string
		sign, verify bool
	}{
		{"JWT_ACCESS_TTL", "0s", true, false}, {"JWT_ACCESS_TTL", "1500ms", true, false}, {"JWT_ACCESS_TTL", "invalid", true, false},
		{"JWT_ISSUER", " ", true, true}, {"JWT_AUDIENCE", "", true, true}, {"JWT_PRIVATE_KEY_BASE64", "broken", true, false}, {"JWT_PUBLIC_KEY_BASE64", "broken", false, true},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			_, signErr := LoadSigner()
			_, verifyErr := LoadVerifier(time.Now)
			if (signErr != nil) != tc.sign || (verifyErr != nil) != tc.verify {
				t.Fatal("incorrect configuration validation")
			}
		})
	}
}
