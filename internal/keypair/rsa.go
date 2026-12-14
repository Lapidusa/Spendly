// Package keypair handles Spendly's Base64-encoded RSA PEM configuration.
package keypair

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
)

const minBits = 2048

func decode(value, kind string) []byte {
	data, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || !bytes.HasPrefix(data, []byte("-----BEGIN "+kind+"-----")) {
		return nil
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != kind || len(bytes.TrimSpace(rest)) != 0 || len(block.Headers) != 0 {
		return nil
	}
	return block.Bytes
}

func Private(value string) (*rsa.PrivateKey, error) {
	parsed, err := x509.ParsePKCS8PrivateKey(decode(value, "PRIVATE KEY"))
	key, ok := parsed.(*rsa.PrivateKey)
	if err != nil || !ok || key.N.BitLen() < minBits || key.Validate() != nil {
		return nil, errors.New("invalid JWT_PRIVATE_KEY_BASE64: expected RSA PKCS#8, at least 2048 bits")
	}
	return key, nil
}

func Public(value string) (*rsa.PublicKey, error) {
	parsed, err := x509.ParsePKIXPublicKey(decode(value, "PUBLIC KEY"))
	key, ok := parsed.(*rsa.PublicKey)
	if err != nil || !ok || key.N.BitLen() < minBits || key.N.Bit(0) == 0 || key.E < 3 || key.E%2 == 0 {
		return nil, errors.New("invalid JWT_PUBLIC_KEY_BASE64: expected RSA PKIX, at least 2048 bits")
	}
	return key, nil
}

func encode(kind string, data []byte) string {
	return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}))
}

// Complete validates existing values before creating any missing key material.
func Complete(private, public string) (string, string, error) {
	var key *rsa.PrivateKey
	var err error
	if private == "" {
		if public != "" {
			return "", "", errors.New("public JWT key exists without a private key")
		}
		key, err = rsa.GenerateKey(rand.Reader, minBits)
		if err != nil {
			return "", "", errors.New("RSA key generation failed")
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return "", "", errors.New("RSA key encoding failed")
		}
		private = encode("PRIVATE KEY", der)
	} else {
		key, err = Private(private)
		if err != nil {
			return "", "", err
		}
	}
	if public != "" {
		pub, err := Public(public)
		if err != nil {
			return "", "", err
		}
		if !key.PublicKey.Equal(pub) {
			return "", "", errors.New("JWT keys do not match")
		}
		return private, public, nil
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", "", errors.New("RSA public key encoding failed")
	}
	return private, encode("PUBLIC KEY", der), nil
}
