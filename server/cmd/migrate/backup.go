package main

import (
	"context"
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
	keepBackups  = 3
)

// backupFirst copies the database aside when an upgrade is about to change it.
// A copy that cannot be made is reported but does not stop the upgrade: the
// server may be newer than the bundled pg_dump, and the app has to start.
func backupFirst(ctx context.Context, log *slog.Logger, provider *goose.Provider, dsn, dir string) {
	states, err := provider.Status(ctx)
	if err != nil {
		log.Warn("no copy of the database was made before upgrading", "err", err)
		return
	}
	next, ok := upgradeTo(states)
	if !ok {
		return
	}
	name := fmt.Sprintf("%sv%d-%s.dump", backupPrefix, next, time.Now().UTC().Format("20060102T150405Z"))
	path := filepath.Join(dir, name)
	if err := dump(ctx, dsn, path); err != nil {
		log.Warn("no copy of the database was made before upgrading", "err", err)
		return
	}
	log.Info("database copied before upgrading", "file", path)
	prune(log, dir)
}

// upgradeTo is the newest migration still to run on a database that is already
// in use. A new, empty database has nothing to copy.
func upgradeTo(states []*goose.MigrationStatus) (int64, bool) {
	var next int64
	used := false
	for _, s := range states {
		if s.State == goose.StateApplied {
			used = true
		} else if s.Source.Version > next {
			next = s.Source.Version
		}
	}
	return next, used && next > 0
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
	cmd := exec.CommandContext(ctx, "pg_dump", "--format=custom", "--no-password", "--dbname="+target)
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
	return os.Rename(partial, path)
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

func prune(log *slog.Logger, dir string) {
	old, _ := filepath.Glob(filepath.Join(dir, backupPrefix+"*.dump"))
	when := func(path string) string { return path[strings.LastIndex(path, "-")+1:] }
	sort.Slice(old, func(i, j int) bool { return when(old[i]) > when(old[j]) })
	for _, path := range old[min(keepBackups, len(old)):] {
		if err := os.Remove(path); err != nil {
			log.Warn("old database copy not removed", "err", err)
		}
	}
}
