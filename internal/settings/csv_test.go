package settings

import (
	"strings"
	"testing"
)

func TestCSVLimits(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{"CSV_WORKERS", "0"}, {"CSV_WORKERS", "33"}, {"CSV_MAX_FILE_SIZE", "-1"}, {"CSV_MAX_FILE_SIZE", "16777217"}, {"CSV_MAX_ROWS", "100001"}, {"CSV_MAX_ROWS", "invalid"},
	} {
		t.Run(tc.name+tc.value, func(t *testing.T) {
			t.Setenv(tc.name, tc.value)
			if _, err := LoadCSV(); err == nil || !strings.Contains(err.Error(), tc.name) {
				t.Fatal("expected invalid limit")
			}
		})
	}
}
