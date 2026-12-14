package response

import (
	"context"
	"errors"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"log/slog"
	"net/http"
)

// GRPC writes only allowlisted details. A disconnected HTTP caller needs no response.
func GRPC(log *slog.Logger, w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(r.Context().Err(), context.Canceled) {
		return
	}
	f := rpcfault.From(err)
	details := map[string]any{}
	if len(f.Fields) > 0 {
		details["fields"] = f.Fields
	}
	if b := f.Budget; b != nil {
		details["limit_minor"] = b.LimitMinor
		details["spent_minor"] = b.SpentMinor
		details["remaining_minor"] = b.RemainingMinor
		details["requested_minor"] = b.RequestedMinor
	}
	writeError(log, w, f.HTTP, f.Reason, f.Message, details)
}
