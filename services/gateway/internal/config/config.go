package config

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/Lapidusa/Spendly/internal/settings"
)

type Config struct {
	CSVMaxBytes int
	settings.Runtime
	AuthAddr, LedgerAddr                                      string
	RequestTimeout, StreamTimeout                             time.Duration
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
	auth, e1 := address("AUTH_GRPC_ADDR", "auth:50051")
	ledger, e2 := address("LEDGER_GRPC_ADDR", "ledger:50052")
	unary, e3 := settings.Duration("GRPC_REQUEST_TIMEOUT", 3*time.Second)
	stream, e4 := settings.Duration("GRPC_STREAM_TIMEOUT", 2*time.Minute)
	size, e5 := settings.CSVBytes()
	return Config{CSVMaxBytes: size, AuthAddr: auth, LedgerAddr: ledger, RequestTimeout: unary, StreamTimeout: stream, Runtime: runtime, Port: port, ReadTimeout: read, ReadHeaderTimeout: header, WriteTimeout: write, IdleTimeout: idle},
		errors.Join(runtimeErr, portErr, readErr, headerErr, writeErr, idleErr, e1, e2, e3, e4, e5)
}
func address(key, fallback string) (string, error) {
	value := settings.String(key, fallback)
	host, port, err := net.SplitHostPort(value)
	n, e := strconv.Atoi(port)
	if err != nil || host == "" || e != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("%s must be a host:port address", key)
	}
	return value, nil
}
