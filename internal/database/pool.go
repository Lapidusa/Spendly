// Package database contains PostgreSQL infrastructure shared by the services.
package database

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Lapidusa/Spendly/internal/settings"
)

// Config reads only the credentials assigned to this process by Compose.
func Config(service string) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig("sslmode=disable")
	if err != nil {
		return nil, errors.New("invalid PostgreSQL client configuration")
	}
	c := cfg.ConnConfig
	c.Host = os.Getenv("POSTGRES_HOST")
	c.Database = os.Getenv("DB_NAME")
	c.User = os.Getenv("DB_USER")
	c.Password = os.Getenv("DB_PASSWORD")
	if strings.TrimSpace(c.Host) == "" || strings.TrimSpace(c.Database) == "" || strings.TrimSpace(c.User) == "" || c.Password == "" {
		return nil, errors.New("POSTGRES_HOST, DB_NAME, DB_USER and DB_PASSWORD are required")
	}
	port, err := settings.Port("POSTGRES_PORT", 5432)
	if err != nil {
		return nil, err
	}
	c.Port = uint16(port)
	c.RuntimeParams["timezone"] = "UTC"
	c.RuntimeParams["application_name"] = "spendly-" + service
	max, err := strconv.ParseInt(settings.String("DB_MAX_CONNS", "10"), 10, 32)
	if err != nil || max < 1 {
		return nil, errors.New("DB_MAX_CONNS must be a positive int32")
	}
	min, err := strconv.ParseInt(settings.String("DB_MIN_CONNS", "1"), 10, 32)
	if err != nil || min < 0 || min > max {
		return nil, errors.New("DB_MIN_CONNS must be between zero and DB_MAX_CONNS")
	}
	cfg.AfterConnect = func(_ context.Context, conn *pgx.Conn) error {
		conn.TypeMap().RegisterType(&pgtype.Type{Name: "timestamptz", OID: pgtype.TimestamptzOID, Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC}})
		return nil
	}
	cfg.MaxConns = int32(max)
	cfg.MinConns = int32(min)
	var lifetime, idle, health, connect error
	cfg.MaxConnLifetime, lifetime = settings.Duration("DB_MAX_CONN_LIFETIME", time.Hour)
	cfg.MaxConnIdleTime, idle = settings.Duration("DB_MAX_CONN_IDLE_TIME", 15*time.Minute)
	cfg.HealthCheckPeriod, health = settings.Duration("DB_HEALTH_CHECK_PERIOD", time.Minute)
	c.ConnectTimeout, connect = settings.Duration("DB_CONNECT_TIMEOUT", 5*time.Second)
	return cfg, errors.Join(lifetime, idle, health, connect)
}

func Open(ctx context.Context, cfg *pgxpool.Config) (*pgxpool.Pool, error) {
	startup, cancel := context.WithTimeout(ctx, cfg.ConnConfig.ConnectTimeout)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(startup, cfg)
	if err != nil {
		return nil, fmt.Errorf("open PostgreSQL pool: %w", err)
	}
	if err = pool.Ping(startup); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping PostgreSQL: %w", err)
	}
	return pool, nil
}
