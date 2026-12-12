package database

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestPoolConfig(t *testing.T) {
	for k, v := range map[string]string{"POSTGRES_HOST": "postgres", "POSTGRES_PORT": "5432", "DB_NAME": "example", "DB_USER": "runtime", "DB_PASSWORD": "a@:/?# $'%", "DB_MIN_CONNS": "2", "DB_MAX_CONNS": "3", "DB_CONNECT_TIMEOUT": "800ms", "DB_MAX_CONN_IDLE_TIME": "1m", "DB_MAX_CONN_LIFETIME": "1h", "DB_HEALTH_CHECK_PERIOD": "3s"} {
		t.Setenv(k, v)
	}
	c, err := Config("auth")
	if err != nil || c.MaxConns != 3 || c.MinConns != 2 || c.ConnConfig.Password != "a@:/?# $'%" || c.ConnConfig.ConnectTimeout != 800*time.Millisecond || c.MaxConnIdleTime != time.Minute || c.HealthCheckPeriod != 3*time.Second || c.MaxConnLifetime != time.Hour {
		t.Fatal("pool options not preserved", err)
	}
	for _, tc := range []struct{ k, v string }{{"POSTGRES_HOST", " "}, {"POSTGRES_PORT", "65536"}, {"DB_USER", ""}, {"DB_NAME", ""}, {"DB_PASSWORD", ""}, {"DB_MIN_CONNS", "4"}, {"DB_MIN_CONNS", "-1"}, {"DB_MAX_CONNS", "0"}, {"DB_MAX_CONNS", "bad"}, {"DB_MAX_CONN_IDLE_TIME", "0s"}, {"DB_MAX_CONN_LIFETIME", "-1s"}, {"DB_CONNECT_TIMEOUT", "bad"}, {"DB_HEALTH_CHECK_PERIOD", "0s"}} {
		t.Run(tc.k+tc.v, func(t *testing.T) {
			t.Setenv(tc.k, tc.v)
			if _, err := Config("auth"); err == nil {
				t.Fatal("invalid setting accepted")
			}
		})
	}
}
func TestClassify(t *testing.T) {
	for _, code := range []string{"40001", "40P01", "23505", "23503", "23514", "23502"} {
		t.Run(code, func(t *testing.T) {
			want := ErrConstraint
			if code == "40001" || code == "40P01" {
				want = ErrRetryable
			}
			e := &pgconn.PgError{Code: code}
			got := Classify(t.Context(), e)
			if !errors.Is(got, want) || !errors.Is(got, e) {
				t.Fatal("classification lost cause")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(Classify(ctx, errors.New("connection closed")), context.Canceled) {
		t.Fatal("lost cancellation")
	}
}
