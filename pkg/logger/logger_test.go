package logger

import (
	"bytes"
	"strings"
	"testing"
)

func TestLogger(t *testing.T) {
	for _, tc := range []struct {
		format, level, fragment string
		valid                   bool
	}{
		{"json", "DEBUG", `"service":"auth"`, true}, {"text", "info", "service=auth", true},
		{"xml", "INFO", "", false}, {"json", "invalid", "", false},
	} {
		t.Run(tc.format+"-"+tc.level, func(t *testing.T) {
			t.Setenv("LOG_FORMAT", tc.format)
			t.Setenv("LOG_LEVEL", tc.level)
			var out bytes.Buffer
			log, err := New(&out, "auth", "test")
			if (err == nil) != tc.valid {
				t.Fatalf("err: %v", err)
			}
			if err != nil {
				return
			}
			log.Debug("verbose")
			log.Info("started")
			if !strings.Contains(out.String(), tc.fragment) || strings.Contains(out.String(), "verbose") != (tc.level == "DEBUG") {
				t.Fatalf("log: %s", &out)
			}
		})
	}
}
