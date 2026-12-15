// Package rediscache stores versioned Ledger summaries and budget lists.
package rediscache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

type Cache struct {
	client         *redis.Client
	namespace      string
	ttl, budgetTTL time.Duration
	limit          int
}

// Infrastructure messages may include addresses or commands. The use case
// publishes a fixed, request-scoped outcome instead.
type quietLogger struct{}

func (quietLogger) Printf(context.Context, string, ...any) {}

var silenceRedis = sync.OnceFunc(func() { redis.SetLogger(quietLogger{}) })

func New(c Config) *Cache {
	silenceRedis()
	client := redis.NewClient(&redis.Options{
		Addr: c.Addr, Password: c.Password, DB: c.DB, Protocol: 2,
		MaxRetries: -1, DialerRetries: 1, ContextTimeoutEnabled: true,
		DialTimeout: 60 * time.Millisecond, ReadTimeout: 75 * time.Millisecond,
		WriteTimeout: 75 * time.Millisecond, PoolTimeout: 30 * time.Millisecond,
	})
	return &Cache{client: client, namespace: c.Namespace, ttl: c.TTL, budgetTTL: c.BudgetTTL, limit: c.MaxBytes}
}

// Probe is for startup observability only. Redis does not gate readiness.
func (c *Cache) Probe(ctx context.Context, log *slog.Logger) {
	check, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	pong, err := c.client.Ping(check).Result()
	if err != nil || pong != "PONG" {
		log.WarnContext(ctx, "Redis unavailable", "event", "redis_connection", "status", "unavailable")
		return
	}
	log.InfoContext(ctx, "Redis connected", "event", "redis_connection", "status", "connected")
}

func (c *Cache) Close() error { return c.client.Close() }

func (c *Cache) key(k usecase.ReportKey) string {
	return fmt.Sprintf("%s:summary:v%d:%s:%d:%s:%s", c.namespace, schema, k.Owner, k.Version, k.From.Format(time.DateOnly), k.To.Format(time.DateOnly))
}

func (c *Cache) Load(ctx context.Context, k usecase.ReportKey) (usecase.Summary, error) {
	data, err := c.client.Get(ctx, c.key(k)).Bytes()
	if errors.Is(err, redis.Nil) {
		return usecase.Summary{}, usecase.ErrCacheMiss
	}
	if err != nil {
		return usecase.Summary{}, err
	}
	return decode(k, data, c.limit)
}

func (c *Cache) Store(ctx context.Context, k usecase.ReportKey, s usecase.Summary) error {
	if c.ttl < time.Millisecond {
		return errors.New("invalid cache TTL")
	}
	data, err := encode(k, s, c.limit)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return c.client.Set(ctx, c.key(k), data, c.ttl).Err()
}
