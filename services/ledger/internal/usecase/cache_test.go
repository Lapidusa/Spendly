package usecase

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

type cacheSource struct {
	version             int64
	preliminary, full   int
	versionErr, readErr error
}

func (s *cacheSource) Get(context.Context, uuid.UUID) (int64, error) {
	s.preliminary++
	return s.version, s.versionErr
}
func (s *cacheSource) ReadSummary(_ context.Context, _ uuid.UUID, from, _ time.Time) (ReportSnapshot, error) {
	s.full++
	return ReportSnapshot{Version: s.version, Pairs: []domain.ReportPair{{CategoryID: uuid.UUID{1}, Name: "Private", Month: from, Spent: 100 * s.version}}}, s.readErr
}

type memoryCache struct {
	values      map[ReportKey]Summary
	onLoad      func(context.Context) error
	beforeStore func(context.Context, ReportKey) error
	gets, sets  int
}

func (m *memoryCache) Load(ctx context.Context, k ReportKey) (Summary, error) {
	m.gets++
	if m.onLoad != nil {
		if err := m.onLoad(ctx); err != nil {
			return Summary{}, err
		}
	}
	s, ok := m.values[k]
	if !ok {
		return Summary{}, ErrCacheMiss
	}
	return s, nil
}
func (m *memoryCache) Store(ctx context.Context, k ReportKey, s Summary) error {
	m.sets++
	if m.beforeStore != nil {
		if err := m.beforeStore(ctx, k); err != nil {
			return err
		}
	}
	if m.values == nil {
		m.values = make(map[ReportKey]Summary)
	}
	m.values[k] = s
	return nil
}

func TestCacheReadCost(t *testing.T) {
	s, m := &cacheSource{version: 1}, &memoryCache{}
	r := NewReportService(s, s, m, nil)
	user := uuid.New()
	day := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	get := func(end time.Time) Summary {
		got, err := r.GetSummary(t.Context(), user, day, end)
		if err != nil || got.Version != s.version || got.Spent != 100*s.version {
			t.Fatal("wrong summary", err)
		}
		return got
	}
	if !reflect.DeepEqual(get(day), get(day)) || s.preliminary != 2 || s.full != 1 {
		t.Fatal("second request ran aggregate")
	}
	get(day.AddDate(0, 0, 1))
	if s.full != 2 || s.preliminary != 3 {
		t.Fatal("period not in key")
	}
	s.version++
	get(day)
	if s.preliminary != 4 || s.full != 3 || m.sets != 3 {
		t.Fatal("wrong version cost")
	}
	t.Logf("4 reads: versions=%d aggregates=%d", s.preliminary, s.full)
}

func TestSnapshotKeyAfterMiss(t *testing.T) {
	s, m := &cacheSource{version: 7}, &memoryCache{}
	r := NewReportService(s, s, m, nil)
	user := uuid.New()
	day := time.Time{}
	// The writer commits after lookup of v7 and before ReadSummary.
	m.onLoad = func(context.Context) error { s.version++; return ErrCacheMiss }
	got, err := r.GetSummary(t.Context(), user, day, day)
	key := ReportKey{user, 8, day, day}
	if err != nil || got.Spent != 800 || got.Version != 8 || len(m.values) != 1 || !reflect.DeepEqual(m.values[key], got) || s.preliminary != 1 {
		t.Fatal("wrong key or snapshot", err)
	}
}

