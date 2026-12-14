package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	a "github.com/Lapidusa/Spendly/gen/go/auth/v1"
	l "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/accessjwt"
	"github.com/Lapidusa/Spendly/internal/keypair"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/pkg/grpcutil"
	"github.com/Lapidusa/Spendly/services/gateway/internal/config"
	"github.com/Lapidusa/Spendly/services/gateway/internal/middleware"
	"github.com/Lapidusa/Spendly/services/gateway/internal/router"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type journal struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (j *journal) Write(p []byte) (int, error) { j.mu.Lock(); defer j.mu.Unlock(); return j.b.Write(p) }
func (j *journal) text() string                { j.mu.Lock(); defer j.mu.Unlock(); return j.b.String() }

type observation struct {
	id       string
	user     uuid.UUID
	deadline time.Time
	private  bool
}

func observe(ctx context.Context) observation {
	md, _ := metadata.FromIncomingContext(ctx)
	user, _ := rpcmeta.User(ctx)
	d, _ := ctx.Deadline()
	return observation{rpcmeta.RequestID(ctx), user, d, len(md.Get("authorization"))+len(md.Get("private")) != 0}
}

type authFixture struct {
	a.UnimplementedAuthServiceServer
	observed chan observation
	returned chan struct{}
}

func (f *authFixture) Register(context.Context, *a.RegisterRequest) (*a.RegisterResponse, error) {
	return nil, rpcfault.Named("VALIDATION_ERROR").Err()
}

func (f *authFixture) Login(ctx context.Context, req *a.LoginRequest) (*a.LoginResponse, error) {
	f.observed <- observe(ctx)
	defer func() { f.returned <- struct{}{} }()
	switch req.Email {
	case "":
		if req.Password == "" {
			return nil, rpcfault.Named("VALIDATION_ERROR").Err()
		}
	case "panic":
		panic("private-panic")
	case "wait":
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &a.LoginResponse{Token: &a.AccessToken{TokenType: "Bearer", AccessToken: "private-token"}}, nil
}

type ledgerFixture struct {
	l.UnimplementedLedgerServiceServer
	observed chan observation
	ended    chan struct{}
}

func (f *ledgerFixture) ListTransactions(ctx context.Context, req *l.ListTransactionsRequest) (*l.ListTransactionsResponse, error) {
	f.observed <- observe(ctx)
	if req.GetLimit() < 0 {
		return nil, errors.New("private-SQL")
	}
	return &l.ListTransactionsResponse{}, nil
}

func (f *ledgerFixture) ImportTransactions(s grpc.ClientStreamingServer[l.ImportTransactionsRequest, l.ImportTransactionsResponse]) error {
	defer func() { f.ended <- struct{}{} }()
	first, err := s.Recv()
	if err != nil {
		return err
	}
	if first.GetMetadata() == nil {
		return rpcfault.Named("INVALID_ARGUMENT").Err()
	}
	var chunks int32
	for {
		req, err := s.Recv()
		if errors.Is(err, io.EOF) {
			return s.SendAndClose(&l.ImportTransactionsResponse{Processed: chunks})
		}
		if err != nil {
			return err
		}
		if len(req.GetChunk()) == 0 {
			return rpcfault.Named("INVALID_ARGUMENT").Err()
		}
		chunks++
	}
}
func (f *ledgerFixture) ExportTransactions(req *l.ExportTransactionsRequest, s grpc.ServerStreamingServer[l.ExportTransactionsResponse]) error {
	defer func() { f.ended <- struct{}{} }()
	if err := s.Send(&l.ExportTransactionsResponse{Chunk: []byte("private-CSV")}); err != nil {
		return err
	}
	switch req.GetFrom() {
	case "error":
		return errors.New("private-SQL")
	case "panic":
		panic("private-panic")
	case "wait":
		<-s.Context().Done()
		return s.Context().Err()
	}
	return s.Send(&l.ExportTransactionsResponse{Chunk: []byte("last")})
}

type fixture struct {
	*Clients
	auth     *authFixture
	ledger   *ledgerFixture
	log      *slog.Logger
	j        *journal
	stopAuth context.CancelFunc
}

func setup(t *testing.T, stream time.Duration) *fixture {
	t.Helper()
	j := new(journal)
	log := slog.New(slog.NewJSONHandler(j, nil))
	start := func(service string, register func(grpc.ServiceRegistrar)) (string, context.CancelFunc) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		o := grpcutil.Options{Register: register, Policy: grpcutil.Policy{UnaryTimeout: 4 * time.Second, StreamTimeout: 4 * time.Second}}
		go func() { done <- grpcutil.Serve(ctx, ln, time.Second, log.With("service", service), o) }()
		t.Cleanup(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(4 * time.Second):
				t.Error("server did not stop")
			}
		})
		return ln.Addr().String(), cancel
	}
	auth := &authFixture{observed: make(chan observation, 16), returned: make(chan struct{}, 16)}
	ledger := &ledgerFixture{observed: make(chan observation, 16), ended: make(chan struct{}, 16)}
	authAddr, stop := start("auth", func(reg grpc.ServiceRegistrar) { a.RegisterAuthServiceServer(reg, auth) })
	ledgerAddr, _ := start("ledger", func(reg grpc.ServiceRegistrar) { l.RegisterLedgerServiceServer(reg, ledger) })
	clients, err := New(config.Config{AuthAddr: authAddr, LedgerAddr: ledgerAddr, RequestTimeout: 2 * time.Second, StreamTimeout: stream}, log.With("service", "gateway"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clients.Close() })
	// Both servers start asynchronously. Wait for the fixture only, keeping
	// production deadlines and every assertion after startup unchanged.
	startup, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	for {
		if err := clients.Ready(startup); err == nil {
			break
		}
		select {
		case <-startup.Done():
			t.Fatal("test gRPC servers did not become ready", startup.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
	return &fixture{clients, auth, ledger, log, j, stop}
}
func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(4 * time.Second):
		t.Fatal("handler did not signal")
		var zero T
		return zero
	}
}
func requireCode(t *testing.T, err error, want codes.Code) {
	t.Helper()
	if status.Code(err) != want {
		t.Fatalf("got %v, want %s", err, want)
	}
}

