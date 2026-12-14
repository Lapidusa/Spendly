package response

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

type ErrorBody struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Details   map[string]any `json:"details"`
	RequestID string         `json:"request_id"`
}

func JSON(log *slog.Logger, w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Warn("response write failed", "request_id", w.Header().Get("X-Request-ID"))
	}
}

func Error(log *slog.Logger, w http.ResponseWriter, status int, code, message string) {
	writeError(log, w, status, code, message, map[string]any{})
}
func writeError(log *slog.Logger, w http.ResponseWriter, status int, code, message string, details map[string]any) {
	JSON(log, w, status, struct {
		Error ErrorBody `json:"error"`
	}{
		ErrorBody{Code: code, Message: message, Details: details, RequestID: w.Header().Get("X-Request-ID")},
	})
}
