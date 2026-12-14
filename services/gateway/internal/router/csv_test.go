package router

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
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

type fakeUpload struct {
	grpc.ClientStream
	ctx      context.Context
	messages []*pb.ImportTransactionsRequest
	eof      bool
	closed   bool
}

func (s *fakeUpload) Send(m *pb.ImportTransactionsRequest) error {
	if s.eof {
		return io.EOF
	}
	s.messages = append(s.messages, m)
	return nil
}
func (s *fakeUpload) CloseAndRecv() (*pb.ImportTransactionsResponse, error) {
	s.closed = true
	if s.eof {
		return nil, rpcfault.Named("FILE_TOO_LARGE").Err()
	}
	return &pb.ImportTransactionsResponse{}, nil
}

type fakeDownload struct {
	grpc.ClientStream
	first   bool
	failure error
}

func (s *fakeDownload) Recv() (*pb.ExportTransactionsResponse, error) {
	if s.first {
		s.first = false
		return &pb.ExportTransactionsResponse{Chunk: []byte("kind,amount_minor\n")}, nil
	}
	return nil, s.failure
}

type csvClient struct {
	pb.LedgerServiceClient
	upload   *fakeUpload
	download *fakeDownload
}

func (c *csvClient) ImportTransactions(ctx context.Context, _ ...grpc.CallOption) (pb.LedgerService_ImportTransactionsClient, error) {
	c.upload.ctx = ctx
	return c.upload, nil
}
func (c *csvClient) ExportTransactions(ctx context.Context, in *pb.ExportTransactionsRequest, _ ...grpc.CallOption) (pb.LedgerService_ExportTransactionsClient, error) {
	return c.download, nil
}

func csvRouter(t *testing.T, client *csvClient) (http.Handler, string, uuid.UUID) {
	t.Helper()
	private, public, err := keypair.Complete("", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("JWT_PRIVATE_KEY_BASE64", private)
	t.Setenv("JWT_PUBLIC_KEY_BASE64", public)
	s, err := accessjwt.LoadSigner()
	if err != nil {
		t.Fatal(err)
	}
	v, err := accessjwt.LoadVerifier(time.Now)
	if err != nil {
		t.Fatal(err)
	}
	owner := uuid.New()
	token, _, err := s.Issue(owner)
	if err != nil {
		t.Fatal(err)
	}
	return NewWithCSV(slog.New(slog.NewJSONHandler(io.Discard, nil)), nil, nil, client, v, 131072, time.Minute), token, owner
}

type brokenCSVBody struct{}

func (brokenCSVBody) Read(p []byte) (int, error) { return copy(p, "a,b\n1,2\n"), io.ErrUnexpectedEOF }

func TestCSVHTTP(t *testing.T) {
	c := &csvClient{}
	h, token, owner := csvRouter(t, c)
	const post = "import"
	const get = "export.csv"
	for _, tc := range []struct {
		path, media, auth, code string
		status                  int
	}{
		{post, "text/csv", "", "UNAUTHENTICATED", 401},
		{get, "", "", "UNAUTHENTICATED", 401},
		{post, "application/json", token, "UNSUPPORTED_MEDIA_TYPE", 415},
		{post, "text/csv; charset=windows-1251", token, "UNSUPPORTED_MEDIA_TYPE", 415},
		{post + "?user_id=a", "text/csv", token, "VALIDATION_ERROR", 400},
		{get + "?from=2026-02-29", "", token, "VALIDATION_ERROR", 400},
		{get + "?from=0001-01-01", "", token, "VALIDATION_ERROR", 400},
		{get + "?limit=1", "", token, "VALIDATION_ERROR", 400},
		{get + "?to=2026-01-01&to=2026-02-01", "", token, "VALIDATION_ERROR", 400},
		{get + "?user_id=xx", "", token, "VALIDATION_ERROR", 400},
		{get, "", token, "SERVICE_UNAVAILABLE", 503},
		{get, "", token, "DEADLINE_EXCEEDED", 504},
		{post, "text/csv", token, "FILE_TOO_LARGE", 413},
		{post, "text/csv; charset=UTF-8", token, "", 200},
	} {
		method := "GET"
		var body io.Reader
		if strings.HasPrefix(tc.path, post) {
			method = "POST"
			body = strings.NewReader(strings.Repeat("x", 70000))
		}
		c.upload = &fakeUpload{eof: tc.status == 413}
		c.download = &fakeDownload{failure: rpcfault.Named(tc.code).Err()}
		req := httptest.NewRequest(method, "/api/transactions/"+tc.path, body)
		req.Header.Set("Authorization", "Bearer "+tc.auth)
		req.Header.Set("X-User-ID", uuid.NewString())
		req.Header.Set("Content-Type", tc.media)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("%s HTTP %d want %d", tc.path, w.Code, tc.status)
		}
		id := w.Header().Get("X-Request-ID")
		if tc.status != 200 {
			var failure struct {
				Error response.ErrorBody `json:"error"`
			}
			if json.Unmarshal(w.Body.Bytes(), &failure) != nil || failure.Error.Code != tc.code || failure.Error.RequestID != id || id == "" {
				t.Fatal("CSV error envelope", tc.path, tc.code)
			}
			if tc.status != 413 && c.upload.ctx != nil {
				t.Fatal("invalid request reached RPC")
			}
			continue
		}
		user, ok := rpcmeta.User(c.upload.ctx)
		msgs := c.upload.messages
		if !ok || user != owner || rpcmeta.RequestID(c.upload.ctx) != id || !c.upload.closed || len(msgs) != 3 || msgs[0].GetMetadata().GetSizeBytes() != 70000 || len(msgs[1].GetChunk()) != 65536 || len(msgs[2].GetChunk()) != 4464 {
			t.Fatal("upload owner or chunking")
		}
	}
	for _, body := range []io.Reader{brokenCSVBody{}, io.LimitReader(strings.NewReader(strings.Repeat("x", 131073)), 131073)} {
		c.upload = &fakeUpload{}
		req := httptest.NewRequest("POST", "/api/transactions/import", body)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "text/csv")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if (w.Code != 400 && w.Code != 413) || c.upload.closed || c.upload.ctx.Err() != context.Canceled {
			t.Fatal("invalid upload reached successful EOF")
		}
	}
}

func TestCSVAbortAfterHeaders(t *testing.T) {
	c := &csvClient{download: &fakeDownload{first: true, failure: rpcfault.Named("SERVICE_UNAVAILABLE").Err()}}
	h, token, _ := csvRouter(t, c)
	srv := httptest.NewServer(h)
	defer srv.Close()
	req, err := http.NewRequestWithContext(t.Context(), "GET", srv.URL+"/api/transactions/export.csv", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !errors.Is(err, io.ErrUnexpectedEOF) || string(data) != "kind,amount_minor\n" {
		t.Fatal("late error must interrupt the HTTP stream", resp.StatusCode, err)
	}
}
