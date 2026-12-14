//go:build integration

package rediscache

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

func TestRedisSummaryTTL(t *testing.T) {
	cfg, err := LoadConfig()
	if err != nil || cfg.Namespace != "spendly-test" {
		t.Fatal("requires integration runner")
	}
	cfg.TTL = 1500 * time.Millisecond
	c := New(cfg)
	defer c.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	k := usecase.ReportKey{Owner: uuid.New()}
	key := c.key(k)
	source := &source{}
	r := usecase.NewReportService(source, source, c, nil)
	read := func(wantReads int) {
		t.Helper()
		got, err := r.GetSummary(ctx, k.Owner, k.From, k.To)
		if err != nil || got.Version != source.snap.Version || got.Spent != 100*got.Version || source.reads != wantReads ||
			(got.Version == 0 && (got.Categories == nil || got.Months == nil || len(got.Months) != 0)) {
			t.Fatal("wrong cached value or SQL count", err, source.reads, wantReads)
		}
	}
	ttl := func(key string) time.Duration {
		d, err := c.client.PTTL(ctx, key).Result()
		if err != nil {
			t.Fatal("PTTL failed")
		}
		return d
	}
	wait := func(condition func() bool) {
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for !condition() {
			select {
			case <-ctx.Done():
				t.Fatal("TTL condition timeout")
			case <-tick.C:
			}
		}
	}
	read(1)
	first := ttl(key)
	if first <= 0 || first > cfg.TTL {
		t.Fatal("missing initial TTL")
	}
	wait(func() bool { return ttl(key) <= first-200*time.Millisecond })
	read(1)
	hit := ttl(key)
	if hit <= 0 || hit > first-200*time.Millisecond {
		t.Fatal("hit extended TTL")
	}
	wait(func() bool { return ttl(key) == -2*time.Nanosecond })
	read(2)
	refill := ttl(key)
	read(2)
	if refill <= 0 || source.versions != 4 {
		t.Fatal("failed to refill")
	}
	t.Logf("PTTL ms SET=%d HIT=%d expired=-2 refill=%d, versions=%d aggregates=%d", first.Milliseconds(), hit.Milliseconds(), refill.Milliseconds(), source.versions, source.reads)
	source.snap = usecase.ReportSnapshot{Version: 1, Pairs: []domain.ReportPair{{CategoryID: uuid.New(), Name: "Food", Spent: 100}}}
	read(3)
	k.Version = 1
	read(3)
	if ttl(key) <= 0 || ttl(c.key(k)) <= 0 {
		t.Fatal("versions not independent")
	}
	// Keep the new key warm for the corruption checks with its normal TTL.
	c.ttl = 5 * time.Minute
	for i, data := range [][]byte{[]byte("corrupt"), make([]byte, maxBytes+1)} {
		if err := c.client.Set(ctx, c.key(k), data, time.Second).Err(); err != nil {
			t.Fatal("invalid fixture")
		}
		read(4 + i)
		read(4 + i)
		if ttl(c.key(k)) < time.Minute {
			t.Fatal("bad value was not replaced with TTL")
		}
	}
	wait(func() bool { return ttl(key) == -2*time.Nanosecond })
	if ttl(c.key(k)) <= 0 {
		t.Fatal("lost new version")
	}
	valid, err := c.Load(ctx, k)
	if err != nil {
		t.Fatal("missing valid summary")
	}
	c.limit = 1
	if err := c.Store(ctx, k, valid); !errors.Is(err, usecase.ErrCacheSize) {
		t.Fatal("size cap", err)
	}
	read(6)
	read(7)
	if source.versions != 12 {
		t.Fatal("wrong version count", source.versions)
	}
}
