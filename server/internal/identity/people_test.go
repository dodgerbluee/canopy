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
	u, err := s.Edit(context.Background(), owner, owner, pgtype.UUID{}, UserInput{Username: name, DisplayName: name, Role: role, Password: name + "-passphrase", InstanceAdmin: &instance})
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
	if err != nil || offer.GardenName != "My trees" || offer.Role != "MEMBER" || offer.InvitedBy != "Gardener" {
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

func TestUpdateSelfNeedsPasswordForUsername(t *testing.T) {
	s, first := accountFixture(t)
	ctx := context.Background()
	id := parseTestID(first.ID)
	u, err := s.UpdateSelf(ctx, id, id, "gardener", "New Name", "")
	if err != nil || u.DisplayName != "New Name" {
		t.Fatalf("name: %+v %v", u, err)
	}
	if _, err = s.UpdateSelf(ctx, id, id, "renamed", "New Name", "wrong"); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("username changed without the password: %v", err)
	}
	if u, err = s.UpdateSelf(ctx, id, id, "renamed", "New Name", "garden-passphrase"); err != nil || u.Username != "renamed" {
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
