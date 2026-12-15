// Command check exercises a disposable Compose project. Run from the repository root.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Lapidusa/Spendly/internal/keypair"
)

func main() {
	race := flag.Bool("race", false, "enable Go race detector")
	flag.Parse()
	if err := run(*race); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(race bool) (err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	project := "spendly-test-" + strings.ToLower(rand.Text())
	base := []string{"compose", "--profile", "passwordless", "--env-file", ".env.example", "-p", project, "-f", "tests/integration/compose.yml"}
	private, public, err := keypair.Complete("", "")
	if err != nil {
		return err
	}
	cost := "12"
	if race {
		cost = "10"
	}
	env := append(os.Environ(), "SPENDLY_TEST_REDIS="+rand.Text(), "SPENDLY_TEST_PRIVATE="+private, "SPENDLY_TEST_PUBLIC="+public, "SPENDLY_TEST_PASSWORD="+rand.Text(), "SPENDLY_TEST_COST="+cost, "SPENDLY_TEST_ADMIN="+rand.Text(), "SPENDLY_TEST_AUTH="+rand.Text(), "SPENDLY_TEST_LEDGER="+rand.Text())
	command := func(ctx context.Context, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, "docker", append(append([]string{}, base...), args...)...)
		cmd.Env = env
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), time.Minute)
		defer stop()
		err = errors.Join(err, command(cleanup, "down", "--volumes", "--remove-orphans").Run())
	}()
	if err := command(ctx, "build", "--quiet", "runner").Run(); err != nil {
		return err
	}
	ready := func() error { return command(ctx, "up", "-d", "--wait", "--wait-timeout", "90", "postgres").Run() }
	if err := ready(); err != nil {
		return err
	}
	test := func(count, pattern string, packages ...string) error {
		args := []string{"run", "--rm", "--no-deps", "runner", "go", "test", "-mod=readonly", "-v", "-cover", "-timeout=3m", "-tags=integration", "-count=" + count, "-run", pattern}
		if race {
			args = append(args, "-race")
		}
		return command(ctx, append(args, packages...)...).Run()
	}
	if err := test("1", "^TestMigrationCycle$", "./tests/integration"); err != nil {
		return err
	}
	if err := command(ctx, "up", "-d", "--wait", "--wait-timeout", "40", "redis", "redis-plain").Run(); err != nil {
		return err
	}
	repos := []string{"./services/auth/internal/repository/postgres", "./services/ledger/internal/repository/postgres"}
	if err := test("1", "Test", append(repos, "./services/ledger/internal/repository/rediscache", "./internal/grpcapp", "./services/gateway/internal/client", "./services/gateway/internal/response", "./services/ledger/internal/transport/grpc", "./services/auth/internal/transport/grpc", "./internal/rpcmeta", "./pkg/grpcutil")...); err != nil {
		return err
	}
	if err := command(ctx, "stop", "redis-plain").Run(); err != nil {
		return err
	}
	if err := test("3", "^TestConcurrent", repos[1]); err != nil {
		return err
	}
	// Capture every field of a known fixture, including DB-generated UUIDs and timestamps.
	if err := test("1", "^TestSeedPersistence$", "./tests/integration"); err != nil {
		return err
	}
	snapshot := func() (string, error) {
		var out bytes.Buffer
		for _, db := range []string{"auth", "ledger"} {
			tables := []string{"users"}
			if db == "ledger" {
				tables = []string{"categories", "budgets", "transactions", "report_versions"}
			}
			for _, table := range tables {
				query := "SELECT to_jsonb(t) FROM public." + table + " AS t ORDER BY to_jsonb(t)::text"
				cmd := command(ctx, "exec", "-T", "postgres", "psql", "-XwAt", "-v", "ON_ERROR_STOP=1", "-U", "integration_admin", "-d", "spendly_"+db+"_test", "-c", query)
				cmd.Stdout = &out
				if err := cmd.Run(); err != nil {
					return "", err
				}
			}
		}
		return out.String(), nil
	}
	var before string
	scenario := func(name string) error {
		if err := test("1", "^"+name+"$", "./tests/integration"); err != nil {
			return err
		}
		if name == "TestFinanceRaces" {
			var snapshotErr error
			before, snapshotErr = snapshot()
			return snapshotErr
		}
		return nil
	}
	if err = command(ctx, "stop", "redis").Run(); err != nil {
		return err
	}
	if err = checkOutages(ctx, command, race, scenario); err != nil {
		return err
	}
	if err = ready(); err != nil {
		return err
	}
	if err = test("1", "^TestAfterRestart$", "./tests/integration"); err != nil {
		return err
	}
	after, err := snapshot()
	if err != nil {
		return err
	}
	if before == "" || before != after {
		return errors.New("persistence snapshot mismatch")
	}
	var serviceLogs bytes.Buffer
	logs := command(ctx, "logs", "--no-color", "gateway", "auth", "ledger", "ledger2", "gateway2")
	logs.Stdout = &serviceLogs
	if err := logs.Run(); err != nil {
		return err
	}
	var dbLogs bytes.Buffer
	pgLogs := command(ctx, "logs", "--no-color", "postgres")
	pgLogs.Stdout = &dbLogs
	if err := pgLogs.Run(); err != nil {
		return err
	}
	if strings.Contains(dbLogs.String(), "@example.test") || strings.Contains(serviceLogs.String(), "@example.test") {
		return errors.New("test email found in database or application logs")
	}
	fmt.Println("No synthetic account email in PostgreSQL or service logs")
	if strings.Contains(serviceLogs.String(), "WARNING: DATA RACE") {
		return errors.New("race detector reported a service data race")
	}
	for _, marker := range []string{"Bearer ", "eyJ", "$2a$", "$2b$", "-----BEGIN PRIVATE KEY-----", "private-finance-marker", "private-CSV-marker", "Кофе", "Вторая покупка", "00000000-0000-4000-8000-000000000001", "SQLSTATE", "idempotency_key"} {
		if strings.Contains(serviceLogs.String(), marker) {
			return errors.New("sensitive authentication data in service logs")
		}
	}
	for _, setting := range env {
		key, value, ok := strings.Cut(setting, "=")
		if ok && (key == "SPENDLY_TEST_REDIS" || key == "SPENDLY_TEST_ADMIN" || key == "SPENDLY_TEST_AUTH" || key == "SPENDLY_TEST_LEDGER" || key == "SPENDLY_TEST_PRIVATE" || key == "SPENDLY_TEST_PUBLIC" || key == "SPENDLY_TEST_PASSWORD") && value != "" && strings.Contains(serviceLogs.String(), value) {
			return errors.New("integration credentials found in service logs")
		}
	}
	if err := verifyDispatch(ctx, command, serviceLogs.String()); err != nil {
		return err
	}
	fmt.Println("Service logs checked for test credentials and race reports")
	fmt.Printf("Persistence OK: %d complete rows identical after restart and repeated migrations; SHA-256 %x\n", strings.Count(after, "\n"), sha256.Sum256([]byte(after)))
	return nil
}

