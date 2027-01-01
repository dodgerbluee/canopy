package identity

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func addUser(t *testing.T, s *Users, admin User, name, role string, instance bool) (User, pgtype.UUID) {
	t.Helper()
	owner := parseTestID(admin.ID)
	u, err := s.Edit(context.Background(), owner, owner, pgtype.UUID{}, UserInput{Username: name, DisplayName: name, Role: role, Password: name + "-passphrase", InstanceAdmin: &instance, CurrentPassword: "garden-passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	return u, parseTestID(u.ID)
}

func TestGardenAdminCannotReachInstancePowers(t *testing.T) {
	s, first := accountFixture(t)
	ctx := context.Background()
	owner := parseTestID(first.ID)
	if !first.InstanceAdmin {
		t.Fatal("the first account must manage the installation")
	}
	keeper, keeperID := addUser(t, s, first, "keeper", "ADMIN", false)
	_, helperID := addUser(t, s, first, "helper", "MEMBER", false)
	if keeper.InstanceAdmin {
		t.Fatal("garden administrator became instance administrator")
	}
	yes := true
	if _, err := s.Edit(ctx, owner, keeperID, keeperID, UserInput{Username: "keeper", DisplayName: "Keeper", Role: "ADMIN", InstanceAdmin: &yes}); !errors.Is(err, ErrAccess) {
		t.Fatalf("garden administrator promoted themselves: %v", err)
	}
	if err := s.SetRole(ctx, owner, keeperID, owner, "MEMBER"); !errors.Is(err, ErrProtected) {
		t.Fatalf("garden administrator demoted an instance administrator: %v", err)
	}
	if err := s.Remove(ctx, owner, keeperID, owner); !errors.Is(err, ErrProtected) {
		t.Fatalf("garden administrator removed an instance administrator: %v", err)
	}
	if err := s.SetRole(ctx, owner, helperID, keeperID, "MEMBER"); !errors.Is(err, ErrAccess) {
		t.Fatalf("member changed a role: %v", err)
	}
	if err := s.SetRole(ctx, owner, keeperID, helperID, "ADMIN"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, owner, keeperID, keeperID); !errors.Is(err, ErrInput) {
		t.Fatalf("removed themselves: %v", err)
	}
	// Omitting the flag keeps it; nobody may take away the last one.
	u, err := s.Edit(ctx, owner, owner, owner, UserInput{Username: "gardener", DisplayName: "Gardener", Role: "ADMIN"})
	if err != nil || !u.InstanceAdmin {
		t.Fatalf("omitted flag changed access: %+v %v", u, err)
	}
	no := false
	if _, err = s.Edit(ctx, owner, owner, owner, UserInput{Username: "gardener", DisplayName: "Gardener", Role: "ADMIN", InstanceAdmin: &no}); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("last instance administrator removed: %v", err)
	}
}

func TestRemoveDeletesAccountAndSessions(t *testing.T) {
	s, first := accountFixture(t)
	ctx := context.Background()
	owner := parseTestID(first.ID)
	_, helperID := addUser(t, s, first, "helper", "MEMBER", false)
	_, sess, err := s.Login(ctx, "helper", "helper-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Remove(ctx, owner, owner, helperID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Sessions.Verify(ctx, sess.Token); err == nil {
		t.Fatal("removed account kept its session")
	}
	_, secondID := addUser(t, s, first, "second", "ADMIN", true)
	if err = s.Remove(ctx, owner, secondID, owner); !errors.Is(err, ErrInput) {
		t.Fatalf("first account removed: %v", err)
	}
}

func TestInviteWorksOnceForTheRoleChosen(t *testing.T) {
	s, first := accountFixture(t)
	ctx := context.Background()
	owner := parseTestID(first.ID)
	_, helperID := addUser(t, s, first, "helper", "MEMBER", false)
	if _, _, err := s.CreateInvite(ctx, owner, helperID, "ADMIN"); !errors.Is(err, ErrAccess) {
		t.Fatalf("member invited someone: %v", err)
	}
	_, token, err := s.CreateInvite(ctx, owner, owner, "MEMBER")
	if err != nil {
		t.Fatal(err)
	}
	offer, err := s.InviteOffer(ctx, token)
	if err != nil || offer.GardenName != "My trees" || offer.Role != "MEMBER" || offer.InvitedBy != "gardener" {
		t.Fatalf("offer: %+v %v", offer, err)
	}
	// A taken username does not use the invite up.
	if _, _, err = s.AcceptInvite(ctx, token, UserInput{Username: "helper", Password: "guest-passphrase"}); !errors.Is(err, ErrUsername) {
		t.Fatalf("duplicate username: %v", err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 6)
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			u, sess, err := s.AcceptInvite(ctx, token, UserInput{Username: "guest-" + string(rune('a'+i)), Role: "ADMIN", Password: "guest-passphrase"})
			if err == nil && (u.Role != "MEMBER" || u.InstanceAdmin || sess.Token == "") {
				t.Errorf("invite gave more than offered: %+v", u)
			}
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	joined := 0
	for err := range results {
		if err == nil {
			joined++
		} else if !errors.Is(err, ErrInvite) {
			t.Fatalf("unexpected: %v", err)
		}
	}
	if joined != 1 {
		t.Fatalf("one invite let in %d people", joined)
	}
	if _, err = s.InviteOffer(ctx, token); !errors.Is(err, ErrInvite) {
		t.Fatal("used invite still opens")
	}
}

func TestInviteEndsWhenExpiredRevokedOrInviterLosesAccess(t *testing.T) {
	s, first := accountFixture(t)
	ctx := context.Background()
	owner := parseTestID(first.ID)
	_, keeperID := addUser(t, s, first, "keeper", "ADMIN", false)
	_, expired, err := s.CreateInvite(ctx, owner, owner, "MEMBER")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Pool.Exec(ctx, "UPDATE garden_invites SET expires_at=now()-interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	inv, revoked, err := s.CreateInvite(ctx, owner, owner, "MEMBER")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RevokeInvite(ctx, owner, parseTestID(inv.ID)); err != nil {
		t.Fatal(err)
	}
	_, orphan, err := s.CreateInvite(ctx, owner, keeperID, "ADMIN")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetRole(ctx, owner, owner, keeperID, "MEMBER"); err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"expired": expired, "revoked": revoked, "inviter demoted": orphan} {
		if _, _, err = s.AcceptInvite(ctx, token, UserInput{Username: "late", Password: "late-passphrase"}); !errors.Is(err, ErrInvite) {
			t.Fatalf("%s invite accepted: %v", name, err)
		}
	}
}

// Accepting looks at the maker again, and a handover leaves no invite behind.
func TestInviteNeedsAMakerWhoMayStillGiveIt(t *testing.T) {
	s, first := accountFixture(t)
	ctx := context.Background()
	owner := parseTestID(first.ID)
	_, keeper := addUser(t, s, first, "keeper", "ADMIN", false)
	late := UserInput{Username: "late", Password: "late-passphrase"}
	for name, change := range map[string]string{"demoted": "role='MEMBER'", "disabled": "disabled=true"} {
		_, token, err := s.CreateInvite(ctx, owner, keeper, "ADMIN")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.Pool.Exec(ctx, "UPDATE auth_users SET "+change+" WHERE id=$1", keeper); err != nil {
			t.Fatal(err)
		}
		if _, err = s.InviteOffer(ctx, token); !errors.Is(err, ErrInvite) {
			t.Fatalf("%s maker's invite opens: %v", name, err)
		}
		if _, _, err = s.AcceptInvite(ctx, token, late); !errors.Is(err, ErrInvite) {
			t.Fatalf("%s maker's invite works: %v", name, err)
		}
		if _, err = s.Pool.Exec(ctx, "UPDATE auth_users SET role='ADMIN',disabled=false WHERE id=$1", keeper); err != nil {
			t.Fatal(err)
		}
	}
	_, token, err := s.CreateInvite(ctx, owner, owner, "ADMIN")
	if err != nil {
		t.Fatal(err)
	}
	link, err := s.PrepareHandover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The first account keeps its id, so its old invites would work again.
	if _, _, err = s.RegisterExisting(ctx, link, SetupInput{Username: "new-owner", Password: "new-owner-password"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.AcceptInvite(ctx, token, late); !errors.Is(err, ErrInvite) {
		t.Fatalf("an invite outlived the handover: %v", err)
	}
}

func TestUpdateSelfNeedsPasswordForUsername(t *testing.T) {
	s, first := accountFixture(t)
	ctx := context.Background()
	id := parseTestID(first.ID)
	u, err := s.UpdateSelf(ctx, id, id, SelfInput{Username: "gardener", DisplayName: "New Name", CurrentPassword: ""})
	if err != nil || u.DisplayName != "New Name" {
		t.Fatalf("name: %+v %v", u, err)
	}
	if _, err = s.UpdateSelf(ctx, id, id, SelfInput{Username: "renamed", DisplayName: "New Name", CurrentPassword: "wrong"}); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("username changed without the password: %v", err)
	}
	if u, err = s.UpdateSelf(ctx, id, id, SelfInput{Username: "renamed", DisplayName: "New Name", CurrentPassword: "garden-passphrase"}); err != nil || u.Username != "renamed" {
		t.Fatalf("username: %+v %v", u, err)
	}
}

func TestAvatarIsRedrawnAndPrivateToTheGarden(t *testing.T) {
	s, first := accountFixture(t)
	ctx := context.Background()
	id := parseTestID(first.ID)
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 64, 64))); err != nil {
		t.Fatal(err)
	}
	upload := append(picture.Bytes(), []byte("hidden trailing data")...)
	u, err := s.SetAvatar(ctx, id, id, upload)
	if err != nil || u.Avatar == "" {
		t.Fatalf("save: %+v %v", u, err)
	}
	stored, err := s.Avatar(ctx, id, id)
	if err != nil || !bytes.HasPrefix(stored, []byte{0xff, 0xd8}) || bytes.Contains(stored, []byte("hidden")) {
		t.Fatal("avatar was not redrawn as JPEG")
	}
	if other, _ := s.Avatar(ctx, uid(), id); other != nil {
		t.Fatal("avatar visible from another garden")
	}
	var huge bytes.Buffer
	_ = png.Encode(&huge, image.NewGray(image.Rect(0, 0, maxAvatarPixels+1, 1)))
	for _, bad := range [][]byte{[]byte("<svg onload=alert(1)>"), huge.Bytes(), {}} {
		if _, err = s.SetAvatar(ctx, id, id, bad); !errors.Is(err, ErrInput) {
			t.Fatalf("accepted a bad picture: %v", err)
		}
	}
	if u, err = s.SetAvatar(ctx, id, id, nil); err != nil || u.Avatar != "" {
		t.Fatalf("remove: %+v %v", u, err)
	}
}

