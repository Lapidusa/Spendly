// Package settings reads the process environment at startup.
package settings

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

func String(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

func Port(key string, fallback int) (int, error) {
	port, err := strconv.Atoi(String(key, strconv.Itoa(fallback)))
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("%s must be a port between 1 and 65535", key)
	}
	return port, nil
}

func Duration(key string, fallback time.Duration) (time.Duration, error) {
	d, err := time.ParseDuration(String(key, fallback.String()))
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", key)
	}
	return d, nil
}

type Runtime struct {
	Environment     string
	ShutdownTimeout time.Duration
}

func LoadRuntime() (Runtime, error) {
	env := String("APP_ENV", "development")
	switch env {
	case "development", "test", "production":
	default:
		return Runtime{}, fmt.Errorf("APP_ENV must be development, test or production")
	}
	timeout, err := Duration("SHUTDOWN_TIMEOUT", 10*time.Second)
	return Runtime{Environment: env, ShutdownTimeout: timeout}, err
}
