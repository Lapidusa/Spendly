package middleware

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

type requestIDKey struct{}

func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b [16]byte
		rand.Read(b[:])
		b[6] = b[6]&0x0f | 0x40
		b[8] = b[8]&0x3f | 0x80
		id := fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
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
				log.InfoContext(r.Context(), "request", "request_id", r.Context().Value(requestIDKey{}),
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
					log.ErrorContext(r.Context(), "handler panic", "request_id", r.Context().Value(requestIDKey{}))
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
