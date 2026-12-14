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

	pb "github.com/Lapidusa/Spendly/gen/go/auth/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

const maxAuthBody = 16 << 10

type Auth struct {
	Log    *slog.Logger
	Client pb.AuthServiceClient
}

type credentials struct{ email, password string }

// Decode the two exact field names once each, including escaped JSON keys.
func decodeCredentials(data []byte) (credentials, bool) {
	var c credentials
	if !utf8.Valid(data) {
		return c, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return c, false
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return c, false
		}
		value, err := dec.Token()
		str, ok := value.(string)
		if err != nil || !ok || str == "" {
			return c, false
		}
		switch key {
		case "email":
			if c.email != "" {
				return c, false
			}
			c.email = str
		case "password":
			if c.password != "" {
				return c, false
			}
			c.password = str
		default:
			return c, false
		}
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') {
		return c, false
	}
	_, err := dec.Token()
	return c, err == io.EOF && c.email != "" && c.password != ""
}

func (a Auth) read(w http.ResponseWriter, r *http.Request) (credentials, bool) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		response.Error(a.Log, w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Ожидается application/json")
		return credentials{}, false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAuthBody))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		response.Error(a.Log, w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Слишком большой запрос")
		return credentials{}, false
	}
	c, valid := decodeCredentials(data)
	if err != nil || !valid || r.URL.RawQuery != "" {
		response.GRPC(a.Log, w, r, rpcfault.Named("VALIDATION_ERROR").Err())
		return credentials{}, false
	}
	return c, true
}

func (a Auth) Register(w http.ResponseWriter, r *http.Request) {
	c, ok := a.read(w, r)
	if !ok {
		return
	}
	result, err := a.Client.Register(r.Context(), &pb.RegisterRequest{Email: c.email, Password: c.password})
	if err != nil {
		response.GRPC(a.Log, w, r, err)
		return
	}
	user := result.GetUser()
	if _, valid := rpcmeta.ParseID(user.GetId()); !valid || user.GetEmail() == "" {
		response.GRPC(a.Log, w, r, rpcfault.Named("INTERNAL_ERROR").Err())
		return
	}
	response.JSON(a.Log, w, http.StatusCreated, struct {
		ID    string `json:"id"`
		Email string `json:"email"`
	}{user.Id, user.Email})
}

func (a Auth) Login(w http.ResponseWriter, r *http.Request) {
	c, ok := a.read(w, r)
	if !ok {
		return
	}
	result, err := a.Client.Login(r.Context(), &pb.LoginRequest{Email: c.email, Password: c.password})
	if err != nil {
		response.GRPC(a.Log, w, r, err)
		return
	}
	token := result.GetToken()
	if token.GetTokenType() != "Bearer" || token.GetAccessToken() == "" || token.GetExpiresIn() <= 0 {
		response.GRPC(a.Log, w, r, rpcfault.Named("INTERNAL_ERROR").Err())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(a.Log, w, http.StatusOK, struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int64  `json:"expires_in"`
	}{token.AccessToken, token.TokenType, token.ExpiresIn})
}

func (a Auth) Me(w http.ResponseWriter, r *http.Request) {
	id, ok := rpcmeta.User(r.Context())
	if !ok {
		response.GRPC(a.Log, w, r, rpcfault.Named("UNAUTHENTICATED").Err())
		return
	}
	response.JSON(a.Log, w, http.StatusOK, map[string]string{"user_id": id.String()})
}
