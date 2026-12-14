package rediscache

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

func TestLoadConfig(t *testing.T) {
	t.Setenv("REDIS_PASSWORD", "test")
	t.Setenv("REPORT_CACHE_ENABLED", "true")
	cfg, err := LoadConfig()
	if err != nil || cfg.TTL != 5*time.Minute || cfg.MaxBytes != maxBytes || !cfg.Enabled {
		t.Fatal("defaults")
	}
	for key, v := range map[string]string{"REDIS_PASSWORD": "", "REDIS_DB": "-1", "REDIS_ADDR": "missing-port", "REPORT_CACHE_ENABLED": "maybe", "REPORT_CACHE_TTL": "0s", "REPORT_CACHE_MAX_BYTES": "524289", "REPORT_CACHE_NAMESPACE": "a:b"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, v)
			if _, err := LoadConfig(); err == nil {
				t.Fatal("accepted invalid option")
			}
		})
	}
	t.Setenv("REPORT_CACHE_TTL", "-1s")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("negative TTL")
	}
	t.Setenv("REPORT_CACHE_ENABLED", "false")
	t.Setenv("REDIS_PASSWORD", "")
	if cfg, err := LoadConfig(); err != nil || cfg.Enabled {
		t.Fatal("disabled cache requires Redis")
	}
}

type source struct {
	snap            usecase.ReportSnapshot
	versions, reads int
}

func (s *source) Get(context.Context, uuid.UUID) (int64, error) {
	s.versions++
	return s.snap.Version, nil
}
func (s *source) ReadSummary(context.Context, uuid.UUID, time.Time, time.Time) (usecase.ReportSnapshot, error) {
	s.reads++
	return s.snap, nil
}

func TestKeyAndValue(t *testing.T) {
	c := Cache{namespace: "test"}
	k := usecase.ReportKey{Owner: uuid.New(), Version: math.MaxInt64, To: time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)}
	if c.key(k) != "test:summary:v1:"+k.Owner.String()+":9223372036854775807:0001-01-01:9999-12-31" {
		t.Fatal("key format")
	}
	for _, p := range [][]domain.ReportPair{
		nil,
		{{CategoryID: uuid.New(), Name: "Бюджет", Limit: 10}},
		{{CategoryID: uuid.New(), Name: "Книги", Spent: math.MaxInt64}},
		{{CategoryID: uuid.New(), Name: "Книги", Spent: math.MaxInt64, Limit: math.MaxInt64}},
		{{CategoryID: uuid.New(), Name: "Доход", Income: math.MaxInt64}},
		{{CategoryID: uuid.New(), Name: "B", Spent: 1}, {CategoryID: uuid.New(), Name: "A", Spent: 2}},
	} {
		r := &source{snap: usecase.ReportSnapshot{Version: k.Version, Pairs: p}}
		s, err := usecase.NewReports(r).GetSummary(t.Context(), k.Owner, k.From, k.To)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := encode(k, s, maxBytes)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decode(k, raw, maxBytes)
		if err != nil || !reflect.DeepEqual(got, s) {
			t.Fatal("cache round trip", err)
		}
		if _, err := encode(k, s, len(raw)-1); !errors.Is(err, usecase.ErrCacheSize) {
			t.Fatal("encoded limit")
		}
		if _, err := decode(k, raw, len(raw)-1); !errors.Is(err, usecase.ErrCacheSize) {
			t.Fatal("decoded limit")
		}
		raw[len(raw)-1] ^= 1
		if _, err := decode(k, raw, maxBytes); !errors.Is(err, usecase.ErrCacheInvalid) {
			t.Fatal("checksum")
		}
	}
}

func TestBadValue(t *testing.T) {
	k := usecase.ReportKey{Owner: uuid.New()}
	s := usecase.Summary{Months: []usecase.MonthSummary{}, Categories: []usecase.CategorySummary{}}
	for _, edit := range []func(*value){
		func(v *value) { v.Schema++ }, func(v *value) { v.Owner = uuid.New() }, func(v *value) { v.Summary.Version++ },
		func(v *value) { v.Summary.To = time.Now() }, func(v *value) { v.Summary.From = time.Now() },
		func(v *value) { v.Summary.Months = nil }, func(v *value) { v.Summary.Categories = nil },
		func(v *value) { v.Summary.Spent = -1 }, func(v *value) { v.Summary.Balance = 9 },
	} {
		v := value{schema, k.Owner, s}
		edit(&v)
		b, _ := json.Marshal(v)
		sum := sha256.Sum256(b)
		if _, err := decode(k, append(sum[:], b...), maxBytes); !errors.Is(err, usecase.ErrCacheInvalid) {
			t.Fatal("invalid binding or shape")
		}
	}
	for _, raw := range []string{"", "null", "{}", "garbage"} {
		sum := sha256.Sum256([]byte(raw))
		if _, err := decode(k, append(sum[:], raw...), maxBytes); !errors.Is(err, usecase.ErrCacheInvalid) {
			t.Fatal("invalid document")
		}
	}
}
