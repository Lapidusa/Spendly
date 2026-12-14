package main

import (
	"errors"
	"fmt"
	"strings"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
)

func checkCSVDispatch(data, a, b string) error {
	ids := strings.Fields(data)
	if len(ids) != 4 {
		return errors.New("missing CSV evidence")
	}
	calls := [2]map[string]string{ledgerCalls(a), ledgerCalls(b)}
	seen := make(map[string]bool)
	for i, id := range ids {
		method := pb.LedgerService_ImportTransactions_FullMethodName
		if i >= 2 {
			method = pb.LedgerService_ExportTransactions_FullMethodName
		}
		if _, ok := rpcmeta.ParseID(id); !ok || seen[id] || calls[i%2][id] != method || calls[1-i%2][id] != "" {
			return errors.New("CSV process mismatch")
		}
		seen[id] = true
		fmt.Printf("Verified CSV ledger%d %s request_id=%.8s\n", i%2+1, method, id)
	}
	return nil
}
