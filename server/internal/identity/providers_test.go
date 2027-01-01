package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	candb "canopy/server/db"
	dbgen "canopy/server/db/generated"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func addProvider(t *testing.T, s *OIDC, owner pgtype.UUID, name string, p *testIssuer) (OIDCSettings, pgtype.UUID) {
	t.Helper()
	saved, err := s.Save(context.Background(), owner, owner, pgtype.UUID{}, OIDCInput{DisplayName: name, Issuer: p.issuer(), ClientID: "canopy-client", ClientSecret: "private-client-secret", Enabled: true, AutoJoin: true, CurrentPassword: "garden-passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	return saved, parseTestID(saved.ID)
}

// through signs in with one provider from start to end.
func through(t *testing.T, s *OIDC, p *testIssuer, owner, provider pgtype.UUID) (User, error) {
	t.Helper()
	target, state, browser, err := s.Start(context.Background(), owner, provider, pgtype.UUID{}, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	u, _, _, err := s.Finish(context.Background(), state, browser, p.issue(target), "")
	return u, err
}

// A database from when there was one provider: connected people still get in,
// with the secret that was sealed then, and leftovers are gone.
func TestUpgradeToSeveralProviders(t *testing.T) {
	_, _ = testDB(t) // skips without a database
	ctx := context.Background()
	schema := fmt.Sprintf("providers_%d", time.Now().UnixNano())
	dsn := os.Getenv("PGTEST_DSN") + "&search_path=" + schema
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE SCHEMA " + schema)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		pool.Close()
	})
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	files, err := fs.Sub(candb.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	migrations, err := goose.NewProvider(goose.DialectPostgres, db, files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.UpTo(ctx, 32); err != nil {
		t.Fatal(err)
	}

	_, sm := newOwnerService(dbgen.New(pool), newFakeClock())
	users := NewUsers(pool, sm)
	users.Hasher = NewPasswordHasher(testParams)
	s, err := NewOIDC(users, filepath.Join(t.TempDir(), "oidc.key"), "http://localhost:7080")
	if err != nil {
		t.Fatal(err)
	}
	p := newTestIssuer(t)
	owner, member, left := uid(), uid(), uid()
	hash, err := users.Hasher.Hash(ctx, "garden-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := s.box.seal("private-client-secret", uuidString(owner))
	if err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO owner(id,password_hash) VALUES($1,$2)", owner, hash)
	for id, name := range map[pgtype.UUID]string{member: "member", left: "left"} {
		exec("INSERT INTO auth_users(id,owner_id,username,display_name,role) VALUES($1,$2,$3,$3,'MEMBER')", id, owner, name)
	}
	exec("INSERT INTO oidc_connections(owner_id,display_name,issuer,client_id,secret,enabled,scopes,revision) VALUES($1,'Home login',$2,'canopy-client',$3,true,'openid,email',4)", owner, p.issuer(), sealed)
	for subject, id := range map[string]pgtype.UUID{"owner-subject": owner, "member-subject": member} {
		exec("INSERT INTO oidc_identities(issuer,subject,user_id) VALUES($1,$2,$3)", p.issuer(), subject, id)
	}
	// Left behind by a provider that was removed.
	exec("INSERT INTO oidc_identities(issuer,subject,user_id) VALUES('https://gone.example.com','x',$1),('https://gone.example.com','y',$2)", member, left)
	exec("INSERT INTO oidc_attempts(state_hash,browser_hash,owner_id,nonce,verifier,revision,expires_at) VALUES('s','b',$1,'n','v',4,now()+interval '5 minutes')", owner)
	exec("INSERT INTO oidc_pending_links(browser_hash,owner_id,user_id,username,password_mark,issuer,subject,revision,expires_at) VALUES('b',$1,$2,'member','m',$3,'z',4,now()+interval '5 minutes')", owner, member, p.issuer())

	check := func() {
		t.Helper()
		all, err := s.Providers(ctx, owner)
		if err != nil || len(all) != 1 {
			t.Fatalf("%+v %v", all, err)
		}
		got := all[0]
		if got.DisplayName != "Home login" || got.Issuer != p.issuer() || got.Scopes != "openid,email" || !got.Enabled || got.AutoJoin || got.Revision != 4 || !got.HasSecret || got.Connected != 2 || got.Stranded != 1 {
			t.Fatalf("%+v", got)
		}
		var rows int
		if err = pool.QueryRow(ctx, "SELECT count(*) FROM oidc_identities").Scan(&rows); err != nil || rows != 2 {
			t.Fatalf("%d connections: %v", rows, err)
		}
		u, err := users.ByID(ctx, owner, member)
		if err != nil || len(u.Connections) != 1 || u.Connections[0].ConnectedAt != nil || u.Connections[0].LastUsedAt != nil {
			t.Fatalf("dates were made up: %+v %v", u.Connections, err)
		}
	}
	for range 2 {
		if _, err = migrations.Up(ctx); err != nil {
			t.Fatal(err)
		}
		check()
	}
	// Back and forth keeps them too.
	if _, err = migrations.DownTo(ctx, 32); err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.Up(ctx); err != nil {
		t.Fatal(err)
	}
	check()
	provider := onlyProvider(t, s, owner)
	for subject, id := range map[string]pgtype.UUID{"owner-subject": owner, "member-subject": member} {
		p.subject = subject
		if u, err := through(t, s, p, owner, provider); err != nil || parseTestID(u.ID) != id || len(u.Connections) != 1 || u.Connections[0].LastUsedAt == nil {
			t.Fatalf("%s cannot sign in any more: %+v %v", subject, u, err)
		}
	}
}

func TestSameSubjectAtTwoProvidersIsTwoPeople(t *testing.T) {
	s, first, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	second := newTestIssuer(t)
	one := onlyProvider(t, s, owner)
	_, two := addProvider(t, s, owner, "Second", second)
	// The same address with its own row is a provider of its own as well.
	_, three := addProvider(t, s, owner, "Third", first)
	a, err := through(t, s, first, owner, one)
	if err != nil {
		t.Fatal(err)
	}
	b, err := through(t, s, second, owner, two)
	if err != nil {
		t.Fatal(err)
	}
	c, err := through(t, s, first, owner, three)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID || a.ID == c.ID || b.ID == c.ID {
		t.Fatal("providers share an account")
	}
	if again, err := through(t, s, second, owner, two); err != nil || again.ID != b.ID {
		t.Fatalf("%+v %v", again, err)
	}

	// An answer from one cannot finish what was started with the other.
	target, state, browser, err := s.Start(ctx, owner, one, pgtype.UUID{}, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = s.Finish(ctx, state, browser, second.issue(target), ""); !errors.Is(err, ErrOIDC) {
		t.Fatalf("finished with the other provider's code: %v", err)
	}
	target, state, browser, err = s.Start(ctx, owner, one, pgtype.UUID{}, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = s.Finish(ctx, state, browser, first.issue(target), second.issuer()); !errors.Is(err, ErrOIDC) {
		t.Fatalf("finished although the answer names the other provider: %v", err)
	}
	target, state, browser, err = s.Start(ctx, owner, one, pgtype.UUID{}, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	if u, _, _, err := s.Finish(ctx, state, browser, first.issue(target), first.issuer()); err != nil || u.ID != a.ID {
		t.Fatalf("refused its own provider: %v", err)
	}
}

func TestRemovingAProviderForgetsEveryoneThere(t *testing.T) {
	s, first, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	one := onlyProvider(t, s, owner)
	second := newTestIssuer(t)
	kept, two := addProvider(t, s, owner, "Second", second)
	joined, err := through(t, s, first, owner, one)
	if err != nil {
		t.Fatal(err)
	}
	other, err := through(t, s, second, owner, two)
	if err != nil {
		t.Fatal(err)
	}
	_, local, err := s.Users.Login(ctx, "gardener", "garden-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	connect := func(p *testIssuer, provider pgtype.UUID, subject string) {
		t.Helper()
		p.subject = subject
		target, browser, err := s.Link(ctx, owner, provider, owner, local.Session.ID, "garden-passphrase")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, linked, err := s.Finish(ctx, stateOf(t, target), browser, p.issue(target), ""); err != nil || !linked {
			t.Fatalf("connect: %v", err)
		}
	}
	connect(first, one, "admin-1")
	connect(second, two, "admin-2")
	connect(second, two, "admin-3") // in place of admin-2
	me, err := s.Users.ByID(ctx, owner, owner)
	if err != nil || len(me.Connections) != 2 || me.Connections[0].Provider != "Test SSO" || me.Connections[1].Provider != "Second" || me.Connections[1].ConnectedAt == nil || me.Connections[1].LastUsedAt != nil {
		t.Fatalf("%+v %v", me.Connections, err)
	}
	all, err := s.Providers(ctx, owner)
	if err != nil || len(all) != 2 || all[0].Connected != 2 || all[0].Stranded != 1 || all[1].Connected != 2 || all[1].Stranded != 1 {
		t.Fatalf("%+v %v", all, err)
	}
	// One sign-in and one offer are halfway at each.
	for _, c := range []struct {
		provider pgtype.UUID
		p        *testIssuer
	}{{one, first}, {two, second}} {
		if _, _, _, err = s.Start(ctx, owner, c.provider, pgtype.UUID{}, pgtype.UUID{}); err != nil {
			t.Fatal(err)
		}
		if _, err = s.Users.Pool.Exec(ctx, `INSERT INTO oidc_pending_links(browser_hash,owner_id,user_id,username,password_mark,provider_id,issuer,subject,revision,expires_at)
 VALUES($1,$2,$2,'gardener','m',$3,$4,'halfway',1,now()+interval '5 minutes')`, uuidString(c.provider), owner, c.provider, c.p.issuer()); err != nil {
			t.Fatal(err)
		}
	}
	name, gone, err := s.Delete(ctx, owner, owner, one)
	if err != nil || name != "Test SSO" || gone != 2 {
		t.Fatalf("%q %d %v", name, gone, err)
	}
	for _, table := range []string{"oidc_connections", "oidc_attempts", "oidc_pending_links"} {
		var n int
		if err = s.Users.Pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: %d left, %v", table, n, err)
		}
	}
	if me, err = s.Users.ByID(ctx, owner, owner); err != nil || len(me.Connections) != 1 || me.Connections[0].ProviderID != kept.ID {
		t.Fatalf("the other connection: %+v %v", me.Connections, err)
	}
	if u, err := s.Users.ByID(ctx, owner, parseTestID(joined.ID)); err != nil || len(u.Connections) != 0 {
		t.Fatalf("the account went too, or kept its connection: %v", err)
	}
	if _, err = s.Users.Sessions.Verify(ctx, local.Token); err != nil {
		t.Fatalf("an open session ended: %v", err)
	}
	second.subject = "person-123"
	if u, err := through(t, s, second, owner, two); err != nil || u.ID != other.ID {
		t.Fatalf("the other provider: %v", err)
	}
	// The same provider again knows nobody.
	again, id := addProvider(t, s, owner, "Test SSO", first)
	if again.Connected != 0 || again.Identifier != "test-sso" {
		t.Fatalf("%+v", again)
	}
	first.subject = "person-123"
	if u, err := through(t, s, first, owner, id); err != nil || u.ID == joined.ID {
		t.Fatalf("adding it again connected someone: %v", err)
	}
	if _, _, err = s.Delete(ctx, owner, owner, one); !errors.Is(err, ErrProviderGone) {
		t.Fatalf("removed twice: %v", err)
	}
}

func TestProviderNamesAndIdentifiers(t *testing.T) {
	s, p, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	for name, want := range map[string]string{"Home login": "home-login", " Ünï! ": "n", "日本": "sso", "test sso": "test-sso-2"} {
		if got := identifier(name, []string{"test-sso"}); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
	a, id := addProvider(t, s, owner, "Test-SSO", p)
	if a.Identifier != "test-sso-2" {
		t.Fatalf("%+v", a)
	}
	in := OIDCInput{DisplayName: "TEST sso", Issuer: a.Issuer, ClientID: a.ClientID, Enabled: true, Revision: a.Revision}
	if _, err := s.Save(ctx, owner, owner, id, in); !errors.Is(err, ErrProviderName) {
		t.Fatalf("two buttons with one name: %v", err)
	}
	in.DisplayName = "Renamed"
	if b, err := s.Save(ctx, owner, owner, id, in); err != nil || b.Identifier != a.Identifier || b.Revision != 2 {
		t.Fatalf("%+v %v", b, err)
	}
	if _, err := s.Save(ctx, owner, owner, id, in); !errors.Is(err, ErrConflict) {
		t.Fatalf("an old form was saved: %v", err)
	}
	for identifier, want := range map[string]pgtype.UUID{"": onlyProvider(t, s, owner), "test-sso-2": id} {
		if got, err := s.Offered(ctx, owner, identifier); err != nil || got != want {
			t.Errorf("%q: %v", identifier, err)
		}
	}
	if _, err := s.Offered(ctx, owner, "nothing"); !errors.Is(err, ErrOIDC) {
		t.Fatal(err)
	}
	all, err := s.Providers(ctx, owner)
	if err != nil || !slices.EqualFunc(all, []string{"Test SSO", "Renamed"}, func(p OIDCSettings, name string) bool { return p.DisplayName == name }) {
		t.Fatalf("order: %+v %v", all, err)
	}
}

// Connections count only at the address they were made at.
func TestNewAddressConnectsEveryoneAgain(t *testing.T) {
	s, first, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	id := onlyProvider(t, s, owner)
	before, err := through(t, s, first, owner, id)
	if err != nil {
		t.Fatal(err)
	}
	moved := newTestIssuer(t)
	change := func(p *testIssuer) OIDCSettings {
		t.Helper()
		cfg, _ := firstProvider(ctx, s, owner)
		cfg, err := s.Save(ctx, owner, owner, id, OIDCInput{DisplayName: "Test SSO", Issuer: p.issuer(), ClientID: "canopy-client", ClientSecret: "private-client-secret", Enabled: true, AutoJoin: true, Revision: cfg.Revision, CurrentPassword: "garden-passphrase"})
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	if cfg := change(moved); cfg.Connected != 0 {
		t.Fatalf("%+v", cfg)
	}
	if u, err := s.Users.ByID(ctx, owner, parseTestID(before.ID)); err != nil || len(u.Connections) != 0 {
		t.Fatalf("still shown as connected: %v", err)
	}
	if u, err := through(t, s, moved, owner, id); err != nil || u.ID == before.ID {
		t.Fatalf("another address vouched for an old connection: %v", err)
	}
}

func TestAdminWithoutAPasswordKeepsOneWayIn(t *testing.T) {
	s, first, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	one := onlyProvider(t, s, owner)
	second := newTestIssuer(t)
	other, two := addProvider(t, s, owner, "Second", second)
	u, err := through(t, s, first, owner, one)
	if err != nil {
		t.Fatal(err)
	}
	actor := parseTestID(u.ID)
	if _, err = s.Users.Pool.Exec(ctx, "UPDATE auth_users SET instance_admin=true WHERE id=$1", actor); err != nil {
		t.Fatal(err)
	}
	off := func(id pgtype.UUID) error {
		cfg, _, err := s.saved(ctx, owner, id)
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.Save(ctx, owner, actor, id, OIDCInput{DisplayName: cfg.DisplayName, Issuer: cfg.Issuer, ClientID: cfg.ClientID, Revision: cfg.Revision})
		return err
	}
	if _, _, err = s.Delete(ctx, owner, actor, one); !errors.Is(err, ErrNeedsPassword) {
		t.Fatalf("removed their only way in: %v", err)
	}
	if err = off(one); !errors.Is(err, ErrNeedsPassword) {
		t.Fatalf("turned off their only way in: %v", err)
	}
	if err = off(two); err != nil {
		t.Fatalf("one they do not use: %v", err)
	}
	connect := "INSERT INTO oidc_identities(provider_id,issuer,subject,user_id) VALUES($1,$2,'them',$3)"
	if _, err = s.Users.Pool.Exec(ctx, connect, two, other.Issuer, actor); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Delete(ctx, owner, actor, one); !errors.Is(err, ErrNeedsPassword) {
		t.Fatalf("the other one is off: %v", err)
	}
	if _, err = s.Users.Pool.Exec(ctx, "UPDATE oidc_connections SET enabled=true WHERE id=$1", two); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Delete(ctx, owner, actor, one); err != nil {
		t.Fatalf("with another way in: %v", err)
	}
}

func TestDisconnectingLeavesTheOthers(t *testing.T) {
	s, _, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	one := onlyProvider(t, s, owner)
	_, two := addProvider(t, s, owner, "Second", newTestIssuer(t))
	_, helper := addUser(t, s.Users, admin, "helper", "MEMBER", false)
	connect := func(person pgtype.UUID) {
		t.Helper()
		if _, err := s.Users.Pool.Exec(ctx, "INSERT INTO oidc_identities(provider_id,issuer,subject,user_id) SELECT id,issuer,$1::uuid::text,$1::uuid FROM oidc_connections", person); err != nil {
			t.Fatal(err)
		}
	}
	connect(owner)
	connect(helper)
	left := func(person pgtype.UUID) []string {
		t.Helper()
		u, err := s.Users.ByID(ctx, owner, person)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, c := range u.Connections {
			names = append(names, c.Provider)
		}
		return names
	}
	if err := s.Unlink(ctx, owner, one, owner, "garden-passphrase"); err != nil {
		t.Fatal(err)
	}
	if err := s.Unlink(ctx, owner, one, owner, "garden-passphrase"); !errors.Is(err, ErrDisconnectNotLinked) {
		t.Fatalf("twice: %v", err)
	}
	if err := s.Disconnect(ctx, owner, owner, helper, two); err != nil {
		t.Fatal(err)
	}
	if mine, theirs := left(owner), left(helper); !slices.Equal(mine, []string{"Second"}) || !slices.Equal(theirs, []string{"Test SSO"}) {
		t.Fatalf("%v %v", mine, theirs)
	}
}
