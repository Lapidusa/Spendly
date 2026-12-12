package logger

import (
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/Lapidusa/Spendly/internal/settings"
)

func New(out io.Writer, service, environment string) (*slog.Logger, error) {
	level := new(slog.Level)
	switch value := strings.ToUpper(settings.String("LOG_LEVEL", "INFO")); value {
	case "DEBUG", "INFO", "WARN", "ERROR":
		if err := level.UnmarshalText([]byte(value)); err != nil {
			return nil, fmt.Errorf("LOG_LEVEL: %w", err)
		}
	default:
		return nil, fmt.Errorf("LOG_LEVEL must be DEBUG, INFO, WARN or ERROR")
	}
	options := &slog.HandlerOptions{Level: *level}
	var handler slog.Handler
	switch settings.String("LOG_FORMAT", "json") {
	case "json":
		handler = slog.NewJSONHandler(out, options)
	case "text":
		handler = slog.NewTextHandler(out, options)
	default:
		return nil, fmt.Errorf("LOG_FORMAT must be json or text")
	}
	return slog.New(handler).With("service", service, "environment", environment), nil
}
