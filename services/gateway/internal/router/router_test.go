package router

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

func TestHTTPContract(t *testing.T) {
	var logs bytes.Buffer
	r := New(slog.New(slog.NewJSONHandler(&logs, nil)), func(context.Context) error { return nil }, nil, nil, nil)
	r.Get("/broken", func(http.ResponseWriter, *http.Request) { panic("sensitive panic value") })
	seen := make(map[string]bool)
	uuid := regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`)
	for _, tc := range []struct {
		method, path string
		status       int
		code         string
	}{
		{"GET", "/ping", 200, ""},
		{"GET", "/missing", 404, "NOT_FOUND"},
		{"POST", "/ping", 405, "METHOD_NOT_ALLOWED"},
		{"GET", "/broken", 500, "INTERNAL"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			logs.Reset()
			req := httptest.NewRequest(tc.method, tc.path+"?key=private-query", nil)
			req.Header.Set("Authorization", "private-header")
			req.Header.Set("X-Request-ID", "untrusted")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != tc.status || w.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("status %d, headers %v", w.Code, w.Header())
			}
			id := w.Header().Get("X-Request-ID")
			if !uuid.MatchString(id) || seen[id] {
				t.Fatalf("request id %q", id)
			}
			seen[id] = true
			if tc.code == "" {
				var body map[string]string
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body) != 1 || body["status"] != "ok" {
					t.Fatalf("ping: %s", w.Body)
				}
			} else {
				var body struct{ Error response.ErrorBody }
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if body.Error.Code != tc.code || body.Error.RequestID != id || body.Error.Details == nil || body.Error.Message == "" {
					t.Fatalf("error: %s", w.Body)
				}
			}
			if tc.status == 405 && w.Header().Get("Allow") != "GET" {
				t.Fatal("missing Allow: GET")
			}
			for _, secret := range []string{"private-query", "private-header", "sensitive panic value"} {
				if strings.Contains(logs.String()+w.Body.String(), secret) {
					t.Fatal("sensitive value disclosed")
				}
			}
			lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
			var entry struct {
				RequestID    string `json:"request_id"`
				Status       int
				Method, Path string
				Duration     *int64
			}
			if err := json.Unmarshal([]byte(lines[len(lines)-1]), &entry); err != nil {
				t.Fatal(err)
			}
			if entry.Status != tc.status || entry.Method != tc.method || entry.Path == "" || entry.RequestID != id || entry.Duration == nil {
				t.Fatalf("access log: %+v", entry)
			}
		})
	}
}
