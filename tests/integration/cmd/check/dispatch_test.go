package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestDispatch(t *testing.T) {
	var rows []string
	var left, right strings.Builder
	const record = `{"msg":"rpc","service":"ledger","request_id":"%s","grpc_method":"/spendly.ledger.v1.LedgerService/%s"}` + "\n"
	for _, mode := range []string{"two-expenses", "replay", "key-conflict", "first-budget", "lower-budget"} {
		for repeat := 1; repeat <= 3; repeat++ {
			a, b, k1, k2 := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
			method := "CreateTransaction"
			switch mode {
			case "replay", "key-conflict":
				k2 = k1
			case "first-budget", "lower-budget":
				method, k1 = "UpsertBudget", ""
			}
			rows = append(rows, fmt.Sprintf("%s\t%d\t%s\t%s\t%s\t%s\n", mode, repeat, a, b, k1, k2))
			fmt.Fprintf(&left, "ledger-1  | "+record, a, method)
			fmt.Fprintf(&right, "ledger2-1 | "+record, b, "CreateTransaction")
		}
	}
	full, a, b := strings.Join(rows, ""), left.String(), right.String()
	first := strings.Split(strings.TrimSpace(rows[0]), "\t")
	id, key := first[2], first[4]
	duplicate := fmt.Sprintf(record, id, "CreateTransaction")
	if err := checkDispatch(full, a+duplicate, b+fmt.Sprintf(`{"other":%q}`, id), a+b); err != nil {
		t.Fatal(err)
	}
	second := strings.Split(rows[1], "\t")
	dupPair := strings.Replace(full, "two-expenses\t2", "two-expenses\t1", 1)
	for _, tc := range []struct{ name, data, left, right, extra string }{
		{"empty", "", a, b, ""},
		{"single", rows[0], a, b, ""},
		{"repeated", strings.Repeat(rows[0], 15), a, b, ""},
		{"missing", strings.Join(rows[1:], ""), a, b, ""},
		{"duplicate instead of another", dupPair, a, b, ""},
		{"extra", full + rows[0], a, b, ""},
		{"truncated", full[:len(full)-8], a, b, ""},
		{"unknown", strings.Replace(full, "replay", "other", 1), a, b, ""},
		{"bad repeat", strings.Replace(full, "replay\t1", "replay\t4", 1), a, b, ""},
		{"duplicate ID", strings.Replace(full, second[2], id, 1), a, b, ""},
		{"zero ID", strings.Replace(full, id, uuid.Nil.String(), 1), strings.Replace(a, id, uuid.Nil.String(), 1), b, ""},
		{"bad ID", strings.Replace(full, id, "invalid", 1), strings.Replace(a, id, "invalid", 1), b, ""},
		{"swapped", full, b, a, ""},
		{"both", full, a, b + duplicate, ""},
		{"missing log", full, strings.Replace(a, id, "", 1), b, ""},
		{"wrong field", full, strings.Replace(a, "request_id", "other", 1), b, ""},
		{"substring", full, strings.Replace(a, id, id+"x", 1), b, ""},
		{"wrong method", full, strings.Replace(a, "CreateTransaction", "ListTransactions", 1), b, ""},
		{"exposed key", full, a, b, key},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkDispatch(tc.data, tc.left, tc.right, tc.left+tc.right+tc.extra)
			if err == nil || strings.Contains(err.Error(), key) {
				t.Fatal("expected a safe rejection")
			}
		})
	}
}
