//go:build integration

package integration_test

import (
	"context"
	"net/http"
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
	a.expect(t, budget(page.Items[0].CategoryName, 10001), 200, "")
	if _, err = client.ListBudgets(rpc, next); status.Code(err) != codes.Aborted {
		t.Fatal("mixed versions across pages")
	}
	legacy, err := client.ListBudgets(rpc, &pb.ListBudgetsRequest{Month: "2027-01"})
	if err != nil || len(legacy.Items) != 0 || legacy.NextPageToken != nil {
		t.Fatal("legacy request failed")
	}
	t.Log("4000 budgets, HTTP 200 without duplicates, stale continuation Aborted")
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
