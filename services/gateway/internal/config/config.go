package config

import (
	"errors"
	"time"

	"github.com/Lapidusa/Spendly/internal/settings"
)

type Config struct {
	settings.Runtime
	Port                                                      int
	ReadTimeout, ReadHeaderTimeout, WriteTimeout, IdleTimeout time.Duration
}

func Load() (Config, error) {
	runtime, runtimeErr := settings.LoadRuntime()
	port, portErr := settings.Port("GATEWAY_HTTP_PORT", 8080)
	read, readErr := settings.Duration("GATEWAY_READ_TIMEOUT", 10*time.Second)
	header, headerErr := settings.Duration("GATEWAY_READ_HEADER_TIMEOUT", 5*time.Second)
	write, writeErr := settings.Duration("GATEWAY_WRITE_TIMEOUT", 15*time.Second)
	idle, idleErr := settings.Duration("GATEWAY_IDLE_TIMEOUT", time.Minute)
	return Config{Runtime: runtime, Port: port, ReadTimeout: read, ReadHeaderTimeout: header, WriteTimeout: write, IdleTimeout: idle},
		errors.Join(runtimeErr, portErr, readErr, headerErr, writeErr, idleErr)
}