func TestAccessChangesEndThatPersonsSessions(t *testing.T) {
	s, first := accountFixture(t)
	ctx := context.Background()
	owner := parseTestID(first.ID)
	_, helperID := addUser(t, s, first, "helper", "MEMBER", false)
	yes := true
	open := func() string {
		t.Helper()
		_, sess, err := s.Login(ctx, "helper", "helper-passphrase")
		if err != nil {
			t.Fatal(err)
		}
		return sess.Token
	}
	for name, change := range map[string]struct {
		do   func() error
		ends bool
	}{
		"1 same role": {func() error { return s.SetRole(ctx, owner, owner, helperID, "MEMBER") }, false},
		"2 role":      {func() error { return s.SetRole(ctx, owner, owner, helperID, "ADMIN") }, true},
		"3 own role":  {func() error { return s.SetRole(ctx, owner, helperID, helperID, "MEMBER") }, false},
		"4 rename": {func() error {
			_, err := s.Edit(ctx, owner, owner, helperID, UserInput{Username: "helper", DisplayName: "Renamed", Role: "MEMBER"})
			return err
		}, false},
		"5 instance admin": {func() error {
			_, err := s.Edit(ctx, owner, owner, helperID, UserInput{Username: "helper", DisplayName: "Helper", Role: "MEMBER", InstanceAdmin: &yes, CurrentPassword: "garden-passphrase"})
			return err
		}, true},
	} {
		// Every case starts from a plain member.
		no := false
		if _, err := s.Edit(ctx, owner, owner, helperID, UserInput{Username: "helper", DisplayName: "Helper", Role: "MEMBER", InstanceAdmin: &no}); err != nil {
			t.Fatal(err)
		}
		if name == "3 own role" {
			if err := s.SetRole(ctx, owner, owner, helperID, "ADMIN"); err != nil {
				t.Fatal(err)
			}
		}
		token := open()
		if err := change.do(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := s.Sessions.Verify(ctx, token); (err != nil) != change.ends {
			t.Errorf("%s: session ended=%v, want %v", name, err != nil, change.ends)
		}
	}
}

func TestEmailIsOptionalAndNeedsThePassword(t *testing.T) {
	s, first := accountFixture(t)
	ctx := context.Background()
	owner := parseTestID(first.ID)
	mail := func(v string) *string { return &v }
	in := SelfInput{Username: first.Username, DisplayName: "Gardener", Email: mail("gardener@example.com")}
	if _, err := s.UpdateSelf(ctx, owner, owner, in); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("email changed without the password: %v", err)
	}
	in.CurrentPassword = "garden-passphrase"
	if u, err := s.UpdateSelf(ctx, owner, owner, in); err != nil || u.Email != "gardener@example.com" {
		t.Fatalf("%+v %v", u, err)
	}
	// A client that does not know about email keeps it.
	if u, err := s.UpdateSelf(ctx, owner, owner, SelfInput{Username: first.Username, DisplayName: "New name"}); err != nil || u.Email != "gardener@example.com" {
		t.Fatalf("%+v %v", u, err)
	}
	for _, bad := range []string{"nope", "Name <a@example.com>", "a@"} {
		in.Email = mail(bad)
		if _, err := s.UpdateSelf(ctx, owner, owner, in); !errors.Is(err, ErrInput) {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}
	in.Email = mail("")
	if u, err := s.UpdateSelf(ctx, owner, owner, in); err != nil || u.Email != "" {
		t.Fatalf("%+v %v", u, err)
	}
	// Two people may share one address, and it signs nobody in.
	helper, helperID := addUser(t, s, first, "helper", "MEMBER", false)
	for _, id := range []pgtype.UUID{owner, helperID} {
		name := helper.Username
		role := "MEMBER"
		if id == owner {
			name, role = first.Username, "ADMIN"
		}
		if u, err := s.Edit(ctx, owner, owner, id, UserInput{Username: name, DisplayName: name, Role: role, Email: mail("home@example.com")}); err != nil || u.Email != "home@example.com" {
			t.Fatalf("%+v %v", u, err)
		}
	}
	if _, _, err := s.Login(ctx, "home@example.com", "garden-passphrase"); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("signed in by email: %v", err)
	}
}

