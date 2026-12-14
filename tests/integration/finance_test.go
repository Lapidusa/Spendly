//go:build integration

package integration_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

const (
	december  = "budgets?month=2026-12"
	purchases = "transactions?from=2026-12-01&to=2026-12-31"
	food      = "Продукты"
)

type record struct {
	ID          string  `json:"id"`
	CategoryID  string  `json:"category_id"`
	Category    string  `json:"category_name"`
	Created     string  `json:"created_at"`
	Updated     string  `json:"updated_at"`
	Month       string  `json:"month"`
	Kind        string  `json:"kind"`
	Day         string  `json:"occurred_on"`
	Description *string `json:"description"`
	Amount      int64   `json:"amount_minor"`
	Limit       int64   `json:"limit_minor"`
}
type financeResult struct {
	record
	Status    int      `json:"-"`
	RequestID string   `json:"-"`
	Replayed  bool     `json:"replayed"`
	Items     []record `json:"items"`
	Next      *string  `json:"next_cursor"`
	Error     struct {
		Code    string           `json:"code"`
		Message string           `json:"message"`
		ID      string           `json:"request_id"`
		Details map[string]int64 `json:"details"`
	} `json:"error"`
}
type call struct{ route, body, key string }

func get(route string) call { return call{route: route} }
func budget(name string, limit int64) call {
	return call{"budgets", fmt.Sprintf(`{"category_name":%q,"month":"2026-12","limit_minor":%d}`, name, limit), ""}
}
func expense(name string, amount int64, key string) call {
	return call{"transactions", fmt.Sprintf(`{"category_name":%q,"amount_minor":%d,"kind":"expense","occurred_on":"2026-12-31"}`, name, amount), key}
}

type account struct {
	identity
	foreign string
}

