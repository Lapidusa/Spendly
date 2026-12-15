package rediscache

import (
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Lapidusa/Spendly/internal/settings"
)

const maxBytes = 512 << 10

type Config struct {
	Enabled, BudgetEnabled    bool
	Addr, Password, Namespace string
	DB, MaxBytes              int
	TTL, BudgetTTL            time.Duration
}

func LoadConfig() (Config, error) {
	var c Config
	var err error
	c.Enabled, err = strconv.ParseBool(settings.String("REPORT_CACHE_ENABLED", "true"))
	if err != nil {
		return Config{}, errors.New("invalid REPORT_CACHE_ENABLED")
	}
	c.BudgetEnabled, err = strconv.ParseBool(settings.String("BUDGET_CACHE_ENABLED", strconv.FormatBool(c.Enabled)))
	if err != nil {
		return Config{}, errors.New("invalid BUDGET_CACHE_ENABLED")
	}
	if !c.Enabled && !c.BudgetEnabled {
		return c, nil
	}
	c.Addr = settings.String("REDIS_ADDR", "localhost:6379")
	host, port, err := net.SplitHostPort(c.Addr)
	n, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || host == "" || strings.ContainsAny(host, " /@\t\r\n") || portErr != nil || n == 0 {
		return Config{}, errors.New("invalid REDIS_ADDR")
	}
	c.Password = settings.String("REDIS_PASSWORD", "")
	c.DB, err = strconv.Atoi(settings.String("REDIS_DB", "0"))
	if err != nil || c.DB < 0 {
		return Config{}, errors.New("invalid REDIS_DB")
	}
	c.Namespace = settings.String("REPORT_CACHE_NAMESPACE", "spendly")
	if !regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$").MatchString(c.Namespace) {
		return Config{}, errors.New("invalid REPORT_CACHE_NAMESPACE")
	}
	if c.BudgetEnabled {
		c.BudgetTTL, err = settings.Duration("BUDGET_CACHE_TTL", 20*time.Second)
		if err != nil || c.BudgetTTL < 10*time.Second || c.BudgetTTL > 30*time.Second {
			return Config{}, errors.New("BUDGET_CACHE_TTL must be between 10s and 30s")
		}
	}
	if c.Enabled {
		c.TTL, err = settings.Duration("REPORT_CACHE_TTL", 5*time.Minute)
		if err != nil || c.TTL < time.Millisecond {
			return Config{}, errors.New("REPORT_CACHE_TTL must be at least 1ms")
		}
	}
	c.MaxBytes, err = strconv.Atoi(settings.String("REPORT_CACHE_MAX_BYTES", strconv.Itoa(maxBytes)))
	if err != nil || c.MaxBytes < 1 || c.MaxBytes > maxBytes {
		return Config{}, errors.New("REPORT_CACHE_MAX_BYTES must be between 1 and 524288")
	}
	return c, nil
}
