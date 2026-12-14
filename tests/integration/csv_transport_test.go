//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

func csvMeta(n int64) *pb.ImportTransactionsRequest {
	return &pb.ImportTransactionsRequest{Part: &pb.ImportTransactionsRequest_Metadata{Metadata: &pb.ImportMetadata{SizeBytes: &n}}}
}
func csvBytes(s string) *pb.ImportTransactionsRequest {
	return &pb.ImportTransactionsRequest{Part: &pb.ImportTransactionsRequest_Chunk{Chunk: []byte(s)}}
}
func csvContext(ctx context.Context, a account) context.Context {
	return rpcmeta.Outgoing(rpcmeta.WithVerifiedUser(ctx, uuid.MustParse(a.ID)))
}

func TestCSVTransport(t *testing.T) {
	a := newAccount(t)
	p := testdb.Pool(t, "ledger", false)
	before := snapshotOwner(t, p, a.ID)
	const row = "expense,10,2026-12-10,Кафе\n"
	const valid = csvHeader + row
	const size = 5 << 20
	exact := valid + strings.Repeat("\n", size-len(valid))
	const invalid = "expense,-1,2026-12-10,Food\n"
	for _, s := range []string{"", csvHeader + "\xff", "kind,amount_minor\n", csvHeader + "expense,1,2026-12-01,\"bad", valid + "\"unterminated"} {
		a.importCSV(t, "gateway", s, 400)
	}
	a.importCSV(t, "gateway", valid+strings.Repeat(invalid, 10000), 413)
	a.importCSV(t, "gateway", exact+"x", 413)
	// Unknown Content-Length forces the byte-counting path.
	if _, _, err := a.sendCSV(t.Context(), "gateway", io.NopCloser(strings.NewReader(exact+"x")), 413); err != nil {
		t.Fatal(err)
	}
	empty, _ := a.importCSV(t, "gateway", csvHeader, 200)
	if empty.Processed != 0 {
		t.Fatal("header only")
	}
	a.expect(t, get("transactions/export.csv?from=2026-12-05&to=2026-12-01"), 400, "VALIDATION_ERROR")
	client := pb.NewLedgerServiceClient(reportConn(t))
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	call := func(parts ...*pb.ImportTransactionsRequest) (*pb.ImportTransactionsResponse, error) {
		stream, err := client.ImportTransactions(csvContext(ctx, a))
		if err != nil {
			return nil, err
		}
		for _, part := range parts {
			if err := stream.Send(part); err != nil {
				if err == io.EOF {
					break
				}
				return nil, err
			}
		}
		return stream.CloseAndRecv()
	}
	for _, seq := range [][]*pb.ImportTransactionsRequest{nil, {csvBytes(valid)}, {csvMeta(1), csvBytes(valid), csvMeta(1)}, {csvMeta(-1)}, {csvMeta(1), {}}, {csvMeta(0), csvBytes("")}} {
		if _, err := call(seq...); status.Code(err) != codes.InvalidArgument {
			t.Fatal("stream order", status.Code(err))
		}
	}
	if _, err := call(csvMeta(1), csvBytes(strings.Repeat("x", 1<<20))); status.Code(err) != codes.ResourceExhausted {
		t.Fatal("message cap", status.Code(err))
	}
	chunks := []*pb.ImportTransactionsRequest{csvMeta(1), csvBytes(valid)}
	for range 10 {
		chunks = append(chunks, csvBytes(strings.Repeat(" ", 1<<19)))
	}
	if _, err := call(chunks...); rpcfault.From(err).Reason != "FILE_TOO_LARGE" {
		t.Fatal("actual byte cap", status.Code(err))
	}
	interrupted, stop := context.WithCancel(csvContext(ctx, a))
	stream, err := client.ImportTransactions(interrupted)
	if err != nil || stream.Send(csvMeta(1)) != nil || stream.Send(csvBytes(valid)) != nil {
		t.Fatal("interrupted upload setup")
	}
	stop()
	if _, err := stream.CloseAndRecv(); status.Code(err) != codes.Canceled {
		t.Fatal("expected canceled upload", err)
	}
	if before != snapshotOwner(t, p, a.ID) {
		t.Fatal("fatal file error changed data")
	}
	ok, _ := a.importCSV(t, "gateway", exact, 200)
	if ok.Imported != 1 {
		t.Fatal("exact byte limit")
	}
	atLimit, _ := a.importCSV(t, "gateway", valid+strings.Repeat(invalid, 9999), 200)
	if atLimit.Processed != 10000 || atLimit.Imported != 1 || atLimit.Rejected != 9999 || !atLimit.Truncated || len(atLimit.Errors) != 100 {
		t.Fatal("exact row cap or truncation")
	}
	split := "\ufeff" + strings.TrimSpace(csvHeader) + ",description\r\nexpense,1,2026-12-12,Кафе,\"Строка\r\nс \"\"цитатой\"\"\""
	parts := []*pb.ImportTransactionsRequest{csvMeta(1)}
	for i := range len(split) {
		parts = append(parts, csvBytes(split[i:i+1]))
	}
	result, err := call(parts...)
	if err != nil || result.Imported != 1 {
		t.Fatal("multibyte chunks", err)
	}
	a.version(t, p, 3)
	records, _, _ := a.exportCSV(t, "gateway", "?from=2026-12-12")
	if len(records) != 1 || records[0][4] != "Строка\nс \"цитатой\"" {
		t.Fatal("quoted CSV value")
	}
	t.Log("CSV bounds: 5242880 bytes and 10000 rows accepted, +1 rejected, 9999 errors capped at 100, split UTF-8/quotes OK")
	testLargeCSV(t, client)
}

