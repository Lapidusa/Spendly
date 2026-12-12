package grpcapp

import (
	"strings"
	"testing"
)

func TestInvalidServicePort(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("SHUTDOWN_TIMEOUT", "1s")
	for _, tc := range []struct {
		name, key string
		port      int
	}{{"auth", "AUTH_GRPC_PORT", 50051}, {"ledger", "LEDGER_GRPC_PORT", 50052}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.key, "-1")
			if err := Run(t.Context(), tc.name, tc.port, nil, Schema{}); err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("error: %v", err)
			}
		})
	}
}
