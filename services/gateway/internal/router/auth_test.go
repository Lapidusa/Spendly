package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/Lapidusa/Spendly/gen/go/auth/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

type testAuth struct {
	err       error
	calls     int
	requestID string
}

func (a *testAuth) Register(ctx context.Context, in *pb.RegisterRequest, _ ...grpc.CallOption) (*pb.RegisterResponse, error) {
	a.calls++
	a.requestID = rpcmeta.RequestID(ctx)
	return &pb.RegisterResponse{User: &pb.User{Id: uuid.NewString(), Email: in.Email}}, a.err
}
func (a *testAuth) Login(ctx context.Context, in *pb.LoginRequest, _ ...grpc.CallOption) (*pb.LoginResponse, error) {
	a.calls++
	a.requestID = rpcmeta.RequestID(ctx)
	return &pb.LoginResponse{Token: &pb.AccessToken{AccessToken: "sensitive-token", TokenType: "Bearer", ExpiresIn: 900}}, a.err
}
func TestAuthHTTP(t *testing.T) {
	const good = `{"email":"user@example.test","password":"sensitive-password"}`
	const media = "application/json; charset=utf-8"
	for _, tc := range []struct {
		name, path, body, content string
		rpcErr                    error
		want                      int
		code                      string
		calls                     int
	}{
		{"created", "register", good, media, nil, 201, "", 1},
		{"login", "login", good, media, nil, 200, "", 1},
		{"blank", "register", "{}", media, nil, 400, "VALIDATION_ERROR", 0},
		{"missing password", "login", `{"email":"a@b.test"}`, media, nil, 400, "VALIDATION_ERROR", 0},
		{"unexpected ID", "register", good[:len(good)-1] + `,"user_id":"foo"}`, media, nil, 400, "VALIDATION_ERROR", 0},
		{"unexpected hash", "register", good[:len(good)-1] + `,"password_hash":"foo"}`, media, nil, 400, "VALIDATION_ERROR", 0},
		{"duplicate email", "register", good[:len(good)-1] + `,"email":"a@b.test"}`, media, nil, 400, "VALIDATION_ERROR", 0},
		{"bad type", "login", `{"email":123,"password":"secret"}`, media, nil, 400, "VALIDATION_ERROR", 0},
		{"extra JSON", "register", good + "{}", media, nil, 400, "VALIDATION_ERROR", 0},
		{"malformed", "register", good + "!", media, nil, 400, "VALIDATION_ERROR", 0},
		{"array", "register", "[]", media, nil, 400, "VALIDATION_ERROR", 0},
		{"body limit", "register", strings.Repeat(" ", 16385), media, nil, 413, "PAYLOAD_TOO_LARGE", 0},
		{"content type", "register", good, "text/plain", nil, 415, "UNSUPPORTED_MEDIA_TYPE", 0},
		{"conflict", "register", good, media, rpcfault.Named("EMAIL_ALREADY_EXISTS").Err(), 409, "EMAIL_ALREADY_EXISTS", 1},
		{"credentials", "login", good, media, rpcfault.Named("INVALID_CREDENTIALS").Err(), 401, "INVALID_CREDENTIALS", 1},
		{"unavailable", "login", good, media, status.Error(codes.Unavailable, "sensitive-service"), 503, "SERVICE_UNAVAILABLE", 1},
		{"timeout", "login", good, media, context.DeadlineExceeded, 504, "DEADLINE_EXCEEDED", 1},
		{"internal", "login", good, media, errors.New("sensitive-SQL"), 500, "INTERNAL_ERROR", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			auth := &testAuth{err: tc.rpcErr}
			r := New(slog.New(slog.NewJSONHandler(&logs, nil)), func(context.Context) error { return nil }, auth, nil, nil)
			req := httptest.NewRequest("POST", "/api/auth/"+tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.content)
			req.Header.Set("Authorization", "sensitive-header")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			id := w.Header().Get("X-Request-ID")
			if _, ok := rpcmeta.ParseID(id); !ok || w.Code != tc.want || auth.calls != tc.calls || tc.calls == 1 && auth.requestID != id || w.Header().Get("Content-Type") != "application/json" {
				t.Fatal("HTTP status or request ID mismatch", w.Code)
			}
			if strings.Contains(logs.String(), "sensitive-") || strings.Contains(w.Body.String(), "sensitive-password") {
				t.Fatal("private data exposed")
			}
			if tc.want >= 400 {
				var b struct{ Error response.ErrorBody }
				if json.Unmarshal(w.Body.Bytes(), &b) != nil || b.Error.Code != tc.code || b.Error.RequestID != id || strings.Contains(w.Body.String(), "sensitive-") {
					t.Fatal("error mapping")
				}
				return
			}
			var fields map[string]any
			if json.Unmarshal(w.Body.Bytes(), &fields) != nil {
				t.Fatal("invalid JSON")
			}
			if tc.want == 201 && (len(fields) != 2 || fields["id"] == nil || fields["email"] != "user@example.test") {
				t.Fatal("registration DTO")
			}
			if tc.want == 200 && (len(fields) != 3 || fields["access_token"] != "sensitive-token" || fields["token_type"] != "Bearer" || fields["expires_in"] != float64(900) || w.Header().Get("Cache-Control") != "no-store") {
				t.Fatal("login DTO")
			}
		})
	}
}
