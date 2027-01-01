package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pressly/goose/v3"
)

func TestOnlyAnUpgradeIsCopied(t *testing.T) {
	at := func(version int64, state goose.State) *goose.MigrationStatus {
		return &goose.MigrationStatus{State: state, Source: &goose.Source{Version: version}}
	}
	for name, c := range map[string]struct {
		states []*goose.MigrationStatus
		from   int64
		copied bool
	}{
		"new database": {[]*goose.MigrationStatus{at(1, goose.StatePending), at(2, goose.StatePending)}, 0, false},
		"up to date":   {[]*goose.MigrationStatus{at(1, goose.StateApplied), at(2, goose.StateApplied)}, 2, false},
		"upgrade":      {[]*goose.MigrationStatus{at(1, goose.StateApplied), at(2, goose.StatePending), at(3, goose.StatePending)}, 1, true},
		"filled gap":   {[]*goose.MigrationStatus{at(1, goose.StateApplied), at(2, goose.StatePending), at(3, goose.StateApplied)}, 3, true},
	} {
		if from, copied := upgradeFrom(c.states); from != c.from || copied != c.copied {
			t.Errorf("%s: %d %v", name, from, copied)
		}
	}
}

func TestDumpTargetKeepsThePasswordOffTheCommandLine(t *testing.T) {
	target, password := dumpTarget("postgres://canopy:p%40ss@db:5432/canopy?sslmode=disable&pool_max_conns=4&search_path=x")
	if target != "postgres://canopy@db:5432/canopy?sslmode=disable" || password != "p@ss" {
		t.Fatalf("%s %s", target, password)
	}
	if target, _ := dumpTarget("host=db user=canopy"); target != "host=db user=canopy" {
		t.Fatal(target)
	}
}

func TestPruneKeepsTheNewestCopies(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"before-upgrade-v9-20260101T000000Z.dump", "before-upgrade-v10-20260201T000000Z.dump", "before-upgrade-v11-20260301T000000Z.dump", "before-upgrade-v12-20260401T000000Z.dump", "mine.dump"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	prune(slog.New(slog.DiscardHandler), dir, "")
	left, _ := os.ReadDir(dir)
	if len(left) != 4 || left[0].Name() != "before-upgrade-v10-20260201T000000Z.dump" || left[3].Name() != "mine.dump" {
		t.Fatalf("%v", left)
	}
}

func copies(t *testing.T, dir string) []string {
	t.Helper()
	found, _ := filepath.Glob(filepath.Join(dir, backupPrefix+"*.dump"))
	for i := range found {
		found[i] = filepath.Base(found[i])
	}
	return found
}

