package handler

import (
	"log/slog"
	"net/http"

	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

func Ping(log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		response.JSON(log, w, http.StatusOK, struct {
			Status string `json:"status"`
		}{"ok"})
	}
}
