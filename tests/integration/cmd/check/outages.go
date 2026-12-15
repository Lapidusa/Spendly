package main

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// All commands inherit the random project name, isolated network and fresh volumes.
func checkOutages(ctx context.Context, command func(context.Context, ...string) *exec.Cmd, race bool, scenario func(string) error) error {
	run := func(args ...string) error { return command(ctx, args...).Run() }
	build := []string{"run", "--rm", "--no-deps", "runner", "go", "build", "-mod=readonly"}
	if race {
		build = append(build, "-race")
	}
	build = append(build, "-o", "/out/", "./services/auth/cmd/auth", "./services/ledger/cmd/ledger", "./services/gateway/cmd/gateway")
	if err := run(build...); err != nil {
		return err
	}
	if err := run("up", "-d", "--no-deps", "gateway", "auth", "ledger", "gateway2", "ledger2"); err != nil {
		return err
	}

	await := func(want string, args ...string) error {
		timeout, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		for timeout.Err() == nil {
			cmd := command(timeout, args...)
			var out bytes.Buffer
			cmd.Stdout = &out
			cmd.Stderr = &out
			err := cmd.Run()
			// The healthcheck CLI exits nonzero for the exact NOT_SERVING response.
			value := strings.TrimSpace(out.String())
			if (err == nil && value == want) || (want == "NOT_SERVING" && err != nil && strings.HasSuffix(value, "health status: NOT_SERVING")) {
				return nil
			}
			select {
			case <-timeout.Done():
			case <-time.After(250 * time.Millisecond):
			}
		}
		return fmt.Errorf("timed out waiting for %s from %v", want, args)
	}
	httpStatus := func(path, want string) error {
		return await(want, "exec", "-T", "gateway", "curl", "--silent", "--max-time", "3", "-o", "/dev/null", "-w", "%{http_code}", "http://127.0.0.1:8080/"+path)
	}
	health := func(want string) error {
		for _, svc := range []string{"auth", "ledger"} {
			if err := await(want, "exec", "-T", svc, "/out/"+svc, "healthcheck"); err != nil {
				return err
			}
		}
		return nil
	}
	if err := httpStatus("ready", "200"); err != nil {
		return err
	}
	if err := await("200", "exec", "-T", "gateway2", "curl", "--silent", "--max-time", "3", "-o", "/dev/null", "-w", "%{http_code}", "http://127.0.0.1:8080/ready"); err != nil {
		return err
	}
	if err := run("exec", "-T", "gateway", "/out/gateway", "check-rpc"); err != nil {
		return err
	}
	if err := scenario("TestApplicationContracts"); err != nil {
		return err
	}
	// Both Ledger processes were started while Redis was stopped.
	for _, step := range []struct{ action, test string }{
		{"", "TestCacheColdStart"}, {"up", "TestCacheWarm"}, {"stop", "TestCacheOffline"}, {"up", "TestCacheRestored"},
	} {
		switch step.action {
		case "up":
			if err := run("up", "-d", "--wait", "--wait-timeout", "40", "redis"); err != nil {
				return err
			}
		case "stop":
			if err := run("stop", "redis"); err != nil {
				return err
			}
		}
		if err := httpStatus("ready", "200"); err != nil {
			return err
		}
		if err := scenario(step.test); err != nil {
			return err
		}
	}
	if err := scenario("TestAuthFlow"); err != nil {
		return err
	}
	for _, name := range []string{"TestCSVFlow", "TestCSVTransport", "TestCSVConcurrency", "TestFinanceFlow", "TestFinanceEdges", "TestExpenseMonthBounds", "TestFinanceReadback", "TestBudgetWriteDeadline", "TestLargeBudgetMonth", "TestBudgetCacheFlow", "TestSummaryFlow", "TestCacheFlow", "TestSummaryEdges", "TestLargeSummary", "TestSchemaReadiness", "TestFinanceRaces"} {
		if err := scenario(name); err != nil {
			return err
		}
	}
	for range 2 {
		if err := run("exec", "-T", "gateway", "/out/gateway", "check-rpc"); err != nil {
			return err
		}
	}
	if err := run("restart", "auth", "gateway"); err != nil {
		return err
	}
	if err := httpStatus("ready", "200"); err != nil {
		return err
	}
	if err := scenario("TestAuthAfterRestart"); err != nil {
		return err
	}
	for _, svc := range []string{"auth", "ledger"} {
		if err := run("stop", svc); err != nil {
			return err
		}
		if err := httpStatus("ready", "503"); err != nil {
			return err
		}
		if err := httpStatus("ping", "200"); err != nil {
			return err
		}
		if svc == "auth" {
			if err := scenario("TestAuthUnavailable"); err != nil {
				return err
			}
		}
		if svc == "ledger" {
			if err := scenario("TestFinanceUnavailable"); err != nil {
				return err
			}
		}
		if err := run("start", svc); err != nil {
			return err
		}
		if err := httpStatus("ready", "200"); err != nil {
			return err
		}
		if svc == "auth" {
			if err := scenario("TestAuthRestored"); err != nil {
				return err
			}
		}
		if svc == "ledger" {
			if err := scenario("TestFinanceRestored"); err != nil {
				return err
			}
		}
		fmt.Println(svc, "outage: /ping 200, /ready 503 -> 200")
	}
	if err := scenario("TestCacheBeforeDBStop"); err != nil {
		return err
	}
	if err := run("stop", "postgres"); err != nil {
		return err
	}
	if err := health("NOT_SERVING"); err != nil {
		return err
	}
	if err := httpStatus("ready", "503"); err != nil {
		return err
	}
	if err := httpStatus("ping", "200"); err != nil {
		return err
	}
	if err := scenario("TestCacheDBOffline"); err != nil {
		return err
	}
	if err := scenario("TestStorageUnavailable"); err != nil {
		return err
	}
	if err := run("start", "postgres"); err != nil {
		return err
	}
	if err := health("SERVING"); err != nil {
		return err
	}
	if err := httpStatus("ready", "200"); err != nil {
		return err
	}
	if err := scenario("TestCacheDBRestored"); err != nil {
		return err
	}
	if err := scenario("TestFinanceRestart"); err != nil {
		return err
	}
	fmt.Println("PostgreSQL outage: both health services NOT_SERVING -> SERVING, /ready 503 -> 200")
	return nil
}