func TestLateCacheFill(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	s, m := &cacheSource{version: 1}, &memoryCache{}
	paused, resume := make(chan struct{}), make(chan struct{})
	m.beforeStore = func(ctx context.Context, k ReportKey) error {
		if k.Version == 1 {
			close(paused)
			select {
			case <-resume:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	r := NewReportService(s, s, m, nil)
	user := uuid.New()
	day := time.Time{}
	read := func() (Summary, error) { return r.GetSummary(ctx, user, day, day) }
	done := make(chan bool, 1)
	go func() { got, err := read(); done <- err == nil && got.Version == 1 && got.Spent == 100 }()
	select {
	case <-paused:
	case <-ctx.Done():
		t.Fatal("old result did not reach SET")
	}
	s.version = 2
	fresh, err := read()
	close(resume)
	if !<-done || err != nil || fresh.Spent != 200 || fresh.Version != 2 {
		t.Fatal("snapshot mismatch")
	}
	got, err := read()
	if err != nil || !reflect.DeepEqual(got, fresh) || s.full != 2 || len(m.values) != 2 || m.values[ReportKey{user, 1, day, day}].Spent != 100 {
		t.Fatal("old fill displaced new value")
	}
}

func TestCacheFailures(t *testing.T) {
	failure := errors.New("private infrastructure error")
	for _, tc := range []struct {
		name, status, reason, store string
		full, versions, gets, sets  int
		wantErr                     error
	}{
		{"disabled", "BYPASS", "disabled", "skipped", 1, 0, 0, 0, nil},
		{"version", "BYPASS", "version_error", "skipped", 0, 1, 0, 0, failure},
		{"timeout", "BYPASS", "unavailable", "skipped", 1, 1, 1, 0, nil},
		{"corrupt", "MISS", "invalid", "ok", 1, 1, 1, 1, nil},
		{"oversized", "MISS", "oversized_value", "ok", 1, 1, 1, 1, nil},
		{"large", "MISS", "absent", "too_large", 1, 1, 1, 1, nil},
		{"store", "MISS", "absent", "error", 1, 1, 1, 1, nil},
		{"read", "MISS", "absent", "skipped", 1, 1, 1, 0, failure},
		{"cancel", "BYPASS", "canceled", "skipped", 0, 1, 1, 0, context.Canceled},
		{"cancel_store", "MISS", "absent", "error", 1, 1, 1, 1, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, m := &cacheSource{version: 2}, &memoryCache{}
			var port SummaryCache = m
			var buf bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&buf, nil))
			id, user := uuid.NewString(), uuid.New()
			ctx, cancel := context.WithCancel(rpcmeta.WithRequestID(t.Context(), id))
			defer cancel()
			switch tc.name {
			case "disabled":
				port = nil
			case "version":
				s.versionErr = failure
			case "read":
				s.readErr = failure
			case "timeout":
				m.onLoad = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
			case "cancel":
				m.onLoad = func(context.Context) error { cancel(); return failure }
			case "corrupt":
				m.onLoad = func(context.Context) error { return ErrCacheInvalid }
			case "oversized":
				m.onLoad = func(context.Context) error { return ErrCacheSize }
			case "large":
				m.beforeStore = func(context.Context, ReportKey) error { return ErrCacheSize }
			case "store", "cancel_store":
				m.beforeStore = func(context.Context, ReportKey) error {
					if tc.name == "cancel_store" {
						cancel()
					}
					return failure
				}
			}
			r := NewReportService(s, s, port, log)
			got, err := r.GetSummary(ctx, user, time.Time{}, time.Time{})
			if !errors.Is(err, tc.wantErr) || (err == nil && got.Spent != 200) || s.full != tc.full || s.preliminary != tc.versions || m.gets != tc.gets || m.sets != tc.sets {
				t.Fatal("unexpected fallback or cost", err, s.full, s.preliminary, m.gets, m.sets)
			}
			var entry map[string]json.RawMessage
			if json.Unmarshal(buf.Bytes(), &entry) != nil {
				t.Fatal("invalid log")
			}
			for k, v := range map[string]string{"cache_status": tc.status, "cache_reason": tc.reason, "cache_store": tc.store, "request_id": id} {
				if string(entry[k]) != `"`+v+`"` {
					t.Fatal("unexpected log", k)
				}
			}
			for _, secret := range []string{"Private", user.String(), failure.Error()} {
				if bytes.Contains(buf.Bytes(), []byte(secret)) {
					t.Fatal("log leak")
				}
			}
		})
	}
}

func TestInvalidSummarySkipsCache(t *testing.T) {
	s, m := &cacheSource{}, &memoryCache{}
	r := NewReportService(s, s, m, nil)
	day := time.Now()
	for _, k := range []ReportKey{{From: day, To: day}, {Owner: uuid.New(), From: day, To: time.Time{}}} {
		if _, err := r.GetSummary(t.Context(), k.Owner, k.From, k.To); !errors.Is(err, domain.ErrInvalidDate) {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.GetSummary(ctx, uuid.New(), day, day); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if s.preliminary+s.full+m.gets+m.sets != 0 {
		t.Fatal("unexpected I/O")
	}
}
