package config

import (
	"strings"
	"testing"
	"time"
)

func environment(t *testing.T) {
	t.Helper()
	for key, value := range map[string]string{
		"APP_ENV": "test", "SHUTDOWN_TIMEOUT": "4s", "GATEWAY_HTTP_PORT": "9100", "GATEWAY_READ_TIMEOUT": "1500ms",
		"GATEWAY_READ_HEADER_TIMEOUT": "500ms", "GATEWAY_WRITE_TIMEOUT": "2s", "GATEWAY_IDLE_TIMEOUT": "1m",
	} {
		t.Setenv(key, value)
	}
}

func TestLoad(t *testing.T) {
	environment(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 9100 || cfg.ReadTimeout != 1500*time.Millisecond || cfg.ReadHeaderTimeout != 500*time.Millisecond ||
		cfg.WriteTimeout != 2*time.Second || cfg.IdleTimeout != time.Minute || cfg.ShutdownTimeout != 4*time.Second || cfg.Environment != "test" {
		t.Fatalf("config: %+v", cfg)
	}
}

func TestInvalidConfig(t *testing.T) {
	environment(t)
	for _, tc := range []struct{ key, value string }{
		{"GATEWAY_HTTP_PORT", "abc"}, {"GATEWAY_HTTP_PORT", "0"}, {"GATEWAY_HTTP_PORT", "65536"}, {"GATEWAY_HTTP_PORT", ""},
		{"GATEWAY_READ_TIMEOUT", "3"}, {"GATEWAY_READ_HEADER_TIMEOUT", "0s"}, {"GATEWAY_WRITE_TIMEOUT", "-1s"},
		{"GATEWAY_IDLE_TIMEOUT", "invalid"}, {"SHUTDOWN_TIMEOUT", "0s"}, {"APP_ENV", "mistyped"},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("error: %v", err)
			}
		})
	}
}
