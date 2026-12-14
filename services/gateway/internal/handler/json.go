package handler

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"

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
// from missing). jsontext rejects duplicate names, malformed UTF-8 and unpaired
// UTF-16 escapes instead of silently substituting a replacement character.
func decodeObject(data []byte, fields map[string]any) bool {
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	if token, err := dec.ReadToken(); err != nil || token.Kind() != jsontext.KindBeginObject {
		return false
	}
	for {
		key, err := dec.ReadToken()
		if err != nil {
			return false
		}
		if key.Kind() == jsontext.KindEndObject {
			break
		}
		if key.Kind() != jsontext.KindString {
			return false
		}
		name := key.String()
		value, err := dec.ReadToken()
		if err != nil {
			return false
		}
		switch dest := fields[name].(type) {
		case *string:
			if value.Kind() != jsontext.KindString || value.String() == "" {
				return false
			}
			*dest = value.String()
		case **string:
			if value.Kind() != jsontext.KindString {
				return false
			}
			v := value.String()
			*dest = &v
		case *int64:
			if value.Kind() != jsontext.KindNumber {
				return false
			}
			amount, err := value.Int()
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
	_, err := dec.ReadToken()
	return err == io.EOF
}
