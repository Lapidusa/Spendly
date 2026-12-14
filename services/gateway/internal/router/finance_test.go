package router

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/accessjwt"
	"github.com/Lapidusa/Spendly/internal/keypair"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

type testLedger struct {
	pb.LedgerServiceClient
	calls  int
	owner  uuid.UUID
	replay bool
	err    error
}

func (l *testLedger) note(ctx context.Context) {
	l.calls++
	l.owner, _ = rpcmeta.User(ctx)
}
func (l *testLedger) CreateTransaction(ctx context.Context, in *pb.CreateTransactionRequest, _ ...grpc.CallOption) (*pb.CreateTransactionResponse, error) {
	l.note(ctx)
	return &pb.CreateTransactionResponse{Transaction: &pb.Transaction{Id: uuid.NewString(), CategoryId: uuid.NewString(), Kind: in.Kind, AmountMinor: in.AmountMinor, CategoryName: in.CategoryName, OccurredOn: in.OccurredOn, Description: in.Description, CreatedAt: timestamppb.Now()}, Replayed: l.replay}, l.err
}
func (l *testLedger) UpsertBudget(ctx context.Context, in *pb.UpsertBudgetRequest, _ ...grpc.CallOption) (*pb.UpsertBudgetResponse, error) {
	l.note(ctx)
	return &pb.UpsertBudgetResponse{Budget: &pb.Budget{Id: uuid.NewString(), CategoryId: uuid.NewString(), Month: in.Month, CategoryName: in.CategoryName, LimitMinor: in.LimitMinor, CreatedAt: timestamppb.Now(), UpdatedAt: timestamppb.Now()}, Created: !l.replay}, l.err
}
func (l *testLedger) ListTransactions(ctx context.Context, in *pb.ListTransactionsRequest, _ ...grpc.CallOption) (*pb.ListTransactionsResponse, error) {
	l.note(ctx)
	return &pb.ListTransactionsResponse{}, l.err
}
func (l *testLedger) ListBudgets(ctx context.Context, in *pb.ListBudgetsRequest, _ ...grpc.CallOption) (*pb.ListBudgetsResponse, error) {
	l.note(ctx)
	return &pb.ListBudgetsResponse{}, l.err
}

func TestFinanceHTTP(t *testing.T) {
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
	owner := uuid.New()
	token, _, err := signer.Issue(owner)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	ledger := &testLedger{}
	router := New(slog.New(slog.NewJSONHandler(&logs, nil)), nil, nil, ledger, verifier)
	const txn = `{"category_name":"Еда","kind":"expense","amount_minor":9223372036854775807,"occurred_on":"2028-02-29","description":"private-finance-marker"}`
	const limit = `{"category_name":"Еда","month":"2026-12","limit_minor":1}`
	const jsonType = "application/json"
	key := uuid.NewString()
	check := func(method, path, body, media, auth string, want, calls int, keys ...string) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/"+path, strings.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		req.Header.Set("X-User-ID", uuid.NewString())
		req.Header.Set("Content-Type", media)
		for _, v := range keys {
			req.Header.Add("Idempotency-Key", v)
		}
		w := httptest.NewRecorder()
		ledger.calls = 0
		router.ServeHTTP(w, req)
		if w.Code != want || ledger.calls != calls || calls != 0 && ledger.owner != owner {
			t.Fatalf("%s %s: got %d calls %d, want %d/%d", method, path, w.Code, ledger.calls, want, calls)
		}
		if want >= 400 {
			var result struct {
				Error response.ErrorBody `json:"error"`
			}
			if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Error.RequestID == "" || result.Error.RequestID != w.Header().Get("X-Request-ID") || result.Error.Code == "" {
				t.Fatal("missing error envelope")
			}
		}
		return w.Body.String()
	}
	check("GET", "auth/me?user_id="+uuid.NewString(), "", jsonType, token, 400, 0)
	check("GET", "auth/me", "{}", jsonType, token, 400, 0)
	check("GET", "auth/me", "", jsonType, token, 200, 0)
	for _, route := range []string{"transactions", "budgets"} {
		for _, method := range []string{"GET", "POST"} {
			for _, bad := range []string{"", "invalid"} {
				check(method, route, "", jsonType, bad, 401, 0)
			}
		}
		check("POST", route, strings.Repeat("x", 16385), jsonType, token, 413, 0)
		check("POST", route, "{}", "text/plain", token, 415, 0)
		check("POST", route+"?user_id=a", txn, jsonType, token, 400, 0)
		check("GET", route+"?user_id=a", "", jsonType, token, 400, 0)
	}
	for _, v := range []string{"1e3", "1e0", "1.0", "1.1", "0", "-1", "9223372036854775808", `"1"`, "null", "{}", "[]", "true"} {
		check("POST", "transactions", strings.Replace(txn, "9223372036854775807", v, 1), jsonType, token, 400, 0)
		check("POST", "budgets", strings.Replace(limit, ":1}", ":"+v+"}", 1), jsonType, token, 400, 0)
	}
	for _, bad := range []string{txn + "{}", "[]", "{}", txn[:len(txn)-1] + `,"user_id":"x"}`, txn[:len(txn)-1] + `,"kind":"income"}`,
		strings.Replace(txn, "expense", "other", 1), strings.Replace(txn, "2028", "2027", 1), strings.Replace(txn, "Еда", "  ", 1), strings.Replace(txn, "private-finance-marker", strings.Repeat("я", 1001), 1),
	} {
		check("POST", "transactions", bad, jsonType, token, 400, 0)
	}
	for _, keys := range [][]string{{""}, {"bad"}, {uuid.Nil.String()}, {key, key}, {key + "," + key}} {
		check("POST", "transactions", txn, jsonType, token, 400, 0, keys...)
	}
	for _, q := range []string{"limit=0", "limit=101", "limit=-1", "limit=1&limit=2", "from=2025-02-29", "from=2026-01-02&to=2026-01-01", "category_id=x", "cursor=", "kind=expense"} {
		check("GET", "transactions?"+q, "", jsonType, token, 400, 0)
	}
	for _, q := range []string{"", "month=2026-13", "month=2026-01&month=2026-02", "month=2026-02&user_id=x"} {
		check("GET", "budgets?"+q, "", jsonType, token, 400, 0)
	}
	check("GET", "budgets?month=0001-01", "", jsonType, token, 200, 1)
	check("GET", "budgets?month=0000-01", "", jsonType, token, 400, 0)
	for _, status := range []int{201, 200} {
		ledger.replay = status == 200
		body := check("POST", "transactions", txn, jsonType, token, status, 1, key)
		if !strings.Contains(body, `"amount_minor":9223372036854775807`) {
			t.Fatal("amount lost precision")
		}
		check("POST", "budgets", limit, jsonType, token, status, 1)
	}
	for _, route := range []string{"transactions?limit=100&category_id=" + uuid.NewString() + "&from=2026-01-01&to=2026-01-01", "budgets?month=2026-12"} {
		if !strings.Contains(check("GET", route, "", jsonType, token, 200, 1), `"items":[]`) {
			t.Fatal("missing array")
		}
	}
	ledger.err = context.DeadlineExceeded
	check("POST", "transactions", txn, jsonType, token, 504, 1)
	ledger.err = rpcfault.Named("SERVICE_UNAVAILABLE").Err()
	check("GET", "budgets?month=2026-12", "", jsonType, token, 503, 1)
	for _, secret := range []string{token, key, "private-finance-marker"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("private finance data in HTTP logs")
		}
	}
}
