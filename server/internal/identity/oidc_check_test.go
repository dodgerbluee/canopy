package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	candb "canopy/server/db"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestCleanScopes(t *testing.T) {
	for text, want := range map[string]string{
		"":                        "openid",
		"profile, email":          "openid,profile,email",
		"email,openid,,email":     "openid,email",
		"profile groups":          "openid,profile,groups",
		"api://trees/read,a:b.c ": "openid,api://trees/read,a:b.c",
	} {
		if got, ok := cleanScopes(text); !ok || got != want {
			t.Errorf("%q: got %q %v, want %q", text, got, ok, want)
		}
	}
	for _, text := range []string{`pro"file`, `pro\file`, "profilé", "a\nb", "a\x00"} {
		if got, ok := cleanScopes(text); ok {
			t.Errorf("%q was accepted as %q", text, got)
		}
	}
}

// What Canopy asked for before scopes could be chosen stays what it asks for.
func TestScopesUpgradeKeepsASavedProvider(t *testing.T) {
	s, _, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	before, err := s.Settings(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	migration, err := candb.Migrations.ReadFile("migrations/00032_oidc_scopes.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, down, _ := strings.Cut(string(migration), "-- +goose Down")
	for _, step := range []string{down, up} {
		if _, err = s.Users.Pool.Exec(ctx, step); err != nil {
			t.Fatal(err)
		}
	}
	after, err := s.Settings(ctx, owner)
	if err != nil || after != before || after.Scopes != "openid,profile,email" {
		t.Fatalf("upgrade changed %+v to %+v: %v", before, after, err)
	}
}

func TestScopesAreSavedAndSent(t *testing.T) {
	s, p, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	sent := func() string {
		t.Helper()
		target, _, _, err := s.Start(ctx, owner, pgtype.UUID{}, pgtype.UUID{})
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(target)
		return u.Query().Get("scope")
	}
	save := func(scopes *string) error {
		cfg, err := s.Settings(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		// Changing them needs no password.
		_, err = s.Save(ctx, owner, owner, OIDCInput{DisplayName: "Test SSO", Issuer: p.issuer(), ClientID: "canopy-client", Enabled: true, AutoJoin: true, Revision: cfg.Revision, Scopes: scopes})
		return err
	}
	if got := sent(); got != "openid profile email" {
		t.Fatalf("a new provider is asked for %q", got)
	}
	chosen, bad, long := "email, groups", `bad"scope`, strings.Repeat("a", maxScopes+1)
	if err := save(&chosen); err != nil {
		t.Fatal(err)
	}
	if err := save(nil); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{bad, long} {
		if err := save(&text); !errors.Is(err, ErrScopes) {
			t.Fatalf("%.20q: %v", text, err)
		}
	}
	if got := sent(); got != "openid email groups" {
		t.Fatalf("asked for %q", got)
	}
}

// answering is a provider whose token address gives answer. It counts requests
// that carried the saved secret.
func answering(t *testing.T, answer http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var held atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		at := "http://" + r.Host
		if r.URL.Path == "/.well-known/openid-configuration" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"issuer": at, "authorization_endpoint": at + "/authorize", "token_endpoint": at + "/token", "jwks_uri": at + "/keys"})
			return
		}
		if _, secret, _ := r.BasicAuth(); secret == "saved-secret" || r.PostFormValue("client_secret") == "saved-secret" {
			held.Add(1)
		}
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &held
}