// A stand-in pg_dump records how it was called and writes the version the
// database had, so each copy says what it holds.
func fakeDump(t *testing.T) (calls string) {
	t.Helper()
	bin := t.TempDir()
	calls = filepath.Join(bin, "calls")
	script := "#!/bin/sh\necho \"$@\" >> '" + calls + "'\ncat '" + bin + "/holds'\n"
	if err := os.WriteFile(filepath.Join(bin, "pg_dump"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	// And a stand-in pg_restore that cannot read a copy holding "broken".
	check := "#!/bin/sh\nfor file; do :; done\nif grep -q broken \"$file\"; then echo 'unexpected end of file' >&2; exit 1; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "pg_restore"), []byte(check), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return calls
}

// An upgrade whose second step fails leaves the database half way. Restarting
// again and again must keep the copy from before the first step.
func TestAFailingUpgradeKeepsItsFirstCopy(t *testing.T) {
	dsn := os.Getenv("PGTEST_DSN")
	if dsn == "" {
		t.Skip("PGTEST_DSN not set")
	}
	ctx, log, dir := context.Background(), slog.New(slog.DiscardHandler), t.TempDir()
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("backup_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	db, err := sql.Open("pgx", dsn+"&search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	calls := fakeDump(t)
	holds := filepath.Join(filepath.Dir(calls), "holds")

	files := fstest.MapFS{"00001_a.sql": {Data: []byte("-- +goose Up\nCREATE TABLE a(n int);\n")}}
	start := func() error {
		p, err := goose.NewProvider(goose.DialectPostgres, db, files)
		if err != nil {
			t.Fatal(err)
		}
		at, err := p.GetDBVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(holds, fmt.Appendf(nil, "v%d", at), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := backupFirst(ctx, log, p, dsn, dir); err != nil {
			t.Fatal(err)
		}
		if _, err = p.Up(ctx); err == nil {
			upgraded(log, dir)
		}
		return err
	}
	if err := start(); err != nil || len(copies(t, dir)) != 0 {
		t.Fatalf("a new database was copied: %v %v", copies(t, dir), err)
	}

	files["00002_b.sql"] = &fstest.MapFile{Data: []byte("-- +goose Up\nCREATE TABLE b(n int);\n")}
	files["00003_c.sql"] = &fstest.MapFile{Data: []byte("-- +goose Up\nSELECT nothing_here;\n")}
	left := filepath.Join(dir, backupPrefix+"from-v1-20260101T000000Z.dump.partial")
	if err := os.WriteFile(left, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var first string
	for restart := range 6 {
		if err := start(); err == nil {
			t.Fatal("the broken upgrade succeeded")
		}
		found := copies(t, dir)
		if restart == 0 && len(found) == 1 {
			first = found[0]
		}
		if len(found) != 1 || found[0] != first || !strings.HasPrefix(first, "before-upgrade-from-v1-") {
			t.Fatalf("restart %d: %v", restart, found)
		}
		if held, _ := os.ReadFile(filepath.Join(dir, first)); string(held) != "v1" {
			t.Fatalf("restart %d: the copy holds %s", restart, held)
		}
	}
	if _, err := os.Stat(left); err == nil {
		t.Fatal("the partial copy from an earlier start is still there")
	}
	if args, _ := os.ReadFile(calls); !strings.Contains(string(args), "--lock-wait-timeout=30s") {
		t.Fatalf("pg_dump could wait for a lock for ever: %s", args)
	}

	// Later retries add copies and still remove none.
	for range 4 {
		note, ok := readUnfinished(dir)
		if !ok || note.First != first {
			t.Fatalf("note: %+v", note)
		}
		note.Latest = note.Latest.Add(-retryCopyAge)
		if err := writeUnfinished(dir, note); err != nil {
			t.Fatal(err)
		}
		_ = start()
	}
	found := copies(t, dir)
	if len(found) != 5 || found[0] != first || !strings.HasPrefix(found[1], "before-upgrade-from-v2-") {
		t.Fatalf("after days of retries: %v", found)
	}

	files["00003_c.sql"] = &fstest.MapFile{Data: []byte("-- +goose Up\nCREATE TABLE c(n int);\n")}
	if err := start(); err != nil {
		t.Fatal(err)
	}
	found = copies(t, dir)
	if len(found) != keepBackups+1 || found[0] != first {
		t.Fatalf("after it succeeded: %v", found)
	}
	if _, ok := readUnfinished(dir); ok {
		t.Fatal("the upgrade still counts as unfinished")
	}
}

// Without a good copy the caller must hear of it, and no bad one may stay behind
// that looks like a good one.
func TestNoUpgradeWithoutAGoodCopy(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	calls := fakeDump(t)
	path := filepath.Join(dir, backupPrefix+"from-v1-20260101T000000Z.dump")
	holds := filepath.Join(filepath.Dir(calls), "holds")
	if err := dump(ctx, "postgres://db/canopy", path); err == nil { // the stand-in has nothing to copy
		t.Fatal("a failed dump counted as a copy")
	}
	if err := os.WriteFile(holds, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := dump(ctx, "postgres://db/canopy", path); err == nil || !strings.Contains(err.Error(), "unexpected end of file") {
		t.Fatalf("an unreadable copy was kept: %v", err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	if err := os.WriteFile(holds, []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := dump(ctx, "postgres://db/canopy", path); err != nil || len(copies(t, dir)) != 1 {
		t.Fatalf("%v %v", err, copies(t, dir))
	}
}

func TestACopyIsNeverWrittenOverAnother(t *testing.T) {
	dir, at := t.TempDir(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	taken := freeName(dir, 30, at)
	if err := os.WriteFile(taken, []byte("good"), 0o600); err != nil {
		t.Fatal(err)
	}
	if next := freeName(dir, 30, at); next == taken {
		t.Fatal(next)
	}
}
