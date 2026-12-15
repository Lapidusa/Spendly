package main

import (
	"strconv"
	"testing"
)

func TestLedgerCacheModes(t *testing.T) {
	for _, tc := range []struct {
		name             string
		args             []string
		reports, budgets bool
	}{
		{"both", nil, true, true}, {"none", nil, false, false}, {"reports", nil, true, false}, {"budgets", nil, false, true},
		{"health", []string{"healthcheck"}, true, true}, {"migrations", []string{"migrate", "up"}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("REPORT_CACHE_ENABLED", strconv.FormatBool(tc.reports))
			t.Setenv("BUDGET_CACHE_ENABLED", strconv.FormatBool(tc.budgets))
			disabled := len(tc.args) > 0 || !tc.reports && !tc.budgets
			if disabled {
				t.Setenv("REDIS_ADDR", "invalid")
			}
			c, err := openCaches(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if disabled {
				if c.client != nil || c.summaries != nil || c.budgets != nil {
					t.Fatal("unexpected client or typed nil")
				}
				return
			}
			if c.client == nil {
				t.Fatal("missing connection")
			}
			defer c.client.Close()
			if (c.summaries != nil) != tc.reports || (c.budgets != nil) != tc.budgets || tc.reports && c.summaries != c.client || tc.budgets && c.budgets != c.client {
				t.Fatal("not sharing one client")
			}
		})
	}
}
