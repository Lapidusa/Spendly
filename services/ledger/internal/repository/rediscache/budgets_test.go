package rediscache

import (
	"errors"
	"math"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

func TestBudgetConfig(t *testing.T) {
	for _, key := range []string{"REDIS_PASSWORD", "REDIS_ADDR", "REDIS_DB", "REPORT_CACHE_ENABLED", "BUDGET_CACHE_ENABLED", "REPORT_CACHE_TTL", "BUDGET_CACHE_TTL", "REPORT_CACHE_NAMESPACE", "REPORT_CACHE_MAX_BYTES"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := LoadConfig()
	if err != nil || cfg.Password != "" || cfg.Addr != "localhost:6379" || cfg.DB != 0 || !cfg.Enabled || !cfg.BudgetEnabled || cfg.BudgetTTL != 20*time.Second || cfg.TTL != 5*time.Minute {
		t.Fatal("client defaults")
	}
	for _, tc := range []struct {
		report, budget string
		r, b           bool
	}{
		{"true", "", true, true}, {"false", "", false, false}, {"true", "true", true, true}, {"true", "false", true, false}, {"false", "true", false, true}, {"false", "false", false, false},
	} {
		t.Run(tc.report+"_"+tc.budget, func(t *testing.T) {
			t.Setenv("REDIS_PASSWORD", "")
			t.Setenv("REPORT_CACHE_ENABLED", tc.report)
			if tc.budget != "" {
				t.Setenv("BUDGET_CACHE_ENABLED", tc.budget)
			}
			if !tc.r {
				t.Setenv("REPORT_CACHE_TTL", "bad")
			} else {
				t.Setenv("REPORT_CACHE_TTL", "30s")
			}
			if !tc.b {
				t.Setenv("BUDGET_CACHE_TTL", "bad")
			}
			cfg, err := LoadConfig()
			if err != nil || cfg.Enabled != tc.r || cfg.BudgetEnabled != tc.b || tc.r && cfg.TTL != 30*time.Second {
				t.Fatal("flags or TTL")
			}
			if tc.r || tc.b {
				c := New(cfg)
				defer c.Close()
				opt := c.client.Options()
				if opt.DialTimeout != 60*time.Millisecond || opt.ReadTimeout != 75*time.Millisecond || opt.WriteTimeout != 75*time.Millisecond || opt.PoolTimeout != 30*time.Millisecond || !opt.ContextTimeoutEnabled || c.limit != maxBytes || c.namespace != "spendly" {
					t.Fatal("shared settings")
				}
			}
			for k, v := range map[string]string{"REDIS_ADDR": "missing", "REDIS_DB": "-1", "REPORT_CACHE_NAMESPACE": "bad:scope", "REPORT_CACHE_MAX_BYTES": "0"} {
				t.Run(k, func(t *testing.T) {
					t.Setenv(k, v)
					if _, err := LoadConfig(); (err != nil) != (tc.r || tc.b) {
						t.Fatal("incorrect validation of shared config")
					}
				})
			}
		})
	}
	for _, v := range []string{"", "10", "0s", "-10s", "9999ms", "30.001s", "31s", "invalid", "10s", "30s", "10500ms"} {
		t.Run("ttl_"+v, func(t *testing.T) {
			t.Setenv("BUDGET_CACHE_TTL", v)
			cfg, err := LoadConfig()
			ok := v == "10s" || v == "30s" || v == "10500ms"
			d, _ := time.ParseDuration(v)
			if (err == nil) != ok || ok && cfg.BudgetTTL != d {
				t.Fatal("TTL boundary", v)
			}
		})
	}
	t.Setenv("BUDGET_CACHE_ENABLED", "maybe")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("invalid flag")
	}
}

func budgetSample(n int) (usecase.BudgetKey, usecase.BudgetPage) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	k := usecase.BudgetKey{Owner: uuid.New(), Month: now, Version: math.MaxInt64, Paged: true}
	p := usecase.BudgetPage{Items: make([]usecase.Budget, n)}
	for i := range p.Items {
		id := uuid.UUID{1, byte(i >> 8), byte(i)}
		p.Items[i] = usecase.Budget{Budget: domain.Budget{ID: uuid.New(), UserID: k.Owner, CategoryID: id, Month: now, LimitMinor: math.MaxInt64, CreatedAt: now.Add(123456789), UpdatedAt: now.Add(123456790)}, CategoryName: "Чай"}
	}
	if n == usecase.BudgetPageSize {
		next := k.Continuation(p.Items[n-1].CategoryID)
		p.Next = &next
	}
	return k, p
}

