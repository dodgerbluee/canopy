package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	candb "canopy/server/db"
	"canopy/server/internal/platform"
)

// databaseFilesDenied tells a PostgreSQL that cannot open its own files from
// one that refuses a role, which has the same code.
func databaseFilesDenied(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "42501" && strings.HasSuffix(pg.Message, ": Permission denied")
}

// notReady tells a PostgreSQL that is still starting, or cannot be reached yet,
// from one that answered with a problem waiting does not solve.
func notReady(err error) bool {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code == "57P03" // cannot_connect_now
	}
	return err != nil
}

// waitForDatabase gives PostgreSQL time to start, as after a reboot of the
// server. Any answer ends the wait: the steps that follow explain a refusal.
func waitForDatabase(ctx context.Context, log *slog.Logger, ping func(context.Context) error, limit, pause time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for waiting := false; ; waiting = true {
		err := ping(ctx)
		if !notReady(err) {
			return nil
		}
		if !waiting {
			log.Info("waiting for the database", "err", err)
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(pause):
		}
	}
}

func main() {
	cmd := "up"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "up", "down", "status", "version":
	default:
		fmt.Fprintln(os.Stderr, "usage: migrate <up [BACKUP_DIR]|down|status|version>")
		os.Exit(2)
	}
	cfg, err := platform.LoadConfig(os.LookupEnv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
	}
	log := platform.NewLogger(cfg)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sqlDB, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		log.Error("open db", "err", err)
		os.Exit(1)
	}
	defer sqlDB.Close()

	sub, err := fs.Sub(candb.Migrations, "migrations")
	if err != nil {
		log.Error("embed", "err", err)
		os.Exit(1)
	}
	// Lane-reserved migration numbers (docs/adr/0002-data.md) are backfilled
	// in numeric order: e.g. 00004 (AI lane) lands after 00005-00007 were
	// already applied on long-lived databases. Goose halts on gaps by default,
	// so the provider is built with out-of-order application enabled; out-of-
	// order migrations still run in numeric order relative to each other.
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, sub,
		goose.WithAllowOutofOrder(true),
	)
	if err != nil {
		log.Error("provider", "err", err)
		os.Exit(1)
	}
	defer provider.Close()

	switch cmd {
	case "up":
		if err := waitForDatabase(ctx, log, sqlDB.PingContext, time.Minute, time.Second); err != nil {
			log.Error("the database does not answer, so Canopy did not start and nothing changed. "+
				"Check that PostgreSQL is running and that DATABASE_URL has the right address", "err", err)
			os.Exit(1)
		}
		if len(os.Args) > 2 && cfg.UpgradeWithoutCopy {
			log.Warn("CANOPY_UPGRADE_WITHOUT_COPY is set, so the database is not copied before an upgrade")
		} else if len(os.Args) > 2 {
			if err := backupFirst(ctx, log, provider, cfg.DatabaseURL, os.Args[2]); err != nil {
				log.Error("the database could not be copied, so it was not upgraded and nothing in it changed", "err", err)
				log.Error("What to do: free some disk space or solve the error above, then start Canopy again. " +
					"If you have a backup of your own, set CANOPY_UPGRADE_WITHOUT_COPY=1 for this one start")
				os.Exit(1)
			}
		}
		results, err := provider.Up(ctx)
		if err != nil {
			log.Error("migration failed", "cmd", cmd, "err", err)
			if databaseFilesDenied(err) {
				log.Error("PostgreSQL may not read its own files. Their owner on the host was probably changed; give the database folder back to the user PostgreSQL runs as (999 in the official image) and restart it")
			}
			os.Exit(1)
		}
		for _, r := range results {
			log.Info("applied", "version", r.Source.Version, "name", r.Source.Path, "duration", r.Duration)
		}
		if len(os.Args) > 2 {
			upgraded(log, os.Args[2])
		}
	case "down":
		r, err := provider.Down(ctx)
		if err != nil {
			log.Error("migration failed", "cmd", cmd, "err", err)
			os.Exit(1)
		}
		if r != nil {
			log.Info("reverted", "version", r.Source.Version, "name", r.Source.Path)
		}
	case "status":
		states, err := provider.Status(ctx)
		if err != nil {
			log.Error("status", "err", err)
			os.Exit(1)
		}
		for _, s := range states {
			if s.State == goose.StateApplied {
				fmt.Printf("applied  %d %s (%s)\n", s.Source.Version, s.Source.Path, s.AppliedAt)
			} else {
				fmt.Printf("%-8s %d %s\n", s.State, s.Source.Version, s.Source.Path)
			}
		}
	case "version":
		current, target, err := provider.GetVersions(ctx)
		if err != nil {
			log.Error("version", "err", err)
			os.Exit(1)
		}
		fmt.Printf("current: %d  target: %d\n", current, target)
	}
}
