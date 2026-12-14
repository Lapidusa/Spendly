// Command initenv updates the local Compose environment without printing secrets.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lapidusa/Spendly/internal/keypair"
)

const privateName = "JWT_PRIVATE_KEY_BASE64"
const publicName = "JWT_PUBLIC_KEY_BASE64"

func main() {
	if err := initEnv("."); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Local environment ready. RSA key pair verified.")
}

func initEnv(root string) error {
	path := filepath.Join(root, ".env")
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.New("cannot lock .env for initialization")
	}
	defer os.Remove(lock.Name())
	lock.Close()
	data, err := os.ReadFile(path)
	fresh := errors.Is(err, os.ErrNotExist)
	if fresh {
		data, err = os.ReadFile(path + ".example")
	}
	if err != nil {
		return err
	}
	original := string(data)
	if fresh {
		for _, name := range []string{"POSTGRES_PASSWORD", "AUTH_DB_PASSWORD", "LEDGER_DB_PASSWORD", "REDIS_PASSWORD"} {
			var secret [32]byte
			rand.Read(secret[:])
			original = strings.Replace(original, "\n"+name+"=", "\n"+name+"="+hex.EncodeToString(secret[:]), 1)
		}
	}
	updated, err := completeEnv(original)
	if err != nil {
		return err
	}
	if !fresh && updated == original {
		return nil
	}
	tmp, err := os.CreateTemp(root, ".env.tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(updated)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func completeEnv(src string) (string, error) {
	newline := "\n"
	if strings.Contains(src, "\r\n") {
		newline = "\r\n"
	}
	lines := strings.Split(src, "\n")
	values := make(map[string]string)
	indices := make(map[string]int)
	for i, line := range lines {
		name, raw, ok := strings.Cut(strings.TrimPrefix(line, "\uFEFF"), "=")
		name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "export "))
		if name != privateName && name != publicName {
			continue
		}
		if !ok {
			return "", fmt.Errorf("malformed %s configuration", name)
		}
		if _, found := indices[name]; found {
			return "", fmt.Errorf("duplicate %s", name)
		}
		value, _, _ := strings.Cut(raw, "#")
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[0] == value[len(value)-1] {
			value = value[1 : len(value)-1]
		}
		values[name] = value
		indices[name] = i
	}
	private, public, err := keypair.Complete(values[privateName], values[publicName])
	if err != nil {
		return "", err
	}
	var extra string
	for _, item := range []struct{ name, value string }{{privateName, private}, {publicName, public}} {
		if values[item.name] != "" {
			continue
		}
		i, found := indices[item.name]
		if !found {
			extra += item.name + "=" + item.value + newline
			continue
		}
		prefix, raw, _ := strings.Cut(lines[i], "=")
		comment := ""
		if _, text, ok := strings.Cut(raw, "#"); ok {
			comment = " #" + strings.TrimSuffix(text, "\r")
		}
		lines[i] = prefix + "=" + item.value + comment
		if strings.HasSuffix(raw, "\r") {
			lines[i] += "\r"
		}
	}
	result := strings.Join(lines, "\n")
	if extra != "" && result != "" && !strings.HasSuffix(result, "\n") {
		result += newline
	}
	return result + extra, nil
}
