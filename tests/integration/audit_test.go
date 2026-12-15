//go:build integration

package integration_test

import (
	"context"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

// With these category names a single protobuf response would exceed 1 MiB.
func TestLargeBudgetMonth(t *testing.T) {
	a := newAccount(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	p := testdb.Pool(t, "ledger", false)
	_, err := p.Exec(ctx, `WITH cats AS (
 INSERT INTO public.categories(user_id,name,normalized_name)
 SELECT $1,repeat(chr(1072),90)||n,repeat(chr(1072),90)||n FROM generate_series(1,4000) AS n
 RETURNING id,user_id)
 INSERT INTO public.budgets(user_id,category_id,month,limit_minor)
 SELECT user_id,id,'2026-12-01',10000 FROM cats`, a.ID)
	if err != nil {
		t.Fatal("large budget fixture failed")
	}
	got := a.expect(t, get(december), 200, "")
	if len(got.Items) != 4000 {
		t.Fatal("truncated HTTP response", len(got.Items))
	}
	for i, b := range got.Items {
		if b.Limit != 10000 || b.Month != "2026-12" || i > 0 && got.Items[i-1].CategoryID >= b.CategoryID {
			t.Fatal("duplicate, misordered or incorrect budget")
		}
	}
	budgetEvidence(t, "large", "gateway", got.RequestID)
	warm := a.financeAt(t, "gateway2", get(december), 200)
	budgetEvidence(t, "largeHit", "gateway2", warm.RequestID)
	if !reflect.DeepEqual(warm.Items, got.Items) {
		t.Fatal("warm month incomplete")
	}
	conn, err := grpc.NewClient("passthrough:///ledger:50052", grpc.WithNoProxy(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal("direct client failed")
	}
	defer conn.Close()
	client := pb.NewLedgerServiceClient(conn)
	rpc := rpcmeta.Outgoing(rpcmeta.WithVerifiedUser(ctx, uuid.MustParse(a.ID)))
	page, err := client.ListBudgets(rpc, &pb.ListBudgetsRequest{Month: "2026-12", PageToken: new(string)})
	if err != nil || len(page.Items) != 1000 || page.NextPageToken == nil {
		t.Fatal("missing continuation")
	}
	next := &pb.ListBudgetsRequest{Month: "2026-12", PageToken: page.NextPageToken}
	foreign := rpcmeta.Outgoing(rpcmeta.WithVerifiedUser(ctx, uuid.New()))
	if _, err = client.ListBudgets(foreign, next); status.Code(err) != codes.InvalidArgument {
		t.Fatal("foreign continuation accepted")
	}
	if _, err = client.ListBudgets(rpc, &pb.ListBudgetsRequest{Month: "2027-01", PageToken: next.PageToken}); status.Code(err) != codes.InvalidArgument {
		t.Fatal("different month continuation accepted")
	}
	again, err := client.ListBudgets(rpc, next)
	if err != nil || len(again.Items) != 1000 || again.Items[0].CategoryId != got.Items[1000].CategoryID {
		t.Fatal("second page was not warm")
	}
	a.financeAt(t, "gateway2", budget(page.Items[0].CategoryName, 10001), 200)
	if _, err = client.ListBudgets(rpc, next); status.Code(err) != codes.Aborted {
		t.Fatal("mixed versions across pages")
	}
	legacy, err := client.ListBudgets(rpc, &pb.ListBudgetsRequest{Month: "2027-01"})
	if err != nil || len(legacy.Items) != 0 || legacy.NextPageToken != nil {
		t.Fatal("legacy request failed")
	}
	fresh := a.financeAt(t, "gateway", get(december), 200)
	budgetEvidence(t, "largeNew", "gateway", fresh.RequestID)
	if len(fresh.Items) != 4000 || fresh.Items[0].Limit != 10001 || fresh.Items[0].ID != got.Items[0].ID || !reflect.DeepEqual(fresh.Items[1:], got.Items[1:]) {
		t.Fatal("mixed new month")
	}
	// The same long names fit in the unpaged RPC for both months. Only
	// the larger encoded value exceeds the separate 512 KiB Redis cap.
	_, err = p.Exec(ctx, `WITH cats AS (
 SELECT user_id,id,row_number() OVER(ORDER BY id) AS n FROM categories WHERE user_id=$1)
 INSERT INTO budgets(user_id,category_id,month,limit_minor)
 SELECT user_id,id,d,5000 FROM cats CROSS JOIN (VALUES ('2027-02-01'::date,1001),('2027-03-01'::date,1100)) AS m(d,cap)
 WHERE n<=cap`, a.ID)
	if err != nil {
		t.Fatal("direct RPC fixture")
	}
	for i := range 2 {
		for _, mode := range []string{"all", "first", "oversize"} {
			req := &pb.ListBudgetsRequest{Month: "2027-02"}
			paged := mode == "first"
			wantRows := 1001
			if mode == "oversize" {
				req.Month = "2027-03"
				wantRows = 1100
			}
			if paged {
				req.PageToken = new(string)
			}
			callCtx := rpcmeta.WithRequestID(rpcmeta.WithVerifiedUser(ctx, uuid.MustParse(a.ID)), uuid.NewString())
			part, err := client.ListBudgets(rpcmeta.Outgoing(callCtx), req)
			if err != nil || (!paged && (len(part.Items) != wantRows || part.NextPageToken != nil)) || (paged && (len(part.Items) != 1000 || part.NextPageToken == nil)) {
				t.Fatal("direct RPC modes", mode)
			}
			for j, b := range part.Items {
				if b.CategoryId != got.Items[j].CategoryID || b.LimitMinor != 5000 {
					t.Fatal("direct RPC order")
				}
			}
			if i != 0 {
				if mode == "oversize" {
					mode += "Again"
				} else {
					mode += "Hit"
				}
			}
			budgetEvidence(t, mode, "gateway", rpcmeta.RequestID(callCtx))
		}
	}
	t.Log("4000 budgets, HTTP 200 without duplicates, stale continuation Aborted, updated full month, direct 1001 vs 1000 and oversized 1100 intact")
}

// Hold a real relation lock in a rollback-only transaction. SELECT 1 and
// Ping still work, but Ledger cannot read a required table.
func TestSchemaReadiness(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	pool := testdb.Pool(t, "ledger", true)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal("cannot start read readiness fixture")
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "LOCK TABLE public.budgets IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal("cannot lock test table")
	}
	await := func(want int) {
		t.Helper()
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			req, err := http.NewRequestWithContext(ctx, "GET", "http://gateway:8080/ready", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal("readiness probe failed")
			}
			resp.Body.Close()
			if resp.StatusCode == want {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("expected /ready %d", want)
			case <-tick.C:
			}
		}
	}
	await(503)
	if pool.Ping(ctx) != nil {
		t.Fatal("database connection lost during lock")
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal("cannot release fixture")
	}
	await(200)
	t.Log("locked budgets: PostgreSQL reachable, /ready 503 -> 200")
}

func TestStorageUnavailable(t *testing.T) {
	a := account{savedSession(t), uuid.NewString()}
	a.expect(t, get(december), 503, "SERVICE_UNAVAILABLE")
	checkSession(t, false)
	t.Log("PostgreSQL unavailable: budgets 503, login 503, verified JWT still valid on /me")
}
