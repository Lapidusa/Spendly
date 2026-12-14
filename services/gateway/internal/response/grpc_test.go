package response

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestGRPCMapping(t *testing.T) {
	for _, tc := range []struct {
		code   codes.Code
		reason string
		http   int
	}{
		{codes.InvalidArgument, "INVALID_ARGUMENT", 400}, {codes.InvalidArgument, "VALIDATION_ERROR", 400}, {codes.Unauthenticated, "UNAUTHENTICATED", 401},
		{codes.PermissionDenied, "PERMISSION_DENIED", 403}, {codes.NotFound, "USER_NOT_FOUND", 404}, {codes.NotFound, "CATEGORY_NOT_FOUND", 404},
		{codes.NotFound, "TRANSACTION_NOT_FOUND", 404}, {codes.NotFound, "BUDGET_NOT_FOUND", 404}, {codes.AlreadyExists, "EMAIL_ALREADY_EXISTS", 409},
		{codes.AlreadyExists, "IDEMPOTENCY_CONFLICT", 409}, {codes.FailedPrecondition, "BUDGET_EXCEEDED", 409}, {codes.Aborted, "CONFLICT", 409},
		{codes.OutOfRange, "OUT_OF_RANGE", 400}, {codes.Unimplemented, "NOT_IMPLEMENTED", 501}, {codes.Internal, "INTERNAL_ERROR", 500},
		{codes.Unknown, "INTERNAL_ERROR", 500}, {codes.DataLoss, "INTERNAL_ERROR", 500}, {codes.Unavailable, "SERVICE_UNAVAILABLE", 503},
		{codes.DeadlineExceeded, "DEADLINE_EXCEEDED", 504}, {codes.ResourceExhausted, "RATE_LIMITED", 429},
		{codes.ResourceExhausted, "FILE_TOO_LARGE", 413}, {codes.ResourceExhausted, "OVERLOADED", 503}, {codes.Canceled, "CANCELED", 503},
	} {
		t.Run(tc.code.String()+"/"+tc.reason, func(t *testing.T) {
			st := status.New(tc.code, "private SQL")
			st, err := st.WithDetails(&errdetails.ErrorInfo{Domain: rpcfault.Domain, Reason: tc.reason, Metadata: map[string]string{"private": "SQL"}})
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			w.Header().Set("X-Request-ID", "request")
			GRPC(slog.Default(), w, httptest.NewRequest("GET", "/", nil), fmt.Errorf("private: %w", st.Err()))
			var b struct{ Error ErrorBody }
			if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
				t.Fatal(err)
			}
			if w.Code != tc.http || b.Error.Code != tc.reason || b.Error.RequestID != "request" || strings.Contains(w.Body.String(), "private") {
				t.Fatal(w.Code, w.Body)
			}
		})
	}
}

func TestPublicDetails(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	budget := rpcfault.Named("BUDGET_EXCEEDED")
	budget.Budget = &pb.BudgetExceededDetail{LimitMinor: 100000, SpentMinor: 70000, RemainingMinor: 30000, RequestedMinor: 70000}
	field := rpcfault.Named("VALIDATION_ERROR")
	field.Fields = []string{"email", "private SQL"}
	bad, _ := status.New(codes.ResourceExhausted, "private SQL").WithDetails(&errdetails.ErrorInfo{Reason: "FILE_TOO_LARGE", Domain: "foreign"})
	for _, tc := range []struct {
		err      error
		status   int
		fragment string
	}{
		{budget.Err(), 409, `"limit_minor":100000`}, {field.Err(), 400, `"fields":["email"]`},
		{errors.New("private SQL"), 500, "INTERNAL_ERROR"}, {context.DeadlineExceeded, 504, "DEADLINE_EXCEEDED"}, {context.Canceled, 503, "CANCELED"},
		{bad.Err(), 503, "OVERLOADED"},
	} {
		w := httptest.NewRecorder()
		GRPC(log, w, httptest.NewRequest("GET", "/", nil), tc.err)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.fragment) || strings.Contains(w.Body.String(), "private") {
			t.Fatal(w.Code, w.Body)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w := httptest.NewRecorder()
	GRPC(log, w, httptest.NewRequestWithContext(ctx, "GET", "/", nil), context.Canceled)
	if w.Body.Len() != 0 {
		t.Fatal("wrote to canceled request")
	}
}
