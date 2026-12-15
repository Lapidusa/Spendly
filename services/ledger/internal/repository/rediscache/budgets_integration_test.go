//go:build integration

package rediscache

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/repository/postgres"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

func TestBudgetRedis(t *testing.T) {
	cfg, err := LoadConfig()
	if err != nil || cfg.Namespace != "spendly-test" || cfg.Password == "" || cfg.Addr != "redis:6379" {
		t.Fatal("requires integration runner")
	}
	ctx := testdb.Context(t)
	pool := testdb.Pool(t, "ledger", false)
	c := New(cfg)
	defer c.Close()
	probe := func(c *Cache, status string) {
		var log bytes.Buffer
		c.Probe(ctx, slog.New(slog.NewJSONHandler(&log, nil)))
		if !strings.Contains(log.String(), `"status":"`+status+`"`) || strings.Contains(log.String(), cfg.Password) || strings.Contains(log.String(), cfg.Addr) {
			t.Fatal("unsafe or inaccurate probe")
		}
	}
	probe(c, "connected")
	if pong, err := c.client.Ping(ctx).Result(); err != nil || pong != "PONG" {
		t.Fatal("authenticated PING")
	}
	noAuth := cfg
	noAuth.Password = ""
	bad := New(noAuth)
	defer bad.Close()
	if err := bad.client.Ping(ctx).Err(); err == nil || !strings.Contains(err.Error(), "NOAUTH") {
		t.Fatal("protected Redis accepted anonymous PING")
	}
	probe(bad, "unavailable")
	t.Setenv("REDIS_ADDR", "redis-plain:6379")
	t.Setenv("REDIS_PASSWORD", "")
	plainCfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	plain := New(plainCfg)
	defer plain.Close()
	probe(plain, "connected")
	k := usecase.BudgetKey{Owner: uuid.New(), Month: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Version: 1, Paged: true}
	var logs bytes.Buffer
	makeLedger := func(cache *Cache) *usecase.Ledger {
		return usecase.NewWithBudgetCache(postgres.NewUnitOfWork(pool), postgres.BudgetSnapshot{Pool: pool}, postgres.NewVersions(pool), cache, slog.New(slog.NewJSONHandler(&logs, nil)))
	}
	ledger := makeLedger(c)
	saved, created, err := ledger.UpsertBudget(ctx, k.Owner, "Books", k.Month, 12345)
	if err != nil || !created {
		t.Fatal("create budget")
	}
	read := func(l *usecase.Ledger, status, reason, store string) {
		t.Helper()
		logs.Reset()
		rows, next, err := l.ListBudgets(ctx, k.Owner, k.Month, new(string))
		if err != nil || next != nil || len(rows) != 1 || rows[0].ID != saved.ID || rows[0].LimitMinor != 12345 || !rows[0].CreatedAt.Equal(saved.CreatedAt) {
			t.Fatal("bad cache read")
		}
		for field, v := range map[string]string{"cache_status": status, "cache_store": store, "cache_reason": reason} {
			if !strings.Contains(logs.String(), `"`+field+`":"`+v+`"`) {
				t.Fatal("cache event", logs.String())
			}
		}
	}
	read(makeLedger(plain), "MISS", "absent", "error")
	read(ledger, "MISS", "absent", "ok")
	read(ledger, "HIT", "found", "skipped")
	key := c.budgetKey(k)
	other := k
	other.Owner = uuid.New()
	foreign, err := c.encodeBudgets(other, usecase.BudgetPage{Items: []usecase.Budget{}})
	if err != nil {
		t.Fatal(err)
	}
	for i, data := range [][]byte{[]byte("corrupt"), foreign, make([]byte, c.limit+1)} {
		if c.client.Set(ctx, key, data, time.Second).Err() != nil {
			t.Fatal("fixture SET")
		}
		reason := "invalid"
		if i == 2 {
			reason = "oversized_value"
		}
		read(ledger, "MISS", reason, "ok")
		read(ledger, "HIT", "found", "skipped")
	}
	c.limit = 1
	read(ledger, "MISS", "oversized_value", "too_large")
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err = plain.StoreBudgets(canceled, k, usecase.BudgetPage{Items: []usecase.Budget{}}); err != context.Canceled {
		t.Fatal("canceled SET")
	}
	t.Log("Redis NOAUTH and PONG, isolated passwordless PONG, failed SET retained SQL, foreign/corrupt/oversized entries repaired")
}