func TestBudgetKeyValue(t *testing.T) {
	c := Cache{namespace: "test", limit: maxBytes}
	k, _ := budgetSample(0)
	after := uuid.New()
	for _, tc := range []struct {
		paged bool
		after uuid.UUID
		mode  string
	}{
		{false, uuid.Nil, "all"}, {true, uuid.Nil, "first"}, {true, after, "after:" + after.String()},
	} {
		k.Paged, k.After = tc.paged, tc.after
		if c.budgetKey(k) != "test:budgets:all:v1:"+k.Owner.String()+":2026-12:9223372036854775807:"+tc.mode {
			t.Fatal("key format")
		}
	}
	for _, n := range []int{0, 1, 1000, 1100} {
		k, p := budgetSample(n)
		if n > 1000 {
			k.Paged = false
		}
		data, err := c.encodeBudgets(k, p)
		if err != nil {
			t.Fatal(n, err)
		}
		got, err := c.decodeBudgets(k, data)
		if err != nil || !reflect.DeepEqual(got, p) {
			t.Fatal("page round trip", n)
		}
		small := Cache{namespace: "test", limit: len(data) - 1}
		if _, err = small.encodeBudgets(k, p); !errors.Is(err, usecase.ErrCacheSize) {
			t.Fatal("encode cap")
		}
		if _, err = small.decodeBudgets(k, data); !errors.Is(err, usecase.ErrCacheSize) {
			t.Fatal("read cap")
		}
		data[len(data)-1] ^= 1
		if _, err = c.decodeBudgets(k, data); !errors.Is(err, usecase.ErrCacheInvalid) {
			t.Fatal("tampering")
		}
	}
	k, p := budgetSample(1000)
	wrong := k.Continuation(p.Items[0].CategoryID)
	p.Next = &wrong
	if _, err := c.encodeBudgets(k, p); err != usecase.ErrCacheInvalid {
		t.Fatal("invalid last position")
	}
}

func TestBudgetInvalidValue(t *testing.T) {
	c := Cache{namespace: "test", limit: maxBytes}
	for name, edit := range map[string]func(*budgetValue){
		"schema":       func(v *budgetValue) { v.Schema++ },
		"namespace":    func(v *budgetValue) { v.Namespace += "x" },
		"owner":        func(v *budgetValue) { v.Key.Owner = uuid.New() },
		"version":      func(v *budgetValue) { v.Key.Version-- },
		"mode":         func(v *budgetValue) { v.Key.Paged = false },
		"after":        func(v *budgetValue) { v.Key.After = uuid.New() },
		"nil":          func(v *budgetValue) { v.Page.Items = nil },
		"scope":        func(v *budgetValue) { v.Page.Items[0].UserID = uuid.New() },
		"month":        func(v *budgetValue) { v.Page.Items[0].Month = v.Key.Month.AddDate(0, 1, 0) },
		"zero":         func(v *budgetValue) { v.Page.Items[0].ID = uuid.Nil },
		"duplicate":    func(v *budgetValue) { v.Page.Items[1].ID = v.Page.Items[0].ID },
		"category":     func(v *budgetValue) { v.Page.Items[0].CategoryID = v.Page.Items[1].CategoryID },
		"order":        func(v *budgetValue) { v.Page.Items[0], v.Page.Items[1] = v.Page.Items[1], v.Page.Items[0] },
		"limit":        func(v *budgetValue) { v.Page.Items[1].LimitMinor = -1 },
		"name":         func(v *budgetValue) { v.Page.Items[0].CategoryName = "  bad" },
		"timestamp":    func(v *budgetValue) { v.Page.Items[1].UpdatedAt = time.Time{} },
		"continuation": func(v *budgetValue) { v.Page.Next = new(string) },
	} {
		t.Run(name, func(t *testing.T) {
			k, p := budgetSample(2)
			v := budgetValue{budgetSchema, c.namespace, k, p}
			edit(&v)
			raw, err := marshalChecked(v, maxBytes)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = c.decodeBudgets(k, raw); err != usecase.ErrCacheInvalid {
				t.Fatal("invalid envelope")
			}
		})
	}
}
