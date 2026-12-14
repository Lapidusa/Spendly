//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/pkg/grpcutil"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

type reportBudget struct {
	Limit     int64 `json:"budget_minor"`
	Remaining int64 `json:"remaining_minor"`
	Usage     int64 `json:"budget_usage_basis_points"`
}
type reportMonth struct {
	Month   string        `json:"month"`
	Income  int64         `json:"income_minor"`
	Spent   int64         `json:"spent_minor"`
	Balance int64         `json:"balance_minor"`
	Budget  *reportBudget `json:"budget"`
}
type reportCategory struct {
	ID     string        `json:"category_id"`
	Name   string        `json:"category_name"`
	Income int64         `json:"income_minor"`
	Spent  int64         `json:"spent_minor"`
	Share  int64         `json:"expense_share_basis_points"`
	Budget *reportBudget `json:"budget"`
	Months []reportMonth `json:"months"`
}
type reportResult struct {
	From       string           `json:"from"`
	To         string           `json:"to"`
	Income     int64            `json:"income_minor"`
	Expense    int64            `json:"expense_minor"`
	Balance    int64            `json:"balance_minor"`
	Budget     *reportBudget    `json:"budget"`
	Categories []reportCategory `json:"categories"`
	Months     []reportMonth    `json:"months"`
}

const reportPath = "reports/summary?from="

func (a account) summary(t *testing.T, from, to string) reportResult {
	t.Helper()
	got, _ := a.summaryAt(t, "gateway", from, to)
	return got
}
func (a account) summaryAt(t *testing.T, host, from, to string) (reportResult, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+host+":8080/api/"+reportPath+from+"&to="+to, nil)
	if err != nil {
		t.Fatal("request setup failed")
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	req.Header.Set("X-User-ID", a.foreign)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal("report transport failed")
	}
	defer resp.Body.Close()
	if _, ok := rpcmeta.ParseID(resp.Header.Get("X-Request-ID")); !ok || resp.StatusCode != 200 {
		t.Fatalf("report returned HTTP %d", resp.StatusCode)
	}
	var got reportResult
	dec := json.NewDecoder(resp.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil || got.From != from || got.To != to || got.Categories == nil || got.Months == nil {
		t.Fatal("invalid report shape", err)
	}
	return got, resp.Header.Get("X-Request-ID")
}
func dated(name, kind, day string, amount int64, key string) call {
	c := expense(name, amount, key)
	c.body = strings.Replace(c.body, "2026-12-31", day, 1)
	c.body = strings.Replace(c.body, "expense", kind, 1)
	return c
}
func monthBudget(name, month string, limit int64) call {
	c := budget(name, limit)
	c.body = strings.Replace(c.body, "2026-12", month, 1)
	return c
}

func seedSummary(t *testing.T, a account) (map[string]string, call) {
	const from, to = "2026-12-15", "2027-01-10"
	const travel, books, cafe, pay = "Транспорт", "Книги", "Кафе", "Зарплата"
	ids := map[string]string{}
	for _, c := range []call{monthBudget(food, "2026-12", 100000), monthBudget(travel, "2026-12", 50000), monthBudget(travel, "2027-01", 30000), monthBudget(books, "2027-01", 20000)} {
		saved := a.expect(t, c, 201, "")
		ids[saved.Category] = saved.CategoryID
	}
	first := dated(food, "expense", from, 20000, uuid.NewString())
	for _, c := range []call{
		dated(food, "expense", "2026-12-14", 10000, ""), first,
		dated(pay, "income", "2026-12-17", 30000, ""), dated(food, "expense", "2026-12-20", 40000, ""),
		dated(cafe, "expense", "2026-12-31", 10000, ""), dated(food, "expense", "2027-01-01", 40000, ""),
		dated(pay, "income", "2027-01-05", 200000, ""), dated(travel, "expense", to, 15000, ""),
		dated(travel, "expense", "2027-01-11", 5000, ""),
	} {
		saved := a.expect(t, c, 201, "")
		ids[saved.Category] = saved.CategoryID
	}

	return ids, first
}