func TestTestChecksTheClientToo(t *testing.T) {
	users, admin := accountFixture(t)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	s, err := NewOIDC(users, filepath.Join(t.TempDir(), "oidc.key"), "http://localhost:7080")
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := s.box.seal("saved-secret", uuidString(owner))
	if err != nil {
		t.Fatal(err)
	}
	say := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	refuse := func(status int, code string) http.HandlerFunc { return say(status, `{"error":"`+code+`"}`) }
	// It knows client and saved-secret, and only takes them in the given way.
	strict := func(header bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			id, secret, ok := r.BasicAuth()
			if !header {
				id, secret, ok = r.PostFormValue("client_id"), r.PostFormValue("client_secret"), true
			}
			if ok && id == "client" && secret == "saved-secret" {
				refuse(400, "invalid_grant")(w, r)
				return
			}
			refuse(401, "invalid_client")(w, r)
		}
	}
	elsewhere, caught := answering(t, refuse(400, "invalid_grant"))
	yes, no := true, false
	same := &OIDCInput{ClientID: "client"}
	for name, c := range map[string]struct {
		answer http.HandlerFunc
		draft  *OIDCInput
		works  *bool
		reason string
	}{
		"saved":                       {strict(true), nil, &yes, ""},
		"saved secret in the header":  {strict(true), same, &yes, ""},
		"saved secret in the form":    {strict(false), same, &yes, ""},
		"typed wrong secret":          {strict(true), &OIDCInput{ClientID: "client", ClientSecret: "wrong"}, &no, "does not accept"},
		"other client, blank secret":  {strict(true), &OIDCInput{ClientID: "other"}, nil, "Enter the client ID and secret"},
		"client may not do this":      {refuse(400, "unauthorized_client"), same, &no, "does not accept"},
		"401 without a code":          {say(401, ""), same, &no, "does not accept"},
		"another complaint":           {refuse(400, "invalid_request"), same, nil, "“invalid_request”"},
		"broken":                      {say(500, ""), same, &no, "status 500"},
		"accepts anything":            {say(200, `{"access_token":"x"}`), same, &no, "does not exist"},
		"not a token answer":          {say(200, `{}`), same, &no, "makes no sense"},
		"hangs up":                    {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, same, &no, "did not answer"},
		"sends the secret on":         {func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, elsewhere.URL+"/token", 307) }, same, &no, "status 307"},
		"changed address, no secret":  {strict(true), &OIDCInput{Issuer: elsewhere.URL, ClientID: "client"}, nil, "Enter the client ID and secret"},
		"changed address, own secret": {strict(true), &OIDCInput{Issuer: elsewhere.URL, ClientID: "client", ClientSecret: "typed"}, &yes, ""},
	} {
		t.Run(name, func(t *testing.T) {
			provider, held := answering(t, c.answer)
			if _, err := users.Pool.Exec(ctx, `INSERT INTO oidc_connections(owner_id,display_name,issuer,client_id,secret,enabled) VALUES($1,'SSO',$2,'client',$3,true)
 ON CONFLICT(owner_id) DO UPDATE SET issuer=$2,secret=$3`, owner, provider.URL, sealed); err != nil {
				t.Fatal(err)
			}
			draft := c.draft
			if draft != nil && draft.Issuer == "" {
				typed := *draft
				typed.Issuer = provider.URL
				draft = &typed
			}
			got, err := s.Test(ctx, owner, draft)
			if err != nil || (got.Works == nil) != (c.works == nil) || got.Works != nil && *got.Works != *c.works || !strings.Contains(got.Reason, c.reason) || (got.Reason == "") != (c.reason == "") {
				t.Fatalf("%+v %v", got, err)
			}
			if c.draft != nil && c.draft.Issuer != "" && held.Load() != 0 {
				t.Fatal("the saved address was asked")
			}
		})
	}
	if n := caught.Load(); n != 0 {
		t.Fatalf("the saved secret went to another address %d times", n)
	}

	// A lost key file leaves a secret that cannot be read.
	if _, err := users.Pool.Exec(ctx, "UPDATE oidc_connections SET secret='lost'"); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.Settings(ctx, owner)
	if err != nil || cfg.HasSecret || cfg.Revision == 0 {
		t.Fatalf("%+v %v", cfg, err)
	}
	for _, draft := range []*OIDCInput{nil, {Issuer: cfg.Issuer, ClientID: cfg.ClientID}} {
		if got, err := s.Test(ctx, owner, draft); err != nil || got.Works == nil || *got.Works || !strings.Contains(got.Reason, "can’t be read any more") {
			t.Fatalf("%+v %v", got, err)
		}
	}
	in := OIDCInput{DisplayName: "SSO", Issuer: cfg.Issuer, ClientID: cfg.ClientID, Enabled: true, Revision: cfg.Revision}
	if _, err = s.Save(ctx, owner, owner, in); err == nil {
		t.Fatal("saved as on with a secret that cannot be read")
	}
	in.Enabled = false
	if _, err = s.Save(ctx, owner, owner, in); err != nil {
		t.Fatalf("could not be turned off: %v", err)
	}
}

