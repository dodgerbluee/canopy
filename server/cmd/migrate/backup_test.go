package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestOnlyAnUpgradeIsCopied(t *testing.T) {
	at := func(version int64, state goose.State) *goose.MigrationStatus {
		return &goose.MigrationStatus{State: state, Source: &goose.Source{Version: version}}
	}
	for name, c := range map[string]struct {
		states []*goose.MigrationStatus
		next   int64
		copied bool
	}{
		"new database": {[]*goose.MigrationStatus{at(1, goose.StatePending), at(2, goose.StatePending)}, 2, false},
		"up to date":   {[]*goose.MigrationStatus{at(1, goose.StateApplied), at(2, goose.StateApplied)}, 0, false},
		"upgrade":      {[]*goose.MigrationStatus{at(1, goose.StateApplied), at(2, goose.StatePending), at(3, goose.StatePending)}, 3, true},
		"filled gap":   {[]*goose.MigrationStatus{at(1, goose.StateApplied), at(2, goose.StatePending), at(3, goose.StateApplied)}, 2, true},
	} {
		if next, copied := upgradeTo(c.states); next != c.next || copied != c.copied {
			t.Errorf("%s: %d %v", name, next, copied)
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
	prune(slog.New(slog.DiscardHandler), dir)
	left, _ := os.ReadDir(dir)
	if len(left) != 4 || left[0].Name() != "before-upgrade-v10-20260201T000000Z.dump" || left[3].Name() != "mine.dump" {
		t.Fatalf("%v", left)
	}
}