func newAccount(t *testing.T) account {
	email := strings.ToLower(rand.Text()) + "@example.test"
	password := os.Getenv("SPENDLY_TEST_PASSWORD")
	user := expectHTTP(t, "register", 201, "", email, password, "", "")
	login := expectHTTP(t, "login", 200, "", email, password, "", "")
	return account{identity{email, user.ID, login.Token}, uuid.NewString()}
}
func (a account) send(ctx context.Context, host string, c call) (financeResult, error) {
	var r financeResult
	method := "GET"
	if c.body != "" {
		method = "POST"
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+host+":8080/api/"+c.route, strings.NewReader(c.body))
	if err != nil {
		return r, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", a.foreign)
	if a.Token != "" {
		req.Header.Set("Authorization", "Bearer "+a.Token)
	}
	if c.key != "" {
		req.Header.Set("Idempotency-Key", c.key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return r, errors.New("finance transport failure")
	}
	defer resp.Body.Close()
	r.Status = resp.StatusCode
	r.RequestID = resp.Header.Get("X-Request-ID")
	dec := json.NewDecoder(resp.Body)
	dec.DisallowUnknownFields()
	if err = dec.Decode(&r); err != nil {
		return r, errors.New("unexpected finance response shape")
	}
	if _, ok := rpcmeta.ParseID(r.RequestID); !ok {
		return r, errors.New("missing request id")
	}
	if r.Status >= 400 {
		if r.Error.Code == "" || r.Error.Message == "" || r.Error.ID != r.RequestID {
			return r, errors.New("invalid error envelope")
		}
	} else if method == "GET" {
		if r.Items == nil {
			return r, errors.New("missing items array")
		}
	} else if _, ok := rpcmeta.ParseID(r.ID); !ok || r.Created == "" || r.CategoryID == "" {
		return r, errors.New("missing object identity")
	}
	return r, nil
}
func (a account) expect(t *testing.T, c call, status int, code string) financeResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	got, err := a.send(ctx, "gateway", c)
	if err != nil || got.Status != status || got.Error.Code != code {
		t.Fatalf("expected %d %s, got %d %s, err=%v", status, code, got.Status, got.Error.Code, err)
	}
	return got
}

// Compare complete rows, including keys, timestamps and the report version,
// after every rejected write and successful replay.
func snapshotOwner(t *testing.T, p *pgxpool.Pool, id string) string {
	t.Helper()
	var result string
	if err := p.QueryRow(t.Context(), `SELECT jsonb_build_array(
 (SELECT jsonb_agg(c ORDER BY id) FROM categories c WHERE user_id=$1),
 (SELECT jsonb_agg(b ORDER BY id) FROM budgets b WHERE user_id=$1),
 (SELECT jsonb_agg(t ORDER BY id) FROM transactions t WHERE user_id=$1),
 (SELECT to_jsonb(v) FROM report_versions v WHERE user_id=$1))::text`, id).Scan(&result); err != nil {
		t.Fatal("owner snapshot failed")
	}
	return result
}
func (a account) unchanged(t *testing.T, p *pgxpool.Pool, c call, status int, code string) financeResult {
	t.Helper()
	before := snapshotOwner(t, p, a.ID)
	got := a.expect(t, c, status, code)
	if snapshotOwner(t, p, a.ID) != before {
		t.Fatal("replay or rejection changed owner state")
	}
	return got
}

func (a account) version(t *testing.T, p *pgxpool.Pool, want int64) {
	t.Helper()
	var v int64
	if p.QueryRow(t.Context(), "SELECT version FROM report_versions WHERE user_id=$1", a.ID).Scan(&v) != nil || v != want {
		t.Fatalf("version=%d, want %d", v, want)
	}
}

func TestFinanceFlow(t *testing.T) {
	p := testdb.Pool(t, "ledger", false)
	b := newAccount(t)
	a := account{savedSession(t), b.ID}
	b.foreign = a.ID
	k1, k2 := uuid.NewString(), uuid.NewString()
	first := expense(food, 70000, k1)
	for _, tok := range []string{"", "invalid"} {
		anonymous := account{identity{Token: tok}, a.ID}
		for _, c := range []call{get("transactions"), first, budget(food, 100000), get(december)} {
			anonymous.expect(t, c, 401, "UNAUTHENTICATED")
		}
	}
	limit := a.expect(t, budget(food, 100000), 201, "")
	a.version(t, p, 1)
	one := a.expect(t, first, 201, "")
	a.version(t, p, 2)
	two := a.expect(t, expense("   прОДУКТЫ  ", 30000, k2), 201, "")
	a.version(t, p, 3)
	if one.Replayed || two.Replayed || two.Category != food || one.ID == two.ID || one.CategoryID != limit.CategoryID || two.CategoryID != one.CategoryID {
		t.Fatal("transaction or normalization mismatch")
	}
	for _, c := range []call{first, expense("  ПРОДУКТЫ ", 70000, k1)} {
		repeated := a.unchanged(t, p, c, 200, "")
		if !repeated.Replayed || repeated.ID != one.ID || repeated.Created != one.Created {
			t.Fatal("replay identity mismatch")
		}
	}
	a.unchanged(t, p, expense(food, 70001, k1), 409, "IDEMPOTENCY_CONFLICT")
	a.unchanged(t, p, expense("other", 70000, k1), 409, "IDEMPOTENCY_CONFLICT")
	extra := a.unchanged(t, p, expense(food, 1, uuid.NewString()), 409, "BUDGET_EXCEEDED")
	details := extra.Error.Details
	if len(details) != 4 || details["limit_minor"] != 100000 || details["spent_minor"] != 100000 || details["requested_minor"] != 1 || details["remaining_minor"] != 0 {
		t.Fatal("incorrect limit details")
	}
	a.unchanged(t, p, budget(food, 99999), 409, "LIMIT_BELOW_SPENT")
	same := a.unchanged(t, p, budget(food, 100000), 200, "")
	if same.record != limit.record {
		t.Fatal("no-op changed budget")
	}
	a.version(t, p, 3)
	checkDecember(t, a, 100000)
	var count, total int
	if p.QueryRow(t.Context(), "SELECT count(*),sum(amount_minor) FROM transactions WHERE user_id=$1", a.ID).Scan(&count, &total) != nil || count != 2 || total != 100000 {
		t.Fatal("database totals")
	}
	beforeRPC := snapshotOwner(t, p, a.ID)
	directConflicts(t, a, k1)
	if snapshotOwner(t, p, a.ID) != beforeRPC {
		t.Fatal("direct RPC conflicts changed state")
	}
	t.Logf("HTTP 201/201/201 versions 1/2/3; replay 200 T1=%s…; conflicts 409; limit/spent/remaining/requested 100000/100000/0/1; 2 rows, version 3", one.ID[:8])

	page := a.expect(t, get(purchases+"&limit=1"), 200, "")
	if page.Next == nil || len(page.Items) != 1 {
		t.Fatal("missing cursor")
	}
	end := a.expect(t, get(purchases+"&limit=1&cursor="+*page.Next), 200, "")
	if end.Next != nil || len(end.Items) != 1 || page.Items[0].ID <= end.Items[0].ID || page.Items[0].ID != max(one.ID, two.ID) || end.Items[0].ID != min(one.ID, two.ID) {
		t.Fatal("same-day pagination")
	}
	for _, route := range []string{purchases + "&cursor=broken", purchases + "&cursor=" + *page.Next + "A", "transactions?cursor=" + *page.Next} {
		a.expect(t, get(route), 400, "VALIDATION_ERROR")
	}
	raise := a.expect(t, budget(food, 120000), 200, "")
	if raise.ID != limit.ID || raise.Created != limit.Created || raise.Limit != 120000 {
		t.Fatal("budget identity changed")
	}
	a.version(t, p, 4)
	jan := expense(food, 170000, "")
	jan.body = strings.Replace(jan.body, "2026-12-31", "2027-01-01", 1)
	a.expect(t, jan, 201, "")
	a.version(t, p, 5)
	checkDecember(t, a, 120000)
	before := snapshotOwner(t, p, a.ID)
	b.expect(t, get(purchases+"&cursor="+*page.Next), 400, "VALIDATION_ERROR")
	other := b.expect(t, budget(food, 70000), 201, "")
	if other.CategoryID == limit.CategoryID {
		t.Fatal("shared categories")
	}
	b.expect(t, expense(food, 70000, k1), 201, "")
	b.expect(t, budget(food, 70001), 200, "")
	b.version(t, p, 3)
	if len(b.expect(t, get("transactions"), 200, "").Items) != 1 || len(b.expect(t, get(purchases+"&category_id="+limit.CategoryID), 200, "").Items) != 0 || len(a.expect(t, get(purchases+"&category_id="+other.CategoryID), 200, "").Items) != 0 {
		t.Fatal("foreign rows")
	}
	if snapshotOwner(t, p, a.ID) != before {
		t.Fatal("B modified A")
	}
	if os.WriteFile("/state/first", []byte(k1+" "+one.ID), 0600) != nil {
		t.Fatal("cannot persist test identifiers")
	}
	t.Log("raise HTTP 200, stable budget UUID and created_at, v4; January 201 v5; B independent v3")
}

func checkDecember(t *testing.T, a account, want int64) {
	t.Helper()
	budgets := a.expect(t, get(december), 200, "").Items
	rows := a.expect(t, get(purchases), 200, "").Items
	if len(budgets) != 1 || budgets[0].Limit != want || len(rows) != 2 || rows[0].Amount+rows[1].Amount != 100000 {
		t.Fatal("December collections mismatch")
	}
}

func directConflicts(t *testing.T, a account, key string) {
	conn, err := grpc.NewClient("passthrough:///ledger:50052", grpc.WithNoProxy(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal("direct client")
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ctx = rpcmeta.Outgoing(rpcmeta.WithVerifiedUser(ctx, uuid.MustParse(a.ID)))
	client := pb.NewLedgerServiceClient(conn)
	req := &pb.CreateTransactionRequest{CategoryName: food, Kind: pb.TransactionKind_TRANSACTION_KIND_EXPENSE, OccurredOn: "2026-12-31", AmountMinor: 1}
	_, err = client.CreateTransaction(ctx, req)
	fault := rpcfault.From(err)
	if status.Code(err) != codes.FailedPrecondition || fault.Reason != "BUDGET_EXCEEDED" || fault.Budget.GetRequestedMinor() != 1 {
		t.Fatal("missing gRPC budget detail")
	}
	req.IdempotencyKey = &key
	_, err = client.CreateTransaction(ctx, req)
	if status.Code(err) != codes.AlreadyExists || rpcfault.From(err).Reason != "IDEMPOTENCY_CONFLICT" {
		t.Fatal("gRPC key conflict")
	}
	_, err = client.UpsertBudget(ctx, &pb.UpsertBudgetRequest{CategoryName: food, Month: "2026-12", LimitMinor: 99999})
	if status.Code(err) != codes.FailedPrecondition || rpcfault.From(err).Reason != "LIMIT_BELOW_SPENT" {
		t.Fatal("gRPC lowering conflict")
	}
	t.Log("gRPC FailedPrecondition with detail, AlreadyExists, FailedPrecondition")
}

func TestFinanceUnavailable(t *testing.T) {
	a := account{savedSession(t), uuid.NewString()}
	a.expect(t, get(december), 503, "SERVICE_UNAVAILABLE")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if got, err := a.send(ctx, "gateway2", get(december)); err != nil || got.Status != 200 {
		t.Fatal("second Ledger not independent")
	}
	t.Log("HTTP 503 from gateway and 200 from gateway2")
}
func TestFinanceRestored(t *testing.T) {
	checkDecember(t, account{savedSession(t), uuid.NewString()}, 120000)
}
func TestFinanceRestart(t *testing.T) {
	a := account{savedSession(t), uuid.NewString()}
	checkDecember(t, a, 120000)
	data, err := os.ReadFile("/state/first")
	ids := strings.Fields(string(data))
	if err != nil || len(ids) != 2 {
		t.Fatal("missing replay data")
	}
	p := testdb.Pool(t, "ledger", false)
	got := a.unchanged(t, p, expense(food, 70000, ids[0]), 200, "")
	if got.ID != ids[1] || !got.Replayed {
		t.Fatal("replay failed after postgres restart")
	}
	a.version(t, p, 5)
	t.Logf("PostgreSQL restart: replay 200 T1=%s… v5", got.ID[:8])
}
