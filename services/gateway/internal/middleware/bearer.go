package middleware

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/Lapidusa/Spendly/internal/accessjwt"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

func Bearer(log *slog.Logger, verifier *accessjwt.Verifier) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			headers := r.Header.Values("Authorization")
			if len(headers) == 1 {
				scheme, raw, found := strings.Cut(headers[0], " ")
				if found && strings.EqualFold(scheme, "Bearer") && raw != "" && !strings.ContainsAny(raw, " ,\t\r\n") {
					if id, valid := verifier.Verify(raw); valid {
						ctx := rpcmeta.WithVerifiedUser(r.Context(), id)
						next.ServeHTTP(w, r.WithContext(ctx))
						return
					}
				}
			}
			w.Header().Set("WWW-Authenticate", "Bearer")
			response.GRPC(log, w, r, rpcfault.Named("UNAUTHENTICATED").Err())
		})
	}
}
