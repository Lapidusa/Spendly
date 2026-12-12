//go:build integration

package integration_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/Lapidusa/Spendly/internal/database"
	auth "github.com/Lapidusa/Spendly/services/auth/migrations"
	ledger "github.com/Lapidusa/Spendly/services/ledger/migrations"
	"github.com/Lapidusa/Spendly/tests/integration/testdb"
)

func TestSeedPersistence(t *testing.T) {
	ctx := testdb.Context(t)
	a := testdb.Pool(t, "auth", false)
	l := testdb.Pool(t, "ledger", false)
	var user, category uuid.UUID
	if err := a.QueryRow(ctx, "INSERT INTO users(email,password_hash) VALUES('persist@example.test','synthetic-fixture-hash') RETURNING id").Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := l.QueryRow(ctx, "INSERT INTO categories(user_id,name,normalized_name) VALUES($1,'Persist','persist') RETURNING id", user).Scan(&category); err != nil {
		t.Fatal(err)
	}
	t.Logf("Fixture user=%s category=%s budget_minor=12000 expenses_minor=[700,1100]", user, category)
	if _, err := l.Exec(ctx, "INSERT INTO budgets(user_id,category_id,month,limit_minor) VALUES($1,$2,'2026-12-01',12000)", user, category); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Exec(ctx, `INSERT INTO transactions(user_id,category_id,transaction_date,kind,amount_minor)
 VALUES($1,$2,'2026-12-05','expense',700),($1,$2,'2026-12-06','expense',1100)`, user, category); err != nil {
		t.Fatal(err)
	}
}
func TestAfterRestart(t *testing.T) {
	ctx := testdb.Context(t)
	if err := database.Migrate(ctx, testdb.Config(t, "auth", true), auth.Files(), []string{"up"}); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, testdb.Config(t, "ledger", true), ledger.Files(), []string{"up"}); err != nil {
		t.Fatal(err)
	}
	a := testdb.Pool(t, "auth", false)
	l := testdb.Pool(t, "ledger", false)
	var id uuid.UUID
	if err := a.QueryRow(ctx, "SELECT id FROM users WHERE email='persist@example.test'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	var count, total int64
	if err := l.QueryRow(ctx, "SELECT count(*),sum(amount_minor)::bigint FROM transactions WHERE user_id=$1", id).Scan(&count, &total); err != nil || count != 2 || total != 1800 {
		t.Fatal(count, total, err)
	}
	var limit int64
	if err := l.QueryRow(ctx, "SELECT limit_minor FROM budgets WHERE user_id=$1", id).Scan(&limit); err != nil || limit != 12000 {
		t.Fatal(limit, err)
	}
	if _, err := l.Exec(ctx, "UPDATE budgets SET limit_minor=0 WHERE user_id=$1", id); err == nil {
		t.Fatal("constraint missing after restart")
	}
}
