//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	authv1 "github.com/Lapidusa/Spendly/gen/go/auth/v1"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

// This file exists only in the disposable runner volume across Compose restarts.
const sessionPath = "/state/identity.json"

type identity struct{ Email, ID, Token string }
type authResult struct {
	Status int
	ID     string `json:"id"`
	Email  string `json:"email"`
	UserID string `json:"user_id"`
	Token  string `json:"access_token"`
	Type   string `json:"token_type"`
	TTL    int    `json:"expires_in"`
	Error  struct {
		Code      string         `json:"code"`
		Message   string         `json:"message"`
		RequestID string         `json:"request_id"`
		Details   map[string]any `json:"details"`
	} `json:"error"`
}

func requestAuth(ctx context.Context, route, email, password, token, foreign string) (authResult, error) {
	var result authResult
	method := http.MethodPost
	var body io.Reader
	if route == "me" {
		method = http.MethodGet
	} else {
		data, err := json.Marshal(map[string]string{"email": email, "password": password})
		if err != nil {
			return result, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://gateway:8080/api/auth/"+route, body)
	if err != nil {
		return result, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if foreign != "" {
		req.Header.Set("X-User-ID", foreign)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return result, errors.New("HTTP transport failed")
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&result) != nil {
		return result, errors.New("unexpected JSON response")
	}
	result.Status = resp.StatusCode
	id := resp.Header.Get("X-Request-ID")
	if _, ok := rpcmeta.ParseID(id); !ok || result.Status >= 400 && id != result.Error.RequestID {
		return result, errors.New("request ID mismatch")
	}
	if result.Status == 401 && route == "me" && resp.Header.Get("WWW-Authenticate") != "Bearer" {
		return result, errors.New("missing Bearer challenge")
	}
	if result.Status == 200 && route == "login" && (result.Type != "Bearer" || result.TTL != 900 || result.Token == "" || resp.Header.Get("Cache-Control") != "no-store") {
		return result, errors.New("incorrect token response contract")
	}
	if (route != "login" || result.Status != 200) && result.Token != "" {
		return result, errors.New("unexpected token in response")
	}
	return result, nil
}

func expectHTTP(t *testing.T, route string, want int, code, email, password, token, foreign string) authResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	start := time.Now()
	got, err := requestAuth(ctx, route, email, password, token, foreign)
	if err != nil || got.Status != want || got.Error.Code != code {
		t.Fatalf("%s: expected %d %s, received status %d, contract error=%v", route, want, code, got.Status, err != nil)
	}
	t.Logf("%s -> %d %s (%s)", route, want, code, time.Since(start).Round(time.Millisecond))
	return got
}

func TestAuthFlow(t *testing.T) {
	pool := testdb.Pool(t, "auth", false)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	password := os.Getenv("SPENDLY_TEST_PASSWORD")
	email := strings.ToLower(rand.Text()) + "@example.test"
	if password == "" {
		t.Fatal("missing test password")
	}
	// The root ICU casing of U+0130 occupies three UTF-8 bytes instead of two.
	expanded := "test@" + strings.Repeat(strings.Repeat("İ", 18)+".", 5) + "test"
	expectHTTP(t, "register", 400, "VALIDATION_ERROR", expanded, password, "", "")
	a := expectHTTP(t, "register", 201, "", "  "+strings.ToUpper(email)+"  ", password, "", "")
	if _, ok := rpcmeta.ParseID(a.ID); !ok || a.Email != email {
		t.Fatal("incorrect registration identity")
	}
	expectHTTP(t, "register", 409, "EMAIL_ALREADY_EXISTS", email, password, "", "")
	var count int
	var hash string
	if err := pool.QueryRow(ctx, "SELECT count(*),min(password_hash) FROM users WHERE email=$1", email).Scan(&count, &hash); err != nil || count != 1 || hash == password || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		t.Fatal("registration uniqueness or bcrypt verification failed")
	}
	cost, err := bcrypt.Cost([]byte(hash))
	if err != nil || strconv.Itoa(cost) != os.Getenv("SPENDLY_TEST_COST") {
		t.Fatal("unexpected hash cost")
	}
	t.Logf("one row, bcrypt cost %d verified", cost)

	wrong := expectHTTP(t, "login", 401, "INVALID_CREDENTIALS", email, rand.Text(), "", "")
	unknown := expectHTTP(t, "login", 401, "INVALID_CREDENTIALS", rand.Text()+"@example.test", password, "", "")
	wrong.Error.RequestID = ""
	unknown.Error.RequestID = ""
	if wrong.Error.Message == "" || !reflect.DeepEqual(wrong, unknown) {
		t.Fatal("credential errors distinguish users")
	}
	login := expectHTTP(t, "login", 200, "", " "+strings.ToUpper(email), password, "", "")
	expectHTTP(t, "me", 401, "UNAUTHENTICATED", "", "", "", "")

	// Two simultaneous requests reach the real unique constraint for account B.
	second := strings.ToLower(rand.Text()) + "@example.test"
	type outcome struct {
		result authResult
		err    error
	}
	results := make(chan outcome, 2)
	start := make(chan struct{})
	for _, address := range []string{second, " " + strings.ToUpper(second) + " "} {
		go func() {
			<-start
			r, e := requestAuth(ctx, "register", address, password, "", "")
			results <- outcome{r, e}
		}()
	}
	close(start)
	x, y := <-results, <-results
	if x.result.Status == 409 {
		x, y = y, x
	}
	if x.err != nil || y.err != nil || x.result.Status != 201 || y.result.Status != 409 || y.result.Error.Code != "EMAIL_ALREADY_EXISTS" {
		t.Fatal("concurrent registration did not return 201 and 409")
	}
	if pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE email=$1", second).Scan(&count) != nil || count != 1 {
		t.Fatal("concurrent registration row count")
	}
	b := x.result
	loginB := expectHTTP(t, "login", 200, "", second, password, "", "")
	if a.ID == b.ID || expectHTTP(t, "me", 200, "", "", "", login.Token, b.ID).UserID != a.ID || expectHTTP(t, "me", 200, "", "", "", loginB.Token, a.ID).UserID != b.ID {
		t.Fatal("verified identity mismatch")
	}
	t.Log("concurrent registration 201/409, one row, both verified UUIDs match")

	conn, err := grpc.NewClient("passthrough:///auth:50051", grpc.WithNoProxy(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal("gRPC client initialization failed")
	}
	defer conn.Close()
	auth := authv1.NewAuthServiceClient(conn)
	rpcEmail := strings.ToLower(rand.Text()) + "@example.test"
	registered, err := auth.Register(ctx, &authv1.RegisterRequest{Email: rpcEmail, Password: password})
	if err != nil || registered.GetUser().GetEmail() != rpcEmail || registered.GetUser().GetCreatedAt() == nil {
		t.Fatal("direct gRPC register failed")
	}
	signed, err := auth.Login(ctx, &authv1.LoginRequest{Email: rpcEmail, Password: password})
	if err != nil || expectHTTP(t, "me", 200, "", "", "", signed.GetToken().GetAccessToken(), "").UserID != registered.User.Id {
		t.Fatal("direct RPC identity mismatch")
	}
	data, err := json.Marshal(identity{email, a.ID, login.Token})
	if err != nil || os.WriteFile(sessionPath, data, 0600) != nil {
		t.Fatal("cannot persist test session")
	}
}

func savedSession(t *testing.T) identity {
	t.Helper()
	var saved identity
	data, err := os.ReadFile(sessionPath)
	if err != nil || json.Unmarshal(data, &saved) != nil {
		t.Fatal("cannot load test session")
	}
	return saved
}
func checkSession(t *testing.T, available bool) {
	t.Helper()
	saved := savedSession(t)
	if expectHTTP(t, "me", 200, "", "", "", saved.Token, uuid.NewString()).UserID != saved.ID {
		t.Fatal("original token identity changed")
	}
	if !available {
		expectHTTP(t, "login", 503, "SERVICE_UNAVAILABLE", saved.Email, os.Getenv("SPENDLY_TEST_PASSWORD"), "", "")
		return
	}
	result := expectHTTP(t, "login", 200, "", saved.Email, os.Getenv("SPENDLY_TEST_PASSWORD"), "", "")
	if expectHTTP(t, "me", 200, "", "", "", result.Token, "").UserID != saved.ID {
		t.Fatal("new token identity changed")
	}
}

func TestAuthAfterRestart(t *testing.T) { checkSession(t, true) }
func TestAuthUnavailable(t *testing.T)  { checkSession(t, false) }
func TestAuthRestored(t *testing.T)     { checkSession(t, true) }
