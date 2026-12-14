//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

const csvHeader = "kind,amount_minor,occurred_on,category_name\n"
const csvRange = "?from=2026-12-01&to=2026-12-31"

type importReport struct {
	Processed, Imported, Replayed, Rejected int
	Errors                                  []struct {
		Row           int
		Code, Message string
	}
	Truncated bool `json:"errors_truncated"`
	Error     struct {
		Details       json.RawMessage `json:"details"`
		Code, Message string
		ID            string `json:"request_id"`
	}
}

func (a account) csvCall(ctx context.Context, host, path string, body io.Reader) (*http.Response, error) {
	method := "GET"
	if body != nil {
		method = "POST"
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+host+":8080/api/transactions/"+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	req.Header.Set("X-User-ID", a.foreign)
	if body != nil {
		req.Header.Set("Content-Type", "text/csv; charset=utf-8")
	}
	return http.DefaultClient.Do(req)
}

func (a account) sendCSV(ctx context.Context, host string, body io.Reader, want int) (importReport, string, error) {
	var out importReport
	resp, err := a.csvCall(ctx, host, "import", body)
	if err != nil {
		return out, "", err
	}
	defer resp.Body.Close()
	id := resp.Header.Get("X-Request-ID")
	if _, ok := rpcmeta.ParseID(id); !ok || resp.StatusCode != want {
		return out, id, fmt.Errorf("import HTTP %d expected %d", resp.StatusCode, want)
	}
	dec := json.NewDecoder(resp.Body)
	dec.DisallowUnknownFields()
	if err = dec.Decode(&out); err != nil {
		return out, id, err
	}
	if want == 200 {
		if out.Errors == nil || out.Processed != out.Imported+out.Replayed+out.Rejected || (len(out.Errors) < out.Rejected) != out.Truncated {
			return out, id, errors.New("bad import totals")
		}
	} else if out.Error.ID != id || out.Error.Code != map[int]string{400: "VALIDATION_ERROR", 413: "FILE_TOO_LARGE", 503: "SERVICE_UNAVAILABLE"}[want] {
		return out, id, errors.New("bad import error")
	}
	return out, id, nil
}
func (a account) importCSV(t *testing.T, host, data string, want int) (importReport, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 115*time.Second)
	defer cancel()
	out, id, err := a.sendCSV(ctx, host, strings.NewReader(data), want)
	if err != nil {
		t.Fatal(err)
	}
	return out, id
}

