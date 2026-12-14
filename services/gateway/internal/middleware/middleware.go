package middleware

import (
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := rpcmeta.WithRequestID(r.Context(), "")
		w.Header().Set("X-Request-ID", rpcmeta.RequestID(ctx))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func Access(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			writer := chimw.NewWrapResponseWriter(w, r.ProtoMajor)
			defer func() {
				path := chi.RouteContext(r.Context()).RoutePattern()
				if path == "" {
					path = "<unmatched>"
				}
				status := writer.Status()
				if status == 0 {
					status = http.StatusOK
				}
				log.InfoContext(r.Context(), "request", "request_id", rpcmeta.RequestID(r.Context()),
					"method", r.Method, "path", path, "status", status, "duration", time.Since(start))
			}()
			next.ServeHTTP(writer, r)
		})
	}
}

func Recover(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writer := chimw.NewWrapResponseWriter(w, r.ProtoMajor)
			defer func() {
				if failure := recover(); failure != nil {
					if failure == http.ErrAbortHandler {
						panic(http.ErrAbortHandler)
					}
					log.ErrorContext(r.Context(), "handler panic", "request_id", rpcmeta.RequestID(r.Context()))
					if writer.Status() != 0 {
						panic(http.ErrAbortHandler)
					}
					response.Error(log, w, http.StatusInternalServerError, "INTERNAL", "Внутренняя ошибка")
				}
			}()
			next.ServeHTTP(writer, r)
		})
	}
}
