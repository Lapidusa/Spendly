package handler

import (
	"log/slog"
	"net/http"

	pb "github.com/Lapidusa/Spendly/gen/go/auth/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

type Auth struct {
	Log    *slog.Logger
	Client pb.AuthServiceClient
}

type credentials struct{ email, password string }

func (a Auth) read(w http.ResponseWriter, r *http.Request) (credentials, bool) {
	var c credentials
	ok := readObject(a.Log, w, r, map[string]any{"email": &c.email, "password": &c.password})
	return c, ok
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
	if r.URL.RawQuery != "" || r.ContentLength != 0 {
		invalid(a.Log, w, r)
		return
	}
	response.JSON(a.Log, w, http.StatusOK, map[string]string{"user_id": id.String()})
}
