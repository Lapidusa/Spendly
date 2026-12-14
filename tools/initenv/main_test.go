package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lapidusa/Spendly/internal/keypair"
)

func TestEnvironmentUpgrade(t *testing.T) {
	private, public, err := keypair.Complete("", "")
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := keypair.Complete("", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, initial string
		invalid       bool
	}{
		{"clean", "", false},
		{"old environment", "JWT_ACCESS_TTL=15m\r\n# local settings\r\nAUTH_DB_PASSWORD=unchanged\r\n", false},
		{"placeholders", privateName + "=\n" + publicName + "='' # preserved\n", false},
		{"private only", privateName + "=" + private, false},
		{"complete", privateName + "=" + private + "\n" + publicName + "=" + public + "\n", false},
		{"public only", publicName + "=" + public, true},
		{"different pair", privateName + "=" + private + "\n" + publicName + "=" + other, true},
		{"invalid private", privateName + "=broken", true},
		{"invalid public", privateName + "=" + private + "\n" + publicName + "=broken", true},
		{"wrong key type", privateName + "=" + public, true},
		{"duplicate", privateName + "=\n" + privateName + "=", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, ".env")
			if tc.initial != "" {
				if err := os.WriteFile(path, []byte(tc.initial), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(path+".example", []byte("# defaults\nPOSTGRES_PASSWORD=\nAUTH_DB_PASSWORD=\nLEDGER_DB_PASSWORD=\nREDIS_PASSWORD=\nJWT_PRIVATE_KEY_BASE64=\nJWT_PUBLIC_KEY_BASE64=\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			err := initEnv(dir)
			if (err != nil) != tc.invalid {
				t.Fatal("unexpected initialization outcome")
			}
			first, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tc.invalid {
				if string(first) != tc.initial {
					t.Fatal("overwrote invalid configuration")
				}
				if strings.Contains(err.Error(), private) || strings.Contains(err.Error(), public) {
					t.Fatal("secret in error")
				}
				return
			}
			if tc.name == "old environment" && !strings.HasPrefix(string(first), tc.initial) {
				t.Fatal("changed user settings")
			}
			if tc.name == "placeholders" && !bytes.Contains(first, []byte("# preserved")) {
				t.Fatal("removed comment")
			}
			if tc.name == "clean" && bytes.Contains(first, []byte("_PASSWORD=\n")) {
				t.Fatal("unset password")
			}
			if tc.name == "private only" && !bytes.Contains(first, []byte(public)) {
				t.Fatal("incorrect derived public key")
			}
			if err := initEnv(dir); err != nil {
				t.Fatal(err)
			}
			second, readErr := os.ReadFile(path)
			if readErr != nil || !bytes.Equal(first, second) {
				t.Fatal("environment changed on second invocation")
			}
		})
	}
}
