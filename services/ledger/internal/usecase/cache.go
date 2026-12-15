package usecase

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
)

type VersionReader interface {
	Get(context.Context, uuid.UUID) (int64, error)
}

type ReportKey struct {
	Owner    uuid.UUID
	Version  int64
	From, To time.Time
}

type SummaryCache interface {
	Load(context.Context, ReportKey) (Summary, error)
	Store(context.Context, ReportKey, Summary) error
}

var (
	ErrCacheMiss    = errors.New("summary not cached")
	ErrCacheInvalid = errors.New("invalid cached summary")
	ErrCacheSize    = errors.New("summary exceeds cache limit")
)

const cacheTimeout = 150 * time.Millisecond

// A nil cache disables both the lookup and the preliminary version read.
func NewReportService(reader SummaryReader, versions VersionReader, cache SummaryCache, log *slog.Logger) *Reports {
	return &Reports{reader: reader, versions: versions, cache: cache, log: log}
}

func (r *Reports) GetSummary(ctx context.Context, user uuid.UUID, from, to time.Time) (Summary, error) {
	if user == uuid.Nil || from.Year() < 1 || to.Year() > 9999 || from.After(to) {
		return Summary{}, domain.ErrInvalidDate
	}
	start := time.Now()
	status, reason, store := "BYPASS", "disabled", "skipped"
	aggregated := false
	if r.log != nil {
		defer func() {
			r.log.InfoContext(ctx, "report cache", "request_id", rpcmeta.RequestID(ctx), "cache_status", status,
				"cache_reason", reason, "cache_store", store, "aggregate_sql", aggregated, "duration_ms", time.Since(start).Milliseconds())
		}()
	}
	if err := ctx.Err(); err != nil {
		reason = "canceled"
		return Summary{}, err
	}
	if r.cache != nil {
		version, err := r.versions.Get(ctx, user)
		if err != nil {
			reason = "version_error"
			return Summary{}, err
		}
		if err = ctx.Err(); err != nil {
			reason = "canceled"
			return Summary{}, err
		}
		lookup, cancel := context.WithTimeout(ctx, cacheTimeout)
		cached, err := r.cache.Load(lookup, ReportKey{user, version, from, to})
		cancel()
		if ctx.Err() != nil {
			reason = "canceled"
			return Summary{}, ctx.Err()
		}
		status, reason = lookupStatus(err)
		if err == nil {
			return cached, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return Summary{}, err
	}
	aggregated = true
	summary, err := r.calculate(ctx, user, from, to)
	if err != nil {
		return Summary{}, err
	}
	if err = ctx.Err(); err != nil {
		return Summary{}, err
	}
	if status == "MISS" {
		// A commit can race either network call. Only publish under the version
		// read alongside the aggregates, never under an earlier or later version.
		key := ReportKey{user, summary.Version, from, to}
		save, cancel := context.WithTimeout(ctx, cacheTimeout)
		err = r.cache.Store(save, key, summary)
		cancel()
		store = storeStatus(err)
		if ctx.Err() != nil {
			return Summary{}, ctx.Err()
		}
	}
	return summary, nil
}

func lookupStatus(err error) (string, string) {
	switch {
	case err == nil:
		return "HIT", "found"
	case errors.Is(err, ErrCacheMiss):
		return "MISS", "absent"
	case errors.Is(err, ErrCacheInvalid):
		return "MISS", "invalid"
	case errors.Is(err, ErrCacheSize):
		return "MISS", "oversized_value"
	default:
		return "BYPASS", "unavailable"
	}
}
func storeStatus(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, ErrCacheSize):
		return "too_large"
	default:
		return "error"
	}
}