// Match the actual HTTP request IDs to the two Ledger processes, including
// failed and replayed writes. Never print the test keys or raw logs.
func verifyDispatch(ctx context.Context, command func(context.Context, ...string) *exec.Cmd, all string) error {
	read := func(args ...string) (string, error) {
		var out bytes.Buffer
		cmd := command(ctx, args...)
		cmd.Stdout = &out
		err := cmd.Run()
		return out.String(), err
	}
	evidence, err := read("run", "--rm", "--no-deps", "runner", "cat", "/state/dispatch")
	if err != nil {
		return err
	}
	a, err := read("logs", "--no-color", "ledger")
	if err != nil {
		return err
	}
	b, err := read("logs", "--no-color", "ledger2")
	if err != nil {
		return err
	}
	if err := checkDispatch(evidence, a, b, all); err != nil {
		return err
	}
	cacheEvidence, err := read("run", "--rm", "--no-deps", "runner", "cat", "/state/cache")
	if err != nil {
		return err
	}
	if err = checkCache(cacheEvidence, a, b); err != nil {
		return err
	}
	budgets, err := read("run", "--rm", "--no-deps", "runner", "cat", "/state/budgets")
	if err != nil {
		return err
	}
	if err = checkBudgetEvents(budgets, a, b); err != nil {
		return err
	}
	csvIDs, err := read("run", "--rm", "--no-deps", "runner", "cat", "/state/csv")
	if err != nil {
		return err
	}
	if err = checkCSVDispatch(csvIDs, a, b); err != nil {
		return err
	}
	fmt.Printf("Verified dispatch of %d HTTP race pairs via separate ledger and ledger2 logs\n", len(dispatchCases)*dispatchRepeats)
	return nil
}
