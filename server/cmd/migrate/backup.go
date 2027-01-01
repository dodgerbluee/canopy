package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/pressly/goose/v3"
)

const (
	backupPrefix = "before-upgrade-"
	// unfinishedFile remembers the copy made for an upgrade that has not
	// finished, so a retry does not copy a half-upgraded database over it.
	unfinishedFile = backupPrefix + "unfinished.json"
	keepBackups    = 3
	// An upgrade that keeps failing gets another copy only this long after its
	// last one: the older version may have been in use again since.
	retryCopyAge = 24 * time.Hour
	// Another program holding a table must not keep the app from starting.
	lockWait = "30s"
)

// unfinished names the first copy made for an upgrade, taken before anything
// changed, and says when the latest one was made.
type unfinished struct {
	First  string    `json:"first"`
	Latest time.Time `json:"latest"`
}

// backupFirst copies the database aside when an upgrade is about to change it.
// The upgrade must not go on after an error: without a good copy, a migration
// that goes wrong cannot be undone.
func backupFirst(ctx context.Context, log *slog.Logger, provider *goose.Provider, dsn, dir string) error {
	// Nothing else writes here while migrations run, so these are left over from
	// a copy that was cut short.
	partials, _ := filepath.Glob(filepath.Join(dir, backupPrefix+"*.partial"))
	for _, path := range partials {
		if err := os.Remove(path); err != nil {
			log.Warn("unfinished database copy not removed", "err", err)
		}
	}
	states, err := provider.Status(ctx)
	if err != nil {
		return err
	}
	from, ok := upgradeFrom(states)
	if !ok {
		return nil
	}
	now := time.Now().UTC()
	note, retrying := readUnfinished(dir)
	if retrying && now.Sub(note.Latest) < retryCopyAge {
		log.Warn("an earlier upgrade did not finish; keeping the copy made before it", "file", filepath.Join(dir, note.First))
		return nil
	}
	path := freeName(dir, from, now)
	log.Info("copying the database before upgrading; this can take a while", "file", path)
	if err := dump(ctx, dsn, path); err != nil {
		return err
	}
	log.Info("database copied and checked before upgrading", "file", path)
	if !retrying {
		note.First = filepath.Base(path)
	}
	note.Latest = now
	if err := writeUnfinished(dir, note); err != nil {
		log.Warn("could not note which copy belongs to this upgrade", "err", err)
	}
	return nil
}

// upgradeFrom is the newest migration in a database that is in use and has
// others still to run. A new, empty database has nothing to copy.
func upgradeFrom(states []*goose.MigrationStatus) (from int64, ok bool) {
	pending := false
	for _, s := range states {
		if s.State == goose.StateApplied {
			from = max(from, s.Source.Version)
		} else {
			pending = true
		}
	}
	return from, pending && from > 0
}

func readUnfinished(dir string) (u unfinished, ok bool) {
	data, err := os.ReadFile(filepath.Join(dir, unfinishedFile))
	if err != nil || json.Unmarshal(data, &u) != nil || u.First != filepath.Base(u.First) {
		return u, false
	}
	info, err := os.Stat(filepath.Join(dir, u.First))
	return u, err == nil && info.Mode().IsRegular()
}

func writeUnfinished(dir string, u unfinished) error {
	data, err := json.Marshal(u)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, unfinishedFile)
	if err := os.WriteFile(path+".partial", data, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".partial", path)
}

// freeName is a name no copy has yet. It says which version the copy holds.
func freeName(dir string, version int64, at time.Time) string {
	for {
		path := filepath.Join(dir, fmt.Sprintf("%sfrom-v%d-%s.dump", backupPrefix, version, at.Format("20060102T150405Z")))
		if _, err := os.Lstat(path); err != nil {
			return path
		}
		at = at.Add(time.Second)
	}
}

// upgraded tidies up once every migration has run. Until then no copy is removed.
func upgraded(log *slog.Logger, dir string) {
	note, _ := readUnfinished(dir)
	if err := os.Remove(filepath.Join(dir, unfinishedFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Warn("could not clear the note about an unfinished upgrade", "err", err)
	}
	prune(log, dir, note.First)
}

func dump(ctx context.Context, dsn, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	target, password := dumpTarget(dsn)
	partial := path + ".partial"
	defer os.Remove(partial)
	// The copy holds everything in the garden, so only this user may read it.
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "pg_dump", "--format=custom", "--no-password", "--lock-wait-timeout="+lockWait, "--dbname="+target)
	cmd.Stdout = f
	cmd.Env = os.Environ()
	if password != "" {
		cmd.Env = append(cmd.Env, "PGPASSWORD="+password)
	}
	var problem strings.Builder
	cmd.Stderr = &problem
	err = cmd.Run()
	if syncErr := f.Sync(); err == nil {
		err = syncErr
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		if text := strings.TrimSpace(problem.String()); text != "" {
			return errors.New(text)
		}
		return err
	}
	if err := checkCopy(ctx, partial); err != nil {
		return fmt.Errorf("the copy cannot be read back: %w", err)
	}
	return os.Rename(partial, path)
}

// checkCopy reads all of a copy, as restoring it would, and throws the result away.
func checkCopy(ctx context.Context, path string) error {
	var problem strings.Builder
	cmd := exec.CommandContext(ctx, "pg_restore", "--file=/dev/null", path)
	cmd.Stderr = &problem
	err := cmd.Run()
	if text := strings.TrimSpace(problem.String()); err != nil && text != "" {
		return errors.New(text)
	}
	return err
}

// dumpTarget takes the password out of the address, which other processes can
// read from the command line, and drops settings only this app understands.
func dumpTarget(dsn string) (target, password string) {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return dsn, ""
	}
	if u.User != nil {
		password, _ = u.User.Password()
		u.User = url.User(u.User.Username())
	}
	q := u.Query()
	for key := range q {
		if strings.HasPrefix(key, "pool_") || strings.HasPrefix(key, "default_query") || key == "search_path" || key == "statement_cache_capacity" || key == "description_cache_capacity" {
			q.Del(key)
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), password
}

// prune keeps the newest copies, and the one the last upgrade started from.
func prune(log *slog.Logger, dir, first string) {
	old, _ := filepath.Glob(filepath.Join(dir, backupPrefix+"*.dump"))
	when := func(path string) string { return path[strings.LastIndex(path, "-")+1:] }
	sort.Slice(old, func(i, j int) bool { return when(old[i]) > when(old[j]) })
	for _, path := range old[min(keepBackups, len(old)):] {
		if filepath.Base(path) == first {
			continue
		}
		if err := os.Remove(path); err != nil {
			log.Warn("old database copy not removed", "err", err)
		}
	}
}