func TestAdminDisconnects(t *testing.T) {
	s, _, admin := oidcFixture(t, false)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	_, helper := addUser(t, s.Users, admin, "helper", "ADMIN", false)
	_, other := addUser(t, s.Users, admin, "other", "ADMIN", false)
	_, bare := addUser(t, s.Users, admin, "bare", "MEMBER", false)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.Users.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for subject, id := range map[string]pgtype.UUID{"one": owner, "two": helper, "three": bare} {
		exec("INSERT INTO oidc_identities(issuer,subject,user_id) VALUES('https://id.example.com',$1,$2)", subject, id)
	}
	exec("UPDATE auth_users SET password_hash='' WHERE id=$1", bare)
	_, phone, err := s.Users.Login(ctx, "helper", "helper-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	_, theirs, err := s.Users.Login(ctx, "other", "other-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	for id, session := range map[pgtype.UUID]pgtype.UUID{helper: phone.Session.ID, other: theirs.Session.ID} {
		exec("INSERT INTO oidc_attempts(state_hash,browser_hash,owner_id,user_id,session_id,nonce,verifier,revision,expires_at) VALUES($1,'b',$2,$3,$4,'n','v',1,now()+interval '5 minutes')", uuidString(id), owner, id, session)
		exec("INSERT INTO oidc_pending_links(browser_hash,owner_id,user_id,username,password_mark,issuer,subject,revision,expires_at) VALUES($1,$2,$3,'x','m','https://id.example.com',$1,1,now()+interval '5 minutes')", uuidString(id), owner, id)
	}
	if _, _, err = s.Users.CreateInvite(ctx, owner, helper, "MEMBER"); err != nil {
		t.Fatal(err)
	}
	count := func(table string) (n int) {
		t.Helper()
		where := ""
		if table == "sessions" {
			where = " WHERE revoked_at IS NULL"
		}
		if err := s.Users.Pool.QueryRow(ctx, "SELECT count(*) FROM "+table+where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}
	state := func() [5]int {
		return [5]int{count("oidc_identities"), count("oidc_attempts"), count("oidc_pending_links"), count("sessions"), count("garden_invites")}
	}
	before := state()
	for _, c := range []struct {
		actor, person pgtype.UUID
		want          error
	}{
		{owner, owner, ErrDisconnectSelf},
		{owner, other, ErrDisconnectNotLinked},
		{owner, bare, ErrDisconnectNoPassword},
		{owner, uid(), ErrConflict},
		{other, helper, ErrAccess}, // a garden admin only
		{other, owner, ErrProtected},
	} {
		if err := s.Disconnect(ctx, owner, c.actor, c.person); !errors.Is(err, c.want) {
			t.Errorf("got %v, want %v", err, c.want)
		}
	}
	if got := state(); got != before {
		t.Fatalf("a refusal changed %v to %v", before, got)
	}
	if err = s.Disconnect(ctx, owner, owner, helper); err != nil {
		t.Fatal(err)
	}
	want := before
	for i := range 4 {
		want[i]--
	}
	if got := state(); got != want {
		t.Fatalf("from %v to %v, want %v", before, got, want)
	}
	if _, err = s.Users.Sessions.Verify(ctx, phone.Token); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("still signed in: %v", err)
	}
	if u, _, err := s.Users.Login(ctx, "helper", "helper-passphrase"); err != nil || u.OIDCLinked {
		t.Fatalf("with the password: %+v %v", u, err)
	}
}