func TestRemoveSelfAndResetPassword(t *testing.T) {
	s, first := accountFixture(t)
	ctx := context.Background()
	owner := parseTestID(first.ID)
	if err := s.RemoveSelf(ctx, owner, owner, "garden-passphrase"); !errors.Is(err, ErrInput) {
		t.Fatalf("the garden's own account was removed: %v", err)
	}
	_, helperID := addUser(t, s, first, "helper", "MEMBER", false)
	if err := s.RemoveSelf(ctx, owner, helperID, "wrong-passphrase"); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("removed without the password: %v", err)
	}
	if err := s.RemoveSelf(ctx, owner, helperID, "helper-passphrase"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Login(ctx, "helper", "helper-passphrase"); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("removed account signed in: %v", err)
	}
	// The last person in charge stays, even when they are not the first account.
	_, keeperID := addUser(t, s, first, "keeper", "ADMIN", true)
	no := false
	if _, err := s.Edit(ctx, owner, keeperID, owner, UserInput{Username: first.Username, DisplayName: "First", Role: "MEMBER", InstanceAdmin: &no}); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveSelf(ctx, owner, keeperID, "keeper-passphrase"); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("last admin removed: %v", err)
	}
	// The operator can let either kind of account back in.
	for _, name := range []string{"keeper", first.Username} {
		if err := s.ResetPassword(ctx, name, "a-new-passphrase"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Login(ctx, name, "a-new-passphrase"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := s.ResetPassword(ctx, "nobody", "a-new-passphrase"); !errors.Is(err, ErrNoUser) {
		t.Fatalf("unknown account: %v", err)
	}
}
