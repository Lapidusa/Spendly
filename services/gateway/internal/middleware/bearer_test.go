package middleware

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/internal/accessjwt"
	"github.com/Lapidusa/Spendly/internal/keypair"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

func TestBearer(t *testing.T) {
	private, public, err := keypair.Complete("", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("JWT_PRIVATE_KEY_BASE64", private)
	t.Setenv("JWT_PUBLIC_KEY_BASE64", public)
	signer, err := accessjwt.LoadSigner()
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := accessjwt.LoadVerifier(time.Now)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	token, _, err := signer.Issue(id)
	if err != nil {
		t.Fatal("signing failed")
	}
	valid := "Bearer " + token
	for _, tc := range []struct {
		name    string
		headers []string
		allowed bool
	}{
		{"valid", []string{valid}, true}, {"lowercase scheme", []string{"bearer " + token}, true},
		{"missing", nil, false}, {"duplicate", []string{valid, valid}, false}, {"empty", []string{"Bearer "}, false},
		{"wrong scheme", []string{"Basic " + token}, false}, {"bad token", []string{"Bearer bad"}, false},
		{"multiple values", []string{valid + ", " + valid}, false}, {"extra space", []string{"Bearer  " + token}, false},
		{"extra token", []string{valid + " " + token}, false}, {"trailing whitespace", []string{valid + " "}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			deadline, _ := ctx.Deadline()
			req := httptest.NewRequestWithContext(ctx, "GET", "/me?token="+token, strings.NewReader(token))
			for _, h := range tc.headers {
				req.Header.Add("Authorization", h)
			}
			req.Header.Set("X-User-ID", uuid.NewString())
			called := false
			w := httptest.NewRecorder()
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				got, ok := rpcmeta.User(r.Context())
				d, _ := r.Context().Deadline()
				if !ok || got != id || !d.Equal(deadline) || rpcmeta.RequestID(r.Context()) != w.Header().Get("X-Request-ID") {
					t.Fatal("context mismatch")
				}
				cancel()
				if r.Context().Err() != context.Canceled {
					t.Fatal("cancellation lost")
				}
				w.WriteHeader(204)
			})
			RequestID(Bearer(slog.Default(), verifier)(next)).ServeHTTP(w, req)
			if called != tc.allowed {
				t.Fatal("incorrect access control")
			}
			if tc.allowed && w.Code != 204 {
				t.Fatal("unexpected success status")
			}
			if !tc.allowed {
				var body struct{ Error response.ErrorBody }
				if w.Code != 401 || w.Header().Get("WWW-Authenticate") != "Bearer" || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Error.Code != "UNAUTHENTICATED" || body.Error.RequestID != w.Header().Get("X-Request-ID") || strings.Contains(w.Body.String(), token) {
					t.Fatal("incorrect challenge")
				}
			}
		})
	}
}
