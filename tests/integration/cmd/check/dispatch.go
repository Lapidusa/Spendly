package main

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
)

// Independent acceptance matrix for TestFinanceRaces. Update both when
// adding a scenario. The right-hand call is always CreateTransaction.
const dispatchRepeats = 3

var dispatchCases = [...]string{"two-expenses", "replay", "key-conflict", "first-budget", "lower-budget"}

func ledgerCalls(logs string) map[string]string {
	calls := make(map[string]string)
	for line := range strings.SplitSeq(logs, "\n") {
		// Compose prefixes each JSON record with the container name and a pipe.
		if !strings.HasPrefix(strings.TrimSpace(line), "{") {
			_, line, _ = strings.Cut(line, "|")
		}
		var record struct {
			Service string `json:"service"`
			Message string `json:"msg"`
			ID      string `json:"request_id"`
			Method  string `json:"grpc_method"`
		}
		if json.Unmarshal([]byte(line), &record) == nil && record.Service == "ledger" && record.Message == "rpc" && record.Method != "" {
			calls[record.ID] = record.Method
		}
	}
	return calls
}

func checkDispatch(evidence, a, b, all string) error {
	type pair struct{ mode, repeat string }
	pending := make(map[pair]bool)
	for _, mode := range dispatchCases {
		for i := 1; i <= dispatchRepeats; i++ {
			pending[pair{mode, strconv.Itoa(i)}] = true
		}
	}
	calls := [2]map[string]string{ledgerCalls(a), ledgerCalls(b)}
	seen := make(map[string]bool)
	for row := range strings.SplitSeq(strings.TrimSuffix(evidence, "\n"), "\n") {
		fields := strings.Split(strings.TrimSuffix(row, "\r"), "\t")
		if len(fields) != 6 {
			return errors.New("incomplete dispatch record")
		}
		p := pair{fields[0], fields[1]}
		if !pending[p] {
			return errors.New("unknown or repeated race pair")
		}
		delete(pending, p)
		budget := p.mode == "first-budget" || p.mode == "lower-budget"
		for i, id := range fields[2:4] {
			if _, ok := rpcmeta.ParseID(id); !ok || seen[id] {
				return errors.New("invalid or repeated HTTP request ID")
			}
			seen[id] = true
			want := pb.LedgerService_CreateTransaction_FullMethodName
			if i == 0 && budget {
				want = pb.LedgerService_UpsertBudget_FullMethodName
			}
			if calls[i][id] != want || calls[1-i][id] != "" {
				return errors.New("request IDs do not match separate Ledger processes")
			}
		}
		// An upsert has no key. Replay and conflict deliberately share one.
		if (fields[4] == "") != budget || (fields[4] == fields[5]) != (p.mode == "replay" || p.mode == "key-conflict") {
			return errors.New("incorrect race key assignment")
		}
		for i, key := range fields[4:] {
			if i == 0 && budget {
				continue
			}
			if _, ok := rpcmeta.ParseID(key); !ok {
				return errors.New("missing or invalid race key")
			}
			if strings.Contains(all, key) {
				return errors.New("idempotency key found in logs")
			}
		}
	}
	if len(pending) != 0 {
		return errors.New("incomplete dispatch matrix")
	}
	return nil
}
