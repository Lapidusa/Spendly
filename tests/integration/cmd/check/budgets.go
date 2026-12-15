package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
)

func checkBudgetEvents(evidence, a, b string) error {
	pending := make(map[string]string)
	for status, steps := range map[string]string{
		"MISS":   "warm restored empty created raised expense january other otherRaised csv expired large largeNew all first oversize oversizeAgain",
		"HIT":    "hot restoredHit beforedb emptyHit createdHit same raisedHit replay reject januaryHit otherHit isolated csvHit refill largeHit allHit firstHit",
		"BYPASS": "cold offline updated",
	} {
		for _, name := range strings.Fields(steps) {
			pending[name] = status
		}
	}

	calls := [2]map[string]string{ledgerCalls(a), ledgerCalls(b)}
	var pages [2]map[string][]cacheLine
	for i, logs := range []string{a, b} {
		pages[i] = make(map[string][]cacheLine)
		var states []string
		for line := range strings.SplitSeq(logs, "\n") {
			_, line, _ = strings.Cut(line, "|")
			var e cacheLine
			if json.Unmarshal([]byte(line), &e) != nil || e.Service != "ledger" {
				continue
			}
			if e.Message == "budget cache" {
				if _, ok := rpcmeta.ParseID(e.ID); !ok || e.Budgets == nil || e.Millis == nil || *e.Millis < 0 || e.Reason == "" || e.Store == "" {
					return errors.New("incomplete budget log")
				}
				pages[i][e.ID] = append(pages[i][e.ID], e)
			}
			var connection struct{ Event, Status string }
			if json.Unmarshal([]byte(line), &connection) == nil && connection.Event == "redis_connection" {
				states = append(states, connection.Status)
				fmt.Printf("Redis ledger%d event=redis_connection status=%s\n", i+1, connection.Status)
			}
		}
		// Both start offline. Only the first Ledger is restarted with Redis available.
		want := "unavailable"
		if i == 0 {
			want += ",connected"
		}
		if strings.Join(states, ",") != want {
			return errors.New("unexpected startup PING events")
		}
	}
	seen := make(map[string]bool)
	for row := range strings.SplitSeq(strings.TrimSpace(evidence), "\n") {
		f := strings.Fields(row)
		if len(f) != 3 {
			return errors.New("budget evidence shape")
		}
		step, host, id := f[0], f[1], f[2]
		want := pending[step]
		if want == "" || seen[id] {
			return errors.New("unknown or duplicate budget evidence")
		}
		delete(pending, step)
		seen[id] = true
		i := 0
		if host == "gateway2" {
			i = 1
		} else if host != "gateway" {
			return errors.New("unknown budget gateway")
		}
		count := 1
		if strings.HasPrefix(step, "large") {
			count = 4
		}
		if calls[i][id] != pb.LedgerService_ListBudgets_FullMethodName || calls[1-i][id] != "" || len(pages[i][id]) != count || len(pages[1-i][id]) != 0 {
			return fmt.Errorf("budget page dispatch mismatch %s", step)
		}
		reason, store := "absent", "ok"
		if want == "HIT" {
			reason, store = "found", "skipped"
		} else if want == "BYPASS" {
			reason, store = "unavailable", "skipped"
		}
		if strings.HasPrefix(step, "oversize") {
			store = "too_large"
		}
		for _, e := range pages[i][id] {
			if e.Status != want || e.Reason != reason || e.Store != store || *e.Budgets != (want != "HIT") {
				return fmt.Errorf("budget %s got %s %s %s", step, e.Status, e.Reason, e.Store)
			}
			fmt.Printf("Verified budget %s ledger%d request_id=%.8s cache_status=%s cache_reason=%s cache_store=%s budget_sql=%t duration_ms=%d\n", step, i+1, id, e.Status, e.Reason, e.Store, *e.Budgets, *e.Millis)
		}
	}
	if len(pending) != 0 {
		return errors.New("missing budget scenarios")
	}
	return nil
}
