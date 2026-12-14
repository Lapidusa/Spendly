package router

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/accessjwt"
	"github.com/Lapidusa/Spendly/internal/keypair"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

type reportClient struct {
	pb.LedgerServiceClient
	calls int
	id    string
	owner uuid.UUID
	err   error
}

func (c *reportClient) GetSummary(ctx context.Context, in *pb.GetSummaryRequest, _ ...grpc.CallOption) (*pb.GetSummaryResponse, error) {
	c.calls++
	c.id = rpcmeta.RequestID(ctx)
	c.owner, _ = rpcmeta.User(ctx)
	if c.err != nil {
		return nil, c.err
	}
	return &pb.GetSummaryResponse{From: in.From, To: in.To}, nil
}

func TestSummaryHTTP(t *testing.T) {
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
	c := &reportClient{}
	router := New(slog.New(slog.NewJSONHandler(io.Discard, nil)), nil, nil, c, verifier)
	check := func(method, q, body, auth string, want, calls int, code string) {
		t.Helper()
		c.calls = 0
		req := httptest.NewRequest(method, "/api/reports/summary", strings.NewReader(body))
		req.URL.RawQuery = q
		req.Header.Set("X-User-ID", uuid.NewString())
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		id := w.Header().Get("X-Request-ID")
		if _, ok := rpcmeta.ParseID(id); !ok || w.Code != want || c.calls != calls || calls > 0 && (c.owner != owner || c.id != id) {
			t.Fatalf("%s %q HTTP %d calls %d", method, q, w.Code, c.calls)
		}
		if want == 200 {
			var j map[string]json.RawMessage
			if json.Unmarshal(w.Body.Bytes(), &j) != nil || string(j["months"]) != "[]" || string(j["categories"]) != "[]" || string(j["budget"]) != "null" || j["version"] != nil {
				t.Fatal("empty report contract")
			}
			return
		}
		var failure struct {
			Error response.ErrorBody `json:"error"`
		}
		if json.Unmarshal(w.Body.Bytes(), &failure) != nil || failure.Error.RequestID != id || failure.Error.Code != code || failure.Error.Message == "" || strings.Contains(w.Body.String(), "private") {
			t.Fatal("failure contract", want)
		}
	}
	const valid = "from=2026-12-15&to=2027-01-10"
	for _, auth := range []string{"", "bad"} {
		check("GET", valid, "", auth, 401, 0, "UNAUTHENTICATED")
	}
	check("POST", valid, "", token, 405, 0, "METHOD_NOT_ALLOWED")
	for _, q := range []string{"", "to=2027-01-10", "from=2026-12-15", "from=&to=2026-01-01", "from=2026-12-15&to=", valid + "&from=2026-12-15", valid + "&to=2027-01-10", valid + "&user_id=x", valid + "&extra=1", "from=%zz&to=2026-12-31", "from=2026-12-31&to=2026-12-30", "from=2027-02-29&to=2028-01-01", "from=0000-01-01&to=2026-01-01", "from=2026-1-01&to=2026-01-01"} {
		check("GET", q, "", token, 400, 0, "VALIDATION_ERROR")
	}
	check("GET", valid, "{}", token, 400, 0, "VALIDATION_ERROR")
	for _, q := range []string{valid, "from=0001-01-01&to=9999-12-31", "from=2028-02-29&to=2028-02-29"} {
		check("GET", q, "", token, 200, 1, "")
	}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{errors.New("private SQL"), 500, "INTERNAL_ERROR"}, {context.DeadlineExceeded, 504, "DEADLINE_EXCEEDED"},
		{rpcfault.Named("SERVICE_UNAVAILABLE").Err(), 503, "SERVICE_UNAVAILABLE"}, {rpcfault.Named("OVERLOADED").Err(), 503, "OVERLOADED"},
		{rpcfault.Named("OUT_OF_RANGE").Err(), 400, "OUT_OF_RANGE"},
	} {
		c.err = tc.err
		check("GET", valid, "", token, tc.status, 1, tc.code)
	}
}
