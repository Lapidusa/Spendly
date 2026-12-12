package database

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// Migrate runs with maintenance credentials, independent of the runtime pool.
func Migrate(ctx context.Context, cfg *pgxpool.Config, files fs.FS, args []string) error {
	if len(args) == 0 {
		return errors.New("migrate requires up, down, status or up-to VERSION")
	}
	var target int64
	switch args[0] {
	case "up", "down", "status":
		if len(args) != 1 {
			return errors.New("unexpected migration arguments")
		}
	case "up-to":
		if len(args) != 2 {
			return errors.New("up-to requires a version")
		}
		var err error
		target, err = strconv.ParseInt(args[1], 10, 64)
		if err != nil || target < 1 {
			return errors.New("invalid migration version")
		}
	default:
		return errors.New("unknown migration command")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	pool, err := Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	// Serialize even the first CREATE SCHEMA on a fresh database.
	err = InTx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(19674021, 1)"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS spendly_meta")
		return err
	})
	if err != nil {
		return fmt.Errorf("prepare migration history: %w", err)
	}
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return err
	}
	p, err := goose.NewProvider(goose.DialectPostgres, db, files, goose.WithTableName("spendly_meta.goose_db_version"), goose.WithSessionLocker(locker), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		return err
	}
	switch args[0] {
	case "up":
		_, err = p.Up(ctx)
	case "down":
		_, err = p.Down(ctx)
	case "up-to":
		_, err = p.UpTo(ctx, target)
	case "status":
		var statuses []*goose.MigrationStatus
		statuses, err = p.Status(ctx)
		if err == nil {
			for _, s := range statuses {
				fmt.Printf("%d %s %s\n", s.Source.Version, s.State, s.Source.Path)
			}
		}
	}
	return err
}