func TestGatewayUnaryTransport(t *testing.T) {
	f := setup(t, 2*time.Second)
	id := uuid.NewString()
	user := uuid.New()
	ctx := rpcmeta.WithVerifiedUser(rpcmeta.WithRequestID(t.Context(), id), user)
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "private-auth", "private", "header")
	login, err := f.Auth.Login(ctx, &a.LoginRequest{Password: "private-password"})
	if err != nil || login.GetToken().GetTokenType() != "Bearer" {
		t.Fatal("login", err)
	}
	_, err = f.Ledger.ListTransactions(ctx, &l.ListTransactionsRequest{})
	requireCode(t, err, codes.OK)
	for _, obs := range []observation{receive(t, f.auth.observed), receive(t, f.ledger.observed)} {
		if obs.id != id || obs.user != user || obs.private || obs.deadline.IsZero() {
			t.Fatal("propagation", obs)
		}
	}
	_, err = f.Auth.Register(ctx, &a.RegisterRequest{})
	requireCode(t, err, codes.InvalidArgument)
	_, err = f.Ledger.ListBudgets(ctx, &l.ListBudgetsRequest{})
	requireCode(t, err, codes.Unimplemented)
	_, err = f.Auth.Login(ctx, &a.LoginRequest{Email: "panic"})
	requireCode(t, err, codes.Internal)
	_, err = f.Ledger.ListTransactions(ctx, &l.ListTransactionsRequest{Limit: proto.Int32(-1)})
	requireCode(t, err, codes.Internal)
	if strings.Contains(err.Error(), "private") || strings.Contains(f.j.text(), "private-") {
		t.Fatal("private data exposed")
	}
	_, err = f.Auth.Login(ctx, &a.LoginRequest{Password: strings.Repeat("x", grpcutil.MaxMessageBytes)})
	requireCode(t, err, codes.ResourceExhausted)
	if _, err = f.Auth.Login(ctx, &a.LoginRequest{Email: "healthy"}); err != nil {
		t.Fatal("service after panic", err)
	}
}

func TestHTTPToLedgerIdentity(t *testing.T) {
	f := setup(t, time.Second)
	r := router.New(f.log, f.Ready, f.Auth, f.Ledger, nil)
	r.Get("/fixture", func(w http.ResponseWriter, r *http.Request) {
		_, err := f.Ledger.ListTransactions(r.Context(), &l.ListTransactionsRequest{})
		if err != nil {
			t.Error(err)
		}
	})
	req := httptest.NewRequest("GET", "/fixture", nil)
	req.Header.Set("X-User-ID", uuid.NewString())
	req.Header.Set("Authorization", "private-client")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	o := receive(t, f.ledger.observed)
	if o.id != w.Header().Get("X-Request-ID") || o.user != uuid.Nil || o.private {
		t.Fatal(o)
	}
}
func TestUnaryCancellationAndDeadline(t *testing.T) {
	for _, early := range []bool{false, true} {
		f := setup(t, time.Second)
		deadline := time.Now().Add(400 * time.Millisecond)
		ctx, cancel := context.WithDeadline(t.Context(), deadline)
		done := make(chan error, 1)
		go func() { _, err := f.Auth.Login(ctx, &a.LoginRequest{Email: "wait"}); done <- err }()
		obs := receive(t, f.auth.observed)
		if obs.deadline.After(deadline.Add(15 * time.Millisecond)) {
			cancel()
			t.Fatal("deadline extended")
		}
		want := codes.DeadlineExceeded
		if early {
			cancel()
			want = codes.Canceled
		}
		requireCode(t, receive(t, done), want)
		cancel()
		receive(t, f.auth.returned)
	}
}
func TestReadinessOnServiceLoss(t *testing.T) {
	f := setup(t, time.Second)
	r := router.New(f.log, f.Ready, f.Auth, f.Ledger, nil)
	f.stopAuth()
	deadline := time.Now().Add(4 * time.Second)
	for {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/ready", nil))
		if w.Code == 503 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("remained ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/ping", nil))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
}

