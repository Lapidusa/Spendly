package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
)

type cacheLine struct {
	Service string `json:"service"`
	Message string `json:"msg"`
	ID      string `json:"request_id"`
	Status  string `json:"cache_status"`
	Reason  string `json:"cache_reason"`
	Store   string `json:"cache_store"`
	Budgets *bool  `json:"budget_sql"`
	SQL     *bool  `json:"aggregate_sql"`
	Millis  *int64 `json:"duration_ms"`
}

func cacheLines(logs string) (map[string]cacheLine, error) {
	out := make(map[string]cacheLine)
	for line := range strings.SplitSeq(logs, "\n") {
		_, line, _ = strings.Cut(line, "|")
		var event cacheLine
		if json.Unmarshal([]byte(line), &event) != nil || event.Service != "ledger" || event.Message != "report cache" {
			continue
		}
		if _, ok := rpcmeta.ParseID(event.ID); !ok || event.SQL == nil || event.Millis == nil || *event.Millis < 0 || out[event.ID].ID != "" {
			return nil, errors.New("incomplete or repeated cache event")
		}
		out[event.ID] = event
	}
	return out, nil
}

func checkCache(evidence, a, b string) error {
	pending := make(map[string]string)
	for status, steps := range map[string]string{
		"BYPASS": "cold offline updated",
		"MISS":   "warm restored first raise expense january other other2 income outside large budgetSummary csvBefore csvAfter",
		"HIT":    "hot restored2 beforedb afterdb repeat same raised replay conflict reject january2 return isolated income2 outside2 budgetSummaryHit csvBeforeHit csvAfterHit csvReplay",
	} {
		for _, step := range strings.Fields(steps) {
			pending[step] = status
		}
	}
	calls := [2]map[string]string{ledgerCalls(a), ledgerCalls(b)}
	var events [2]map[string]cacheLine
	for i, logs := range []string{a, b} {
		m, err := cacheLines(logs)
		if err != nil {
			return err
		}
		events[i] = m
	}
	seen := make(map[string]bool)
	for row := range strings.SplitSeq(strings.TrimSpace(evidence), "\n") {
		fields := strings.Fields(row)
		if len(fields) != 3 {
			return errors.New("incomplete cache evidence")
		}
		step, host, id := fields[0], fields[1], fields[2]
		want, ok := pending[step]
		if !ok || seen[id] {
			return errors.New("unexpected or repeated cache request")
		}
		delete(pending, step)
		seen[id] = true
		i := 0
		if host == "gateway2" {
			i = 1
		} else if host != "gateway" {
			return errors.New("unknown gateway")
		}
		if (step == "first" && i != 0) || (step == "repeat" && i != 1) || (step == "raise" && i != 1) || (step == "raised" && i != 0) {
			return errors.New("control requests must cross processes")
		}
		e := events[i][id]
		if e.ID == "" || events[1-i][id].ID != "" || calls[i][id] != pb.LedgerService_GetSummary_FullMethodName || calls[1-i][id] != "" {
			return fmt.Errorf("missing or misdirected cache event for %s", step)
		}
		reason, store := "found", "skipped"
		if want == "BYPASS" {
			reason = "unavailable"
		}
		if want == "MISS" {
			reason, store = "absent", "ok"
		}
		if step == "large" {
			store = "too_large"
		}
		if e.Status != want || e.Reason != reason || e.Store != store || *e.SQL != (want != "HIT") {
			return fmt.Errorf("unexpected cache result for %s: %s %s %s", step, e.Status, e.Reason, e.Store)
		}
		fmt.Printf("Verified cache %s ledger%d request_id=%.8s cache_status=%s cache_store=%s aggregate_sql=%t duration_ms=%d\n", step, i+1, id, e.Status, e.Store, *e.SQL, *e.Millis)
	}
	if len(pending) != 0 {
		return errors.New("missing cache scenarios")
	}
	return nil
}