func TestSummaryFlow(t *testing.T) {
	p := testdb.Pool(t, "ledger", false)
	a, b := newAccount(t), newAccount(t)
	a.foreign, b.foreign = b.ID, a.ID
	const from, to = "2026-12-15", "2027-01-10"
	const travel, books, cafe = "Транспорт", "Книги", "Кафе"
	before := snapshotOwner(t, p, a.ID)
	empty := a.summary(t, from, to)
	if len(empty.Months) != 0 || len(empty.Categories) != 0 || empty.Budget != nil || empty.Income != 0 || empty.Expense != 0 || empty.Balance != 0 || snapshotOwner(t, p, a.ID) != before {
		t.Fatal("nonempty or mutating report")
	}
	b.expect(t, monthBudget(food, "2026-12", 990000), 201, "")
	b.expect(t, dated(food, "expense", from, 870000, ""), 201, "")
	ids, first := seedSummary(t, a)
	a.version(t, p, 13)
	before = snapshotOwner(t, p, a.ID)
	got := a.summary(t, from, to)
	want := reportResult{From: from, To: to, Income: 230000, Expense: 125000, Balance: 105000, Budget: &reportBudget{200000, 125000, 3750},
		Categories: []reportCategory{
			{ids[food], food, 0, 100000, 8000, &reportBudget{100000, 40000, 6000}, []reportMonth{{"2026-12", 0, 60000, -60000, &reportBudget{100000, 40000, 6000}}, {"2027-01", 0, 40000, -40000, nil}}},
			{ids[travel], travel, 0, 15000, 1200, &reportBudget{80000, 65000, 1875}, []reportMonth{{"2026-12", 0, 0, 0, &reportBudget{50000, 50000, 0}}, {"2027-01", 0, 15000, -15000, &reportBudget{30000, 15000, 5000}}}},
			{ids[cafe], cafe, 0, 10000, 800, nil, []reportMonth{{"2026-12", 0, 10000, -10000, nil}}},
			{ids[books], books, 0, 0, 0, &reportBudget{20000, 20000, 0}, []reportMonth{{"2027-01", 0, 0, 0, &reportBudget{20000, 20000, 0}}}},
		},
		Months: []reportMonth{{"2026-12", 30000, 70000, -40000, &reportBudget{150000, 90000, 4000}}, {"2027-01", 200000, 55000, 145000, &reportBudget{50000, 35000, 3000}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("control report mismatch: income=%d expense=%d balance=%d categories=%d months=%d", got.Income, got.Expense, got.Balance, len(got.Categories), len(got.Months))
	}
	if other := b.summary(t, from, to); other.Expense != 870000 || other.Budget.Limit != 990000 || other.Categories[0].ID == ids[food] {
		t.Fatal("owner isolation")
	}
	full := a.summary(t, "2026-12-01", "2026-12-31")
	if full.Categories[0].Spent != 70000 || full.Categories[0].Budget.Remaining != 30000 {
		t.Fatal("full December report mismatch")
	}
	a.expect(t, first, 200, "")
	a.expect(t, dated(food, "expense", from, 30001, ""), 409, "BUDGET_EXCEEDED")
	if !reflect.DeepEqual(a.summary(t, from, to), want) || snapshotOwner(t, p, a.ID) != before {
		t.Fatal("GET, replay or rejected expense changed state")
	}
	a.expect(t, budget(food, 120000), 200, "")
	if a.summary(t, from, to).Budget.Limit != 220000 {
		t.Fatal("stale budget")
	}
	a.expect(t, dated(food, "expense", from, 1000, ""), 201, "")
	if a.summary(t, from, to).Expense != 126000 {
		t.Fatal("stale expense")
	}
	a.version(t, p, 15)
	t.Logf("report control %d/%d/%d budget=%d remaining=%d usage=%d, full December food=70000/30000, isolation OK", got.Income, got.Expense, got.Balance, got.Budget.Limit, got.Budget.Remaining, got.Budget.Usage)
}

func TestSummaryEdges(t *testing.T) {
	a := newAccount(t)
	a.expect(t, dated("Salary", "income", "0001-01-02", 42, ""), 201, "")
	income := a.summary(t, "0001-01-01", "0001-01-02")
	if income.Income != 42 || income.Balance != 42 || income.Budget != nil || len(income.Categories) != 0 || len(income.Months) != 1 || income.Months[0].Month != "0001-01" || income.Months[0].Income != 42 {
		t.Fatal("income-only January")
	}
	a.expect(t, monthBudget(food, "0001-01", 99), 201, "")
	limit := a.summary(t, "0001-01-01", "0001-01-01")
	if limit.Expense != 0 || limit.Income != 0 || limit.Budget.Remaining != 99 || limit.Categories[0].Share != 0 {
		t.Fatal("first boundary")
	}
	a.expect(t, monthBudget(food, "2028-01", 50), 201, "")
	only := a.summary(t, "2028-01-01", "2028-01-31")
	if len(only.Months) != 1 || only.Months[0].Budget.Remaining != 50 || only.Budget.Usage != 0 {
		t.Fatal("budget-only month")
	}
	for range 101 {
		a.expect(t, dated(food, "expense", "2028-02-29", 1, ""), 201, "")
	}
	leap := a.summary(t, "2028-02-29", "2028-02-29")
	if leap.Expense != 101 || leap.Budget != nil || leap.Categories[0].Spent != 101 || leap.Categories[0].Share != 10000 || leap.Months[0].Budget != nil {
		t.Fatal("unbudgeted full aggregate")
	}
	a.expect(t, monthBudget(food, "2028-02", 101), 201, "")
	used := a.summary(t, "2028-02-29", "2028-02-29")
	if used.Budget == nil || used.Budget.Remaining != 0 || used.Budget.Usage != 10000 || used.Categories[0].Budget.Remaining != 0 {
		t.Fatal("exhausted budget")
	}
	a.expect(t, dated(food, "expense", "9999-12-31", 7, ""), 201, "")
	all := a.summary(t, "0001-01-01", "9999-12-31")
	if all.Expense != 108 || len(all.Months) != 4 || all.Months[3].Month != "9999-12" || all.Months[3].Spent != 7 {
		t.Fatal("wide interval")
	}
	const d = "2030-01-01"
	a.expect(t, dated("A", "expense", d, math.MaxInt64, ""), 201, "")
	exact := a.summary(t, d, d)
	if exact.Expense != math.MaxInt64 || exact.Categories[0].Share != 10000 {
		t.Fatal("maximum amount")
	}
	a.expect(t, dated("B", "expense", d, 1, ""), 201, "")
	a.expect(t, get(reportPath+d+"&to="+d), 400, "OUT_OF_RANGE")
	a.expect(t, dated("A", "expense", d, 1, ""), 201, "")
	a.expect(t, get(reportPath+d+"&to="+d), 400, "OUT_OF_RANGE")
	conn := reportConn(t)
	client := pb.NewLedgerServiceClient(conn)
	ctx := rpcmeta.Outgoing(rpcmeta.WithVerifiedUser(t.Context(), uuid.MustParse(a.ID)))
	for _, r := range []*pb.GetSummaryRequest{{}, {From: "2027-02-29", To: d}, {From: d, To: "0001-01-01"}} {
		_, err := client.GetSummary(ctx, r)
		if status.Code(err) != codes.InvalidArgument {
			t.Fatal("invalid RPC bounds accepted")
		}
	}
	if _, err := client.GetSummary(ctx, &pb.GetSummaryRequest{From: d, To: d}); status.Code(err) != codes.OutOfRange || rpcfault.From(err).Reason != "OUT_OF_RANGE" {
		t.Fatal("RPC overflow")
	}
}

func reportConn(t *testing.T) *grpc.ClientConn {
	conn, err := grpc.NewClient("passthrough:///ledger:50052", grpc.WithNoProxy(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func TestLargeSummary(t *testing.T) {
	a := newAccount(t)
	p := testdb.Pool(t, "ledger", false)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	// One atomic test fixture. A 96-character Cyrillic prefix and four
	// digits fit the category limit but the whole response exceeds 1 MiB.
	_, err := p.Exec(ctx, `WITH cats AS (
 INSERT INTO public.categories(user_id,name,normalized_name)
 SELECT $1,repeat(chr(1072),96)||n,repeat(chr(1072),96)||n FROM generate_series(1,4000) AS n
 RETURNING id,user_id), budgets AS (
 INSERT INTO public.budgets(user_id,category_id,month,limit_minor)
 SELECT user_id,id,'2026-12-01',10000 FROM cats)
 INSERT INTO public.report_versions(user_id,version) VALUES($1,1)`, a.ID)
	if err != nil {
		t.Fatal("large report fixture")
	}
	ctx = rpcmeta.Outgoing(rpcmeta.WithVerifiedUser(ctx, uuid.MustParse(a.ID)))
	client := pb.NewLedgerServiceClient(reportConn(t))
	req := &pb.GetSummaryRequest{From: "2026-12-15", To: "2026-12-31"}
	if _, err := client.GetSummary(ctx, req); status.Code(err) != codes.ResourceExhausted {
		t.Fatal("uncompressed response must exceed the wire limit", status.Code(err))
	}
	ctx = rpcmeta.Outgoing(rpcmeta.WithRequestID(ctx, uuid.NewString()))
	msg, err := client.GetSummary(ctx, req, grpc.UseCompressor(gzip.Name), grpc.MaxCallRecvMsgSize(grpcutil.MaxSummaryBytes))
	if err != nil {
		t.Fatal("compressed GetSummary", status.Code(err))
	}
	size := proto.Size(msg)
	if size <= grpcutil.MaxMessageBytes || size > grpcutil.MaxSummaryBytes || len(msg.Categories) != 4000 {
		t.Fatal("incorrect report size or truncation", size)
	}
	got, requestID := a.summaryAt(t, "gateway", req.From, req.To)
	cacheEvidence(t, "large", "gateway", requestID)
	if len(got.Categories) != 4000 || got.Budget.Limit != 40000000 || got.Budget.Remaining != 40000000 {
		t.Fatal("incomplete HTTP report")
	}
	seen := map[string]bool{}
	for i, c := range got.Categories {
		if seen[c.ID] || c.ID != msg.Categories[i].CategoryId || c.Name != msg.Categories[i].CategoryName || c.Budget.Remaining != 10000 || len(c.Months) != 1 {
			t.Fatal("duplicate, mismatch or missing month")
		}
		seen[c.ID] = true
	}
	t.Logf("large summary proto.Size=%d, categories=%d, uncompressed ResourceExhausted, gzip RPC and HTTP 200", size, len(got.Categories))
}
