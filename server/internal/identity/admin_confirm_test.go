package identity

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

// A refusal costs one check of the current password and never reaches the
// hashing of the new one.
func TestRefusedEditNeverHashesTheNewPassword(t *testing.T) {
	ctx := context.Background()
	s, first := accountFixture(t)
	owner := parseTestID(first.ID)
	_, helper := addUser(t, s, first, "helper", "MEMBER", false)
	short := UserInput{Username: "helper", DisplayName: "Helper", Role: "MEMBER", Password: "short"}
	// A password too short is only noticed when it is about to be hashed.
	for _, current := range []string{"", "wrong-passphrase"} {
		short.CurrentPassword = current
		if _, err := s.Edit(ctx, owner, owner, helper, short); !errors.Is(err, ErrInvalidCredential) {
			t.Errorf("%q: %v", current, err)
		}
	}
	short.CurrentPassword = "garden-passphrase"
	if _, err := s.Edit(ctx, owner, owner, helper, short); !errors.Is(err, ErrInput) {
		t.Errorf("confirmed: %v", err)
	}
	// A member with a session of their own is told no before any password is checked.
	yes := true
	for _, id := range []pgtype.UUID{{}, helper} {
		if _, err := s.Edit(ctx, owner, helper, id, UserInput{Username: "helper", DisplayName: "Helper", Role: "MEMBER", Password: "helper-passphrase2", InstanceAdmin: &yes, CurrentPassword: "helper-passphrase"}); !errors.Is(err, ErrAccess) {
			t.Errorf("member: %v", err)
		}
	}
}

// What was true before the lock may not be true inside it.
func TestConfirmationIsRepeatedInsideTheTransaction(t *testing.T) {
	ctx := context.Background()
	s, first := accountFixture(t)
	owner := parseTestID(first.ID)
	proved, err := s.Confirm(ctx, owner, owner, "garden-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err = stillConfirmed(ctx, tx, owner, owner, proved); err != nil {
		t.Fatalf("unchanged: %v", err)
	}
	if err = stillConfirmed(ctx, tx, owner, owner, ""); err == nil {
		t.Fatal("an edit that became a promotion went through unconfirmed")
	}
	if _, err = tx.Exec(ctx, "UPDATE owner SET password_hash='another' WHERE id=$1", owner); err != nil {
		t.Fatal(err)
	}
	if err = stillConfirmed(ctx, tx, owner, owner, proved); err == nil {
		t.Fatal("a password changed meanwhile still counted")
	}
}
