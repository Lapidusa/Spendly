package router

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	authv1 "github.com/Lapidusa/Spendly/gen/go/auth/v1"
	ledgerv1 "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/accessjwt"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/settings"
	"github.com/Lapidusa/Spendly/services/gateway/internal/handler"
	"github.com/Lapidusa/Spendly/services/gateway/internal/middleware"
	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

func New(log *slog.Logger, ready func(context.Context) error, authClient authv1.AuthServiceClient, ledgerClient ledgerv1.LedgerServiceClient, verifier *accessjwt.Verifier) *chi.Mux {
	return NewWithCSV(log, ready, authClient, ledgerClient, verifier, settings.DefaultCSVBytes, 2*time.Minute)
}

func NewWithCSV(log *slog.Logger, ready func(context.Context) error, authClient authv1.AuthServiceClient, ledgerClient ledgerv1.LedgerServiceClient, verifier *accessjwt.Verifier, maxBytes int, timeout time.Duration) *chi.Mux {
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.Access(log), middleware.Recover(log))
	r.Get("/ping", handler.Ping(log))
	r.Get("/ready", func(w http.ResponseWriter, req *http.Request) {
		if err := ready(req.Context()); err != nil {
			response.GRPC(log, w, req, rpcfault.Named("SERVICE_UNAVAILABLE").Err())
			return
		}
		response.JSON(log, w, http.StatusOK, map[string]string{"status": "ready"})
	})
	auth := handler.Auth{Log: log, Client: authClient}
	r.Post("/api/auth/register", auth.Register)
	r.Post("/api/auth/login", auth.Login)
	r.Group(func(protected chi.Router) {
		protected.Use(middleware.Bearer(log, verifier))
		protected.Get("/api/auth/me", auth.Me)
		finance := handler.Finance{Log: log, Client: ledgerClient}
		protected.Post("/api/transactions", finance.CreateTransaction)
		protected.Get("/api/transactions", finance.ListTransactions)
		protected.Post("/api/budgets", finance.UpsertBudget)
		protected.Get("/api/budgets", finance.ListBudgets)
		protected.Get("/api/reports/summary", finance.GetSummary)
		files := handler.CSV{Finance: finance, MaxBytes: maxBytes, Timeout: timeout}
		protected.Post("/api/transactions/import", files.Import)
		protected.Get("/api/transactions/export.csv", files.Export)
	})
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		response.Error(log, w, http.StatusNotFound, "NOT_FOUND", "Маршрут не найден")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
		// chi's custom 405 handler owns the Allow header.
		var allowed []string
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "CONNECT", "TRACE"} {
			if r.Match(chi.NewRouteContext(), method, req.URL.Path) {
				allowed = append(allowed, method)
			}
		}
		if len(allowed) > 0 {
			w.Header().Set("Allow", strings.Join(allowed, ", "))
		}
		response.Error(log, w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Метод не поддерживается")
	})
	return r
}
