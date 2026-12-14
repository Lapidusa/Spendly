// Package rpcmeta carries only identities established inside the service boundary.
package rpcmeta

import (
	"context"
	"github.com/google/uuid"
	"google.golang.org/grpc/metadata"
)

type requestKey struct{}
type userKey struct{}

func ParseID(s string) (uuid.UUID, bool) {
	id, err := uuid.Parse(s)
	return id, err == nil && id != uuid.Nil && id.String() == s
}

func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestKey{}).(string)
	return id
}

func WithRequestID(ctx context.Context, id string) context.Context {
	if _, ok := ParseID(id); !ok {
		id = uuid.NewString()
	}
	return context.WithValue(ctx, requestKey{}, id)
}

// WithVerifiedUser is used only after identity verification or on trusted RPC ingress.
func WithVerifiedUser(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, userKey{}, id)
}
func User(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(userKey{}).(uuid.UUID)
	return id, ok && id != uuid.Nil
}

func Outgoing(ctx context.Context) context.Context {
	ctx = WithRequestID(ctx, RequestID(ctx))
	md := metadata.Pairs("x-request-id", RequestID(ctx))
	if id, ok := User(ctx); ok {
		md.Set("x-user-id", id.String())
	}
	return metadata.NewOutgoingContext(ctx, md)
}

func Incoming(ctx context.Context) (context.Context, bool) {
	md, _ := metadata.FromIncomingContext(ctx)
	var request string
	if ids := md.Get("x-request-id"); len(ids) == 1 {
		request = ids[0]
	}
	ctx = WithRequestID(ctx, request)
	ids := md.Get("x-user-id")
	if len(ids) == 0 {
		return ctx, true
	}
	if len(ids) != 1 {
		return ctx, false
	}
	id, ok := ParseID(ids[0])
	if !ok {
		return ctx, false
	}
	return WithVerifiedUser(ctx, id), true
}
