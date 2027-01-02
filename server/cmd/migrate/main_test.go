package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestDatabaseFilesDenied(t *testing.T) {
	files := &pgconn.PgError{Severity: "FATAL", Code: "42501", Message: `could not open file "global/pg_filenode.map": Permission denied`}
	role := &pgconn.PgError{Severity: "ERROR", Code: "42501", Message: "permission denied for schema public"}
	for err, want := range map[error]bool{fmt.Errorf("connect: %w", files): true, role: false, errors.New("Permission denied"): false} {
		if got := databaseFilesDenied(err); got != want {
			t.Errorf("%v: %v", err, got)
		}
	}
}

func TestWaitForDatabase(t *testing.T) {
	refused := errors.New("connection refused")
	starting := &pgconn.PgError{Code: "57P03", Message: "the database system is starting up"}
	wrongPassword := &pgconn.PgError{Code: "28P01", Message: "password authentication failed"}
	for name, c := range map[string]struct {
		answers []error
		pings   int
	}{
		"ready":             {[]error{nil}, 1},
		"still starting":    {[]error{refused, fmt.Errorf("connect: %w", starting), nil}, 3},
		"answers with a no": {[]error{wrongPassword}, 1},
	} {
		pings := 0
		ping := func(context.Context) error { pings++; return c.answers[pings-1] }
		if err := waitForDatabase(t.Context(), slog.New(slog.DiscardHandler), ping, time.Minute, time.Millisecond); err != nil || pings != c.pings {
			t.Errorf("%s: %v after %d pings", name, err, pings)
		}
	}
	never := func(context.Context) error { return refused }
	if err := waitForDatabase(t.Context(), slog.New(slog.DiscardHandler), never, 20*time.Millisecond, time.Millisecond); !errors.Is(err, refused) {
		t.Errorf("a database that never answers: %v", err)
	}
}