func (a account) exportCSV(t *testing.T, host, q string) ([][]string, []byte, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	resp, err := a.csvCall(ctx, host, "export.csv"+q, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	id := resp.Header.Get("X-Request-ID")
	if _, ok := rpcmeta.ParseID(id); !ok || resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Content-Type") != "text/csv; charset=utf-8" || resp.Header.Get("Content-Disposition") != `attachment; filename="transactions.csv"` {
		t.Fatal("bad export headers", resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal("truncated HTTP response")
	}
	rows, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil || len(rows) == 0 || strings.Join(rows[0], ",") != "kind,amount_minor,occurred_on,category_name,description" {
		t.Fatal("export shape")
	}
	return rows[1:], raw, id
}

func TestCSVFlow(t *testing.T) {
	data, err := os.ReadFile("../../examples/transactions.csv")
	if err != nil {
		t.Fatal(err)
	}
	a, b := newAccount(t), newAccount(t)
	a.foreign, b.foreign = b.ID, a.ID
	p := testdb.Pool(t, "ledger", false)
	a.expect(t, budget(food, 100000), 201, "")
	check := func(step, host string, v int64) {
		t.Helper()
		a.version(t, p, v)
		got := a.observed(t, step, host, "2026-12-01", "2026-12-31")
		if got.Budget == nil || got.Budget.Limit != 100000 {
			t.Fatal("budget missing")
		}
		if v == 1 {
			if got.Income != 0 || got.Expense != 0 || got.Budget.Remaining != 100000 {
				t.Fatal("bad initial state")
			}
			return
		}
		if got.Income != 50000 || got.Expense != 101250 || got.Balance != -51250 || len(got.Categories) != 2 ||
			got.Categories[0].Name != food || got.Categories[0].Spent != 100000 || got.Categories[0].Budget.Remaining != 0 ||
			got.Categories[0].Budget.Usage != 10000 || got.Categories[1].Name != "Кафе" || got.Categories[1].Budget != nil {
			t.Fatal("bad CSV summary")
		}
	}
	check("csvBefore", "gateway", 1)
	check("csvBeforeHit", "gateway2", 1)
	first, id1 := a.importCSV(t, "gateway", string(data), 200)
	if first.Processed != 9 || first.Imported != 4 || first.Replayed != 1 || first.Rejected != 4 || first.Truncated || len(first.Errors) != 4 {
		t.Fatal("control import counters")
	}
	for i, row := range []int{3, 7, 8, 9} {
		e := first.Errors[i]
		if e.Row != row || e.Message == "" || e.Code != []string{"BUDGET_EXCEEDED", "IDEMPOTENCY_CONFLICT", "VALIDATION_ERROR", "VALIDATION_ERROR"}[i] {
			t.Fatal("row mismatch", e.Row, e.Code)
		}
		t.Logf("CSV row %d %s", e.Row, e.Code)
	}
	check("csvAfter", "gateway2", 5)
	check("csvAfterHit", "gateway", 5)
	before := snapshotOwner(t, p, a.ID)
	second, id2 := a.importCSV(t, "gateway2", string(data), 200)
	if second.Processed != 9 || second.Imported != 0 || second.Replayed != 5 || second.Rejected != 4 || second.Truncated || !reflect.DeepEqual(first.Errors, second.Errors) || before != snapshotOwner(t, p, a.ID) {
		t.Fatal("control replay changed data")
	}
	check("csvReplay", "gateway2", 5)
	b.expect(t, budget(food, 100000), 201, "")
	other, _ := b.importCSV(t, "gateway2", string(data), 200)
	if !reflect.DeepEqual(first, other) {
		t.Fatal("workers or owner key scope")
	}
	b.expect(t, expense("PrivateB", 123, ""), 201, "")
	all, raw, id3 := a.exportCSV(t, "gateway", csvRange)
	short, _, id4 := a.exportCSV(t, "gateway2", "?from=2026-12-02&to=2026-12-03")
	if len(all) != 4 || len(short) != 1 || short[0][0] != "income" || short[0][1] != "50000" || all[0][2] != "2026-12-31" || all[3][2] != "2026-12-01" {
		t.Fatal("wrong CSV interval")
	}
	list := a.expect(t, get(purchases), 200, "")
	if len(list.Items) != 4 {
		t.Fatal("incorrect list")
	}
	rows, err := p.Query(t.Context(), `SELECT t.kind,t.amount_minor::text,t.transaction_date::text,c.name,t.description FROM transactions t JOIN categories c ON c.id=t.category_id AND c.user_id=t.user_id WHERE t.user_id=$1 ORDER BY t.transaction_date DESC,t.id DESC`, a.ID)
	if err != nil {
		t.Fatal("compare export")
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var rec [5]string
		if err := rows.Scan(&rec[0], &rec[1], &rec[2], &rec[3], &rec[4]); err != nil || n >= len(all) || !reflect.DeepEqual(rec[:], all[n]) {
			t.Fatal("export != database")
		}
		item := list.Items[n]
		if !reflect.DeepEqual([]string{item.Kind, strconv.FormatInt(item.Amount, 10), item.Day, item.Category, *item.Description}, all[n]) {
			t.Fatal("export != HTTP")
		}
		n++
	}
	if rows.Err() != nil || n != 4 {
		t.Fatal("DB count")
	}
	clone := newAccount(t)
	empty, _, _ := clone.exportCSV(t, "gateway", "")
	if len(empty) != 0 {
		t.Fatal("missing empty export")
	}
	imported, _ := clone.importCSV(t, "gateway", string(raw), 200)
	copyRows, _, _ := clone.exportCSV(t, "gateway2", "")
	if imported.Imported != 4 || !reflect.DeepEqual(copyRows, all) {
		t.Fatal("financial round trip")
	}
	if err := os.WriteFile("/state/csv", []byte(strings.Join([]string{id1, id2, id3, id4}, "\n")), 0600); err != nil {
		t.Fatal("CSV evidence")
	}
	t.Logf("CSV control %d/%d/%d/%d v5 -> %d/%d/%d/%d v5; rows=%d narrow=%d DB=HTTP=CSV, income=50000 expense=101250 balance=-51250", first.Processed, first.Imported, first.Replayed, first.Rejected, second.Processed, second.Imported, second.Replayed, second.Rejected, n, len(short))
}