func testLargeCSV(t *testing.T, client pb.LedgerServiceClient) {
	a := newAccount(t)
	p := testdb.Pool(t, "ledger", false)
	var input strings.Builder
	input.WriteString(strings.TrimSpace(csvHeader) + ",description\n")
	for i := range 1100 {
		fmt.Fprintf(&input, "income,%d,2026-12-31,Books,%s\n", i+1, strings.Repeat("x", 970))
	}
	got, _ := a.importCSV(t, "gateway", input.String(), 200)
	if got.Imported != 1100 || input.Len() <= 1<<20 {
		t.Fatal("large import", got.Imported)
	}
	rows, raw, _ := a.exportCSV(t, "gateway2", "")
	if len(rows) != 1100 || len(raw) <= 1<<20 {
		t.Fatal("large export")
	}
	var amounts []string
	if err := p.QueryRow(t.Context(), "SELECT array_agg(amount_minor::text ORDER BY transaction_date DESC,id DESC) FROM transactions WHERE user_id=$1", a.ID).Scan(&amounts); err != nil || len(amounts) != 1100 {
		t.Fatal("large snapshot")
	}
	for i, row := range rows {
		if row[1] != amounts[i] {
			t.Fatal("same day UUID ordering")
		}
	}
	ctx, stop := context.WithCancel(csvContext(t.Context(), a))
	defer stop()
	download, err := client.ExportTransactions(ctx, &pb.ExportTransactionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	first, err := download.Recv()
	if err != nil || len(first.Chunk) > 64<<10 || len(first.Chunk) == 0 {
		t.Fatal("missing export chunks")
	}
	stop()
	for err == nil {
		_, err = download.Recv()
	}
	if status.Code(err) != codes.Canceled {
		t.Fatal("export cancellation", status.Code(err))
	}
	again, _, _ := a.exportCSV(t, "gateway", "")
	if !reflect.DeepEqual(rows, again) {
		t.Fatal("export retry order")
	}
	t.Logf("CSV large HTTP import=%d export=%d, %d same-day rows in DB order, cancel and retry OK", input.Len(), len(raw), len(rows))
}
