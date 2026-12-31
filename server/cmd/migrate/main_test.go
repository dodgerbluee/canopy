package main

import (
	"errors"
	"fmt"
	"testing"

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
