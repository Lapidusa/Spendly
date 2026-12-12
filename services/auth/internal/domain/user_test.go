package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestHashRedaction(t *testing.T) {
	u := User{PasswordHash: "synthetic-marker"}
	b, err := json.Marshal(u)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := json.Marshal(u.PasswordHash)
	if err != nil || string(hash) != `"[redacted]"` {
		t.Fatal("unsafe hash serialization")
	}
	var out bytes.Buffer
	slog.New(slog.NewJSONHandler(&out, nil)).Info("test", "user", u, "hash", u.PasswordHash)
	if strings.Contains(string(b)+out.String()+fmt.Sprintf("%+v %#v", u, u), "synthetic-marker") {
		t.Fatal("hash disclosed")
	}
}