func TestCSVTransport(t *testing.T) {
	f := setup(t, 2*time.Second)
	stream, err := f.Ledger.ImportTransactions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	err = stream.Send(&l.ImportTransactionsRequest{Part: &l.ImportTransactionsRequest_Metadata{Metadata: &l.ImportMetadata{}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"private-CSV", "second"} {
		if err := stream.Send(&l.ImportTransactionsRequest{Part: &l.ImportTransactionsRequest_Chunk{Chunk: []byte(part)}}); err != nil {
			t.Fatal(err)
		}
	}
	result, err := stream.CloseAndRecv()
	if err != nil || result.GetProcessed() != 2 {
		t.Fatal(result, err)
	}
	receive(t, f.ledger.ended)
	for _, mode := range []string{"ok", "error", "panic"} {
		s, err := f.Ledger.ExportTransactions(t.Context(), &l.ExportTransactionsRequest{From: &mode})
		if err != nil {
			t.Fatal(err)
		}
		first, err := s.Recv()
		if err != nil || string(first.Chunk) != "private-CSV" {
			t.Fatal("first chunk", err)
		}
		second, err := s.Recv()
		if mode == "ok" {
			if err != nil || string(second.Chunk) != "last" {
				t.Fatal("second chunk", err)
			}
			_, err = s.Recv()
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
		} else {
			requireCode(t, err, codes.Internal)
		}
		receive(t, f.ledger.ended)
	}
	if strings.Contains(f.j.text(), "private-") {
		t.Fatal("stream data exposed")
	}
}
func TestStreamLifetime(t *testing.T) {
	for _, early := range []bool{true, false} {
		f := setup(t, 350*time.Millisecond)
		ctx, cancel := context.WithCancel(t.Context())
		id := uuid.NewString()
		s, err := f.Ledger.ExportTransactions(rpcmeta.WithRequestID(ctx, id), &l.ExportTransactionsRequest{From: proto.String("wait")})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		if _, err := s.Recv(); err != nil {
			cancel()
			t.Fatal(err)
		}
		if strings.Contains(f.j.text(), id) {
			cancel()
			t.Fatal("stream logged before completion")
		}
		time.Sleep(20 * time.Millisecond)
		want := codes.DeadlineExceeded
		if early {
			cancel()
			want = codes.Canceled
		}
		_, err = s.Recv()
		requireCode(t, err, want)
		cancel()
		receive(t, f.ledger.ended)
		// grpc-go can finish a canceled stream on its transport goroutine.
		until := time.Now().Add(2 * time.Second)
		for {
			completed := 0
			for _, line := range strings.Split(f.j.text(), "\n") {
				var record struct {
					ID       string `json:"request_id"`
					Service  string
					Duration int64
					Method   string `json:"grpc_method"`
				}
				if json.Unmarshal([]byte(line), &record) == nil && record.Service == "gateway" && record.ID == id && record.Method == l.LedgerService_ExportTransactions_FullMethodName {
					completed++
					if record.Duration < int64(15*time.Millisecond) {
						t.Fatal("duration excludes stream")
					}
				}
			}
			if completed == 1 {
				break
			}
			if completed > 1 || time.Now().After(until) {
				t.Fatal("client completion records", completed)
			}
			time.Sleep(time.Millisecond)
		}
	}
}

func TestVerifiedIdentityReachesLedger(t *testing.T) {
	f := setup(t, time.Second)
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
	a, b := uuid.New(), uuid.New()
	raw, _, err := signer.Issue(a)
	if err != nil {
		t.Fatal("signing")
	}
	r := router.New(f.log, f.Ready, f.Auth, f.Ledger, verifier)
	r.With(middleware.Bearer(f.log, verifier)).Get("/verified-fixture", func(w http.ResponseWriter, r *http.Request) {
		_, err := f.Ledger.ListTransactions(r.Context(), &l.ListTransactionsRequest{})
		if err != nil {
			t.Error("Ledger call failed")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	req := httptest.NewRequest("GET", "/verified-fixture", nil)
	req.Header.Set("X-User-ID", b.String())
	req.Header.Set("Authorization", "Bearer "+raw)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 204 {
		t.Fatal("middleware rejected valid JWT")
	}
	o := receive(t, f.ledger.observed)
	if o.id == "" || o.id != w.Header().Get("X-Request-ID") || o.user != a || o.private {
		t.Fatal("gRPC identity or header mismatch")
	}
	for _, secret := range []string{raw, private, public, "Bearer "} {
		if strings.Contains(f.j.text(), secret) {
			t.Fatal("private data in transport logs")
		}
	}
}

func TestDiagnosticRPCs(t *testing.T) {
	f := setup(t, time.Second)
	if err := f.CheckContracts(t.Context()); err == nil {
		t.Fatal("diagnostic accepted a Ledger call without a verified owner")
	}
	if matches(status.Error(codes.Unimplemented, "unknown"), codes.Unimplemented, "NOT_IMPLEMENTED") {
		t.Fatal("unexpected success for unknown service")
	}
}
