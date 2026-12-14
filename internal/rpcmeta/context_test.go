package rpcmeta

import (
	"github.com/google/uuid"
	"google.golang.org/grpc/metadata"
	"testing"
)

func TestIncomingIdentity(t *testing.T) {
	id := uuid.NewString()
	for _, tc := range []struct {
		name            string
		requests, users []string
		accept, keep    bool
	}{
		{"missing", nil, nil, true, false}, {"valid", []string{id}, []string{id}, true, true},
		{"invalid request", []string{"bad"}, nil, true, false}, {"duplicate request", []string{id, id}, nil, true, false},
		{"duplicate user", nil, []string{id, id}, false, false}, {"nil user", nil, []string{uuid.Nil.String()}, false, false},
		{"invalid user", nil, []string{"invalid"}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			md := metadata.MD{"x-request-id": tc.requests, "x-user-id": tc.users}
			ctx, ok := Incoming(metadata.NewIncomingContext(t.Context(), md))
			if ok != tc.accept {
				t.Fatal(ok)
			}
			if _, ok := ParseID(RequestID(ctx)); !ok || (RequestID(ctx) == id) != tc.keep {
				t.Fatal("request ID")
			}
			user, found := User(ctx)
			if found != tc.keep || found && user.String() != id {
				t.Fatal("user ID")
			}
		})
	}
}
