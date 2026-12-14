package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"unicode/utf8"

	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

const maxJSONBody = 16 << 10

func invalid(log *slog.Logger, w http.ResponseWriter, r *http.Request) {
	response.GRPC(log, w, r, rpcfault.Named("VALIDATION_ERROR").Err())
}

func readObject(log *slog.Logger, w http.ResponseWriter, r *http.Request, fields map[string]any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		response.Error(log, w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Ожидается application/json")
		return false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBody))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		response.Error(log, w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Слишком большой запрос")
		return false
	}
	if err != nil || r.URL.RawQuery != "" || !decodeObject(data, fields) {
		invalid(log, w, r)
		return false
	}
	return true
}

// Consume exact names once. **string denotes an optional string (empty is distinct
// from missing). Money is a positive JSON integer, never converted via float64.
func decodeObject(data []byte, fields map[string]any) bool {
	if !utf8.Valid(data) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			return false
		}
		value, err := dec.Token()
		if err != nil {
			return false
		}
		switch dest := fields[name].(type) {
		case *string:
			v, ok := value.(string)
			if !ok || v == "" {
				return false
			}
			*dest = v
		case **string:
			v, ok := value.(string)
			if !ok {
				return false
			}
			*dest = &v
		case *int64:
			n, ok := value.(json.Number)
			if !ok {
				return false
			}
			amount, err := n.Int64()
			if err != nil || amount <= 0 {
				return false
			}
			*dest = amount
		default:
			return false
		}
		delete(fields, name)
	}
	for _, dest := range fields {
		if _, optional := dest.(**string); !optional {
			return false
		}
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') {
		return false
	}
	_, err := dec.Token()
	return err == io.EOF
}
