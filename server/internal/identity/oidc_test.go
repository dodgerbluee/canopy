package identity

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/jackc/pgx/v5/pgtype"
)

type testCode struct{ nonce, challenge string }
type testIssuer struct {
	t       *testing.T
	srv     *httptest.Server
	key     *rsa.PrivateKey
	mu      sync.Mutex
	codes   map[string]testCode
	mode    string
	subject string
}

func newTestIssuer(t *testing.T) *testIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &testIssuer{t: t, key: key, codes: map[string]testCode{}, subject: "person-123"}
	p.srv = httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.srv.Close)
	return p
}
func (p *testIssuer) issuer() string { return p.srv.URL + "/realm/" }
func (p *testIssuer) issue(target string) string {
	p.t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		p.t.Fatal(err)
	}
	v := u.Query()
	if v.Get("code_challenge_method") != "S256" || v.Get("nonce") == "" || v.Get("state") == "" {
		p.t.Fatal("missing PKCE/state/nonce")
	}
	code, _ := randomToken(rand.Reader)
	p.mu.Lock()
	p.codes[code] = testCode{v.Get("nonce"), v.Get("code_challenge")}
	p.mu.Unlock()
	return code
}
func (p *testIssuer) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/realm/.well-known/openid-configuration":
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": p.issuer(), "authorization_endpoint": p.srv.URL + "/authorize", "token_endpoint": p.srv.URL + "/token", "jwks_uri": p.srv.URL + "/keys", "response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"}})
	case "/keys":
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &p.key.PublicKey, KeyID: "test", Use: "sig", Algorithm: "RS256"}}})
	case "/token":
		_ = r.ParseForm()
		id, secret, ok := r.BasicAuth()
		if !ok {
			id = r.Form.Get("client_id")
			secret = r.Form.Get("client_secret")
		}
		if id != "canopy-client" || secret != "private-client-secret" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
			return
		}
		p.mu.Lock()
		flow, ok := p.codes[r.Form.Get("code")]
		delete(p.codes, r.Form.Get("code"))
		mode, subject := p.mode, p.subject
		p.mu.Unlock()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !ok || flow.challenge != base64.RawURLEncoding.EncodeToString(sum[:]) {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		claims := map[string]any{"iss": p.issuer(), "aud": "canopy-client", "sub": subject, "nonce": flow.nonce, "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "name": "SSO gardener", "email": "gardener@example.com", "email_verified": true}
		switch mode {
		case "nonce":
			claims["nonce"] = "wrong"
		case "issuer":
			claims["iss"] = "https://attacker.invalid"
		case "audience":
			claims["aud"] = "another-client"
		case "expiry":
			claims["exp"] = time.Now().Add(-time.Hour).Unix()
		}
		key := p.key
		if mode == "signature" {
			key, _ = rsa.GenerateKey(rand.Reader, 2048)
		}
		signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "test"))
		if err != nil {
			http.Error(w, "signing failed", 500)
			return
		}
		data, _ := json.Marshal(claims)
		signed, _ := signer.Sign(data)
		token, _ := signed.CompactSerialize()
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "discarded-token", "token_type": "Bearer", "id_token": token, "expires_in": 3600})
	default:
		http.NotFound(w, r)
	}
}
func oidcFixture(t *testing.T, auto bool) (*OIDC, *testIssuer, User) {
	t.Helper()
	users, admin := accountFixture(t)
	p := newTestIssuer(t)
	s, err := NewOIDC(users, filepath.Join(t.TempDir(), "oidc.key"), "http://localhost:7080")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Save(context.Background(), parseTestID(admin.ID), parseTestID(admin.ID), pgtype.UUID{}, OIDCInput{DisplayName: "Test SSO", Issuer: p.issuer(), ClientID: "canopy-client", ClientSecret: "private-client-secret", Enabled: true, AutoJoin: auto, CurrentPassword: "garden-passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	return s, p, admin
}

// firstProvider is the zero value when there is none.
func firstProvider(ctx context.Context, s *OIDC, owner pgtype.UUID) (p OIDCSettings, err error) {
	all, err := s.Providers(ctx, owner)
	if len(all) > 0 {
		p = all[0]
	}
	return p, err
}
func onlyProvider(t *testing.T, s *OIDC, owner pgtype.UUID) pgtype.UUID {
	t.Helper()
	p, err := firstProvider(context.Background(), s, owner)
	if err != nil {
		t.Fatal(err)
	}
	return parseTestID(p.ID)
}
func beginOIDCTest(t *testing.T, s *OIDC, p *testIssuer, owner, user, session pgtype.UUID) (state, browser, code string) {
	t.Helper()
	target, state, browser, err := s.Start(context.Background(), owner, onlyProvider(t, s, owner), user, session)
	if err != nil {
		t.Fatal(err)
	}
	return state, browser, p.issue(target)
}
func TestOIDCExplicitLinkThenLogin(t *testing.T) {
	s, p, admin := oidcFixture(t, false)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	state, browser, code := beginOIDCTest(t, s, p, owner, pgtype.UUID{}, pgtype.UUID{})
	if _, _, _, err := s.Finish(ctx, state, browser, code, ""); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("unknown identity granted access: %v", err)
	}
	_, local, err := s.Users.Login(ctx, "gardener", "garden-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	state, browser, code = beginOIDCTest(t, s, p, owner, owner, local.Session.ID)
	u, _, linked, err := s.Finish(ctx, state, browser, code, "")
	if err != nil || !linked || u.ID != admin.ID {
		t.Fatalf("link: %+v %v %v", u, linked, err)
	}
	state, browser, code = beginOIDCTest(t, s, p, owner, pgtype.UUID{}, pgtype.UUID{})
	u, sess, linked, err := s.Finish(ctx, state, browser, code, "")
	if err != nil || linked || u.ID != admin.ID || sess.Token == "" {
		t.Fatalf("SSO login: %+v %v", u, err)
	}
	if _, _, _, err = s.Finish(ctx, state, browser, code, ""); !errors.Is(err, ErrOIDC) {
		t.Fatalf("callback replay accepted: %v", err)
	}
	if err = s.Unlink(ctx, owner, onlyProvider(t, s, owner), owner, "garden-passphrase"); err != nil {
		t.Fatal(err)
	}
}
func TestOIDCInviteLetsOneNewPersonInWithoutAutoJoin(t *testing.T) {
	s, p, admin := oidcFixture(t, false)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	_, token, err := s.Users.CreateInvite(ctx, owner, owner, "ADMIN")
	if err != nil {
		t.Fatal(err)
	}
	target, state, browser, err := s.StartInvite(ctx, token, onlyProvider(t, s, owner))
	if err != nil {
		t.Fatal(err)
	}
	// Going to the provider does not use the invite up; coming back does.
	if _, err = s.Users.InviteOffer(ctx, token); err != nil {
		t.Fatalf("invite spent before sign-in finished: %v", err)
	}
	u, sess, linked, err := s.Finish(ctx, state, browser, p.issue(target), "")
	if err != nil || linked || u.Role != "ADMIN" || u.InstanceAdmin || u.HasPassword || sess.Token == "" {
		t.Fatalf("join by invite: %+v %v", u, err)
	}
	if _, _, _, err = s.StartInvite(ctx, token, onlyProvider(t, s, owner)); !errors.Is(err, ErrInvite) {
		t.Fatalf("used invite started again: %v", err)
	}
	state, browser, code := beginOIDCTest(t, s, p, owner, pgtype.UUID{}, pgtype.UUID{})
	if again, _, _, err := s.Finish(ctx, state, browser, code, ""); err != nil || again.ID != u.ID {
		t.Fatalf("invited person could not sign in again: %+v %v", again, err)
	}
}
func TestOIDCSaveKeepsAnInstanceAdminWithoutAPasswordSignedIn(t *testing.T) {
	s, p, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	state, browser, code := beginOIDCTest(t, s, p, owner, pgtype.UUID{}, pgtype.UUID{})
	u, _, _, err := s.Finish(ctx, state, browser, code, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Users.Pool.Exec(ctx, "UPDATE auth_users SET instance_admin=true WHERE id=$1", u.ID); err != nil {
		t.Fatal(err)
	}
	cfg, err := firstProvider(ctx, s, owner)
	if err != nil {
		t.Fatal(err)
	}
	in := OIDCInput{DisplayName: cfg.DisplayName, Issuer: cfg.Issuer, ClientID: cfg.ClientID, Enabled: false, Revision: cfg.Revision}
	if _, err = s.Save(ctx, owner, parseTestID(u.ID), parseTestID(cfg.ID), in); !errors.Is(err, ErrInput) {
		t.Fatalf("locked themselves out: %v", err)
	}
	in.Enabled = true
	if _, err = s.Save(ctx, owner, parseTestID(u.ID), parseTestID(cfg.ID), in); err != nil {
		t.Fatalf("harmless change refused: %v", err)
	}
}

func TestOIDCAutoJoinMemberAndDisabledCannotRejoin(t *testing.T) {
	s, p, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	state, browser, code := beginOIDCTest(t, s, p, owner, pgtype.UUID{}, pgtype.UUID{})
	// A different browser cannot redeem the callback or consume the real attempt.
	if _, _, _, err := s.Finish(ctx, state, "other-browser", code, ""); !errors.Is(err, ErrOIDC) {
		t.Fatal("browser binding bypassed")
	}
	u, sess, _, err := s.Finish(ctx, state, browser, code, "")
	if err != nil || u.Role != "MEMBER" || u.HasPassword {
		t.Fatalf("auto join: %+v %v", u, err)
	}
	if _, err = s.Users.Edit(ctx, owner, owner, parseTestID(u.ID), UserInput{Username: u.Username, DisplayName: u.DisplayName, Role: "MEMBER", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Users.Sessions.Verify(ctx, sess.Token); !errors.Is(err, ErrSessionExpired) {
		t.Fatal("disabled SSO session survived")
	}
	state, browser, code = beginOIDCTest(t, s, p, owner, pgtype.UUID{}, pgtype.UUID{})
	if _, _, _, err = s.Finish(ctx, state, browser, code, ""); !errors.Is(err, ErrLinkDisabled) {
		t.Fatalf("disabled identity rejoined: %v", err)
	}
}
func TestOIDCRejectsInvalidVerifiedClaims(t *testing.T) {
	for _, mode := range []string{"nonce", "issuer", "audience", "expiry", "signature"} {
		t.Run(mode, func(t *testing.T) {
			s, p, admin := oidcFixture(t, true)
			p.mode = mode
			state, browser, code := beginOIDCTest(t, s, p, parseTestID(admin.ID), pgtype.UUID{}, pgtype.UUID{})
			if _, _, _, err := s.Finish(context.Background(), state, browser, code, ""); !errors.Is(err, ErrOIDC) {
				t.Fatalf("invalid %s accepted: %v", mode, err)
			}
			users, err := s.Users.List(context.Background(), parseTestID(admin.ID))
			if err != nil || len(users) != 1 {
				t.Fatal("invalid token created an account")
			}
		})
	}
}
func TestOIDCRejectsExpiredOrChangedAttemptsAndRevokedLink(t *testing.T) {
	s, p, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	state, browser, code := beginOIDCTest(t, s, p, owner, pgtype.UUID{}, pgtype.UUID{})
	if _, err := s.Users.Pool.Exec(ctx, "UPDATE oidc_attempts SET expires_at=now()-interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.Finish(ctx, state, browser, code, ""); !errors.Is(err, ErrOIDC) {
		t.Fatal("expired attempt accepted")
	}
	state, browser, code = beginOIDCTest(t, s, p, owner, pgtype.UUID{}, pgtype.UUID{})
	if _, err := s.Users.Pool.Exec(ctx, "UPDATE oidc_connections SET revision=revision+1"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.Finish(ctx, state, browser, code, ""); !errors.Is(err, ErrOIDC) {
		t.Fatal("stale configuration accepted")
	}
	_, local, err := s.Users.Login(ctx, "gardener", "garden-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	state, browser, code = beginOIDCTest(t, s, p, owner, owner, local.Session.ID)
	if err = s.Users.Sessions.Revoke(ctx, local.Session.ID, owner); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = s.Finish(ctx, state, browser, code, ""); !errors.Is(err, ErrOIDC) {
		t.Fatal("revoked link session accepted")
	}
}
func TestOIDCSecretEncryptedAndNeverReturned(t *testing.T) {
	s, _, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	var ciphertext []byte
	if err := s.Users.Pool.QueryRow(ctx, "SELECT secret FROM oidc_connections").Scan(&ciphertext); err != nil {
		t.Fatal(err)
	}
	if string(ciphertext) == "private-client-secret" {
		t.Fatal("plaintext client secret in DB")
	}
	cfg, err := firstProvider(ctx, s, owner)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(cfg)
	if !cfg.HasSecret || strings.Contains(string(data), "private-client-secret") {
		t.Fatal("bad public connection")
	}
	if check, err := s.Test(ctx, owner, onlyProvider(t, s, owner), nil); err != nil || check.Works == nil || !*check.Works {
		t.Fatalf("%+v %v", check, err)
	}
}

func TestOIDCRejectsBrokenPKCEAndDeniedFlowIsConsumed(t *testing.T) {
	s, p, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	state, browser, code := beginOIDCTest(t, s, p, owner, pgtype.UUID{}, pgtype.UUID{})
	if _, err := s.Users.Pool.Exec(ctx, "UPDATE oidc_attempts SET verifier='tampered-verifier' WHERE state_hash=$1", HashToken(state)); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.Finish(ctx, state, browser, code, ""); !errors.Is(err, ErrOIDC) {
		t.Fatal("invalid PKCE exchange accepted")
	}
	state, browser, code = beginOIDCTest(t, s, p, owner, pgtype.UUID{}, pgtype.UUID{})
	if _, _, _, err := s.Finish(ctx, state, browser, "", ""); !errors.Is(err, ErrOIDC) {
		t.Fatal("provider cancellation accepted")
	}
	if _, _, _, err := s.Finish(ctx, state, browser, code, ""); !errors.Is(err, ErrOIDC) {
		t.Fatal("cancelled attempt could be replayed")
	}
}

func TestOIDCTestNamesTheProblemWithoutSaving(t *testing.T) {
	s, first := accountFixture(t)
	ctx := context.Background()
	owner := parseTestID(first.ID)
	p := newTestIssuer(t)
	o, err := NewOIDC(s, filepath.Join(t.TempDir(), "oidc.key"), "http://localhost:7080")
	if err != nil {
		t.Fatal(err)
	}
	closed := httptest.NewServer(nil)
	closed.Close()
	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>private page</html>"))
	}))
	defer html.Close()
	secure := httptest.NewTLSServer(nil)
	defer secure.Close()
	for issuer, want := range map[string]string{
		p.issuer():                          "The address works. Enter the client ID and secret to check those too.",
		strings.TrimSuffix(p.issuer(), "/"): "another issuer address",
		p.srv.URL + "/nowhere":              "(404)",
		closed.URL:                          "refused",
		html.URL:                            "not as an OpenID Connect provider",
		secure.URL:                          "certificate",
		"http://auth.example.com":           "starting with https://",
	} {
		check, err := o.Test(ctx, owner, pgtype.UUID{}, &OIDCInput{Issuer: issuer, ClientID: "canopy"})
		if err != nil || (check.Works == nil) != (issuer == p.issuer()) || check.Works != nil && *check.Works || !strings.Contains(check.Reason, want) || strings.Contains(check.Reason, "private page") {
			t.Errorf("%s: %+v %v, want %q", issuer, check, err, want)
		}
	}
	if cfg, err := firstProvider(ctx, o, owner); err != nil || cfg.Revision != 0 {
		t.Fatalf("a test saved the draft: %+v %v", cfg, err)
	}
}

func TestConnectingAndDisconnectingNeedThePassword(t *testing.T) {
	s, p, admin := oidcFixture(t, false)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	_, local, err := s.Users.Login(ctx, "gardener", "garden-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []string{"", "wrong-passphrase"} {
		if _, _, err = s.Link(ctx, owner, onlyProvider(t, s, owner), owner, local.Session.ID, wrong); !errors.Is(err, ErrInvalidCredential) {
			t.Fatalf("started with %q: %v", wrong, err)
		}
	}
	var started int
	if err = s.Users.Pool.QueryRow(ctx, "SELECT count(*) FROM oidc_attempts").Scan(&started); err != nil || started != 0 {
		t.Fatalf("%d connections started without the password: %v", started, err)
	}
	target, browser, err := s.Link(ctx, owner, onlyProvider(t, s, owner), owner, local.Session.ID, "garden-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, linked, err := s.Finish(ctx, stateOf(t, target), browser, p.issue(target), ""); err != nil || !linked {
		t.Fatalf("connect: %v %v", linked, err)
	}
	for _, wrong := range []string{"", "wrong-passphrase"} {
		if err = s.Unlink(ctx, owner, onlyProvider(t, s, owner), owner, wrong); !errors.Is(err, ErrInvalidCredential) {
			t.Fatalf("disconnected with %q: %v", wrong, err)
		}
	}
	if u, err := s.Users.ByID(ctx, owner, owner); err != nil || len(u.Connections) != 1 {
		t.Fatalf("a refused disconnect removed the link: %v", err)
	}
	if err = s.Unlink(ctx, owner, onlyProvider(t, s, owner), owner, "garden-passphrase"); err != nil {
		t.Fatal(err)
	}
	if u, err := s.Users.ByID(ctx, owner, owner); err != nil || len(u.Connections) != 0 {
		t.Fatalf("still connected: %v", err)
	}
}

func stateOf(t *testing.T, target string) string {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("state")
}

// Someone who started connecting and then lost their session, or whose access
// changed, must not come back with a way in.
func TestPendingConnectionEndsWhenTheAccountChanges(t *testing.T) {
	s, p, admin := oidcFixture(t, false)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	_, helper := addUser(t, s.Users, admin, "helper", "MEMBER", false)
	keeper, keeperID := addUser(t, s.Users, admin, "keeper", "ADMIN", true)
	yes, no := true, false
	password := map[pgtype.UUID]string{helper: "helper-passphrase", keeperID: "keeper-passphrase"}
	name := map[pgtype.UUID]string{helper: "helper", keeperID: "keeper"}
	for _, c := range []struct {
		change string
		who    pgtype.UUID
		do     func() error
	}{
		{"nothing", helper, func() error { return nil }},
		{"own new password", helper, func() error {
			_, err := s.Users.ChangePassword(ctx, owner, helper, "helper-passphrase", "another-passphrase")
			password[helper] = "another-passphrase"
			return err
		}},
		{"role given by someone else", helper, func() error { return s.Users.SetRole(ctx, owner, owner, helper, "ADMIN") }},
		{"password set by an admin", helper, func() error {
			_, err := s.Users.Edit(ctx, owner, owner, helper, UserInput{Username: "helper", DisplayName: "helper", Role: "ADMIN", Password: "given-passphrase", CurrentPassword: "garden-passphrase"})
			password[helper] = "given-passphrase"
			return err
		}},
		{"password set by the operator", helper, func() error {
			password[helper] = "operator-passphrase"
			return s.Users.ResetPassword(ctx, "helper", "operator-passphrase")
		}},
		{"own role", keeperID, func() error { return s.Users.SetRole(ctx, owner, keeperID, keeperID, "MEMBER") }},
		{"own instance role", keeperID, func() error {
			_, err := s.Users.Edit(ctx, owner, keeperID, keeperID, UserInput{Username: "keeper", DisplayName: keeper.DisplayName, Role: "MEMBER", InstanceAdmin: &no})
			return err
		}},
		{"instance role given by someone else", keeperID, func() error {
			_, err := s.Users.Edit(ctx, owner, owner, keeperID, UserInput{Username: "keeper", DisplayName: keeper.DisplayName, Role: "MEMBER", InstanceAdmin: &yes, CurrentPassword: "garden-passphrase"})
			return err
		}},
		{"disabled", helper, func() error {
			_, err := s.Users.Edit(ctx, owner, owner, helper, UserInput{Username: "helper", DisplayName: "helper", Role: "ADMIN", Disabled: true})
			return err
		}},
	} {
		_, local, err := s.Users.Login(ctx, name[c.who], password[c.who])
		if err != nil {
			t.Fatalf("%s: %v", c.change, err)
		}
		target, browser, err := s.Link(ctx, owner, onlyProvider(t, s, owner), c.who, local.Session.ID, password[c.who])
		if err != nil {
			t.Fatalf("%s: %v", c.change, err)
		}
		if err = c.do(); err != nil {
			t.Fatalf("%s: %v", c.change, err)
		}
		_, _, linked, err := s.Finish(ctx, stateOf(t, target), browser, p.issue(target), "")
		if c.change == "nothing" {
			if err != nil || !linked {
				t.Fatalf("connecting does not work at all: %v", err)
			}
			if err = s.Unlink(ctx, owner, onlyProvider(t, s, owner), c.who, password[c.who]); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if !errors.Is(err, ErrOIDC) {
			t.Errorf("%s: the connection was still finished: %v", c.change, err)
		}
	}
}

func TestAccountWithoutAPasswordAsksAnAdmin(t *testing.T) {
	s, p, admin := oidcFixture(t, true)
	ctx := context.Background()
	owner := parseTestID(admin.ID)
	state, browser, code := beginOIDCTest(t, s, p, owner, pgtype.UUID{}, pgtype.UUID{})
	u, sess, _, err := s.Finish(ctx, state, browser, code, "")
	if err != nil || u.HasPassword {
		t.Fatalf("join: %+v %v", u, err)
	}
	id := parseTestID(u.ID)
	email := "someone@example.com"
	for name, try := range map[string]func() error{
		"username": func() error {
			_, err := s.Users.UpdateSelf(ctx, owner, id, SelfInput{Username: "taken-over", DisplayName: u.DisplayName})
			return err
		},
		"email": func() error {
			_, err := s.Users.UpdateSelf(ctx, owner, id, SelfInput{Username: u.Username, DisplayName: u.DisplayName, Email: &email, CurrentPassword: "guess"})
			return err
		},
		"delete": func() error { return s.Users.RemoveSelf(ctx, owner, id, "") },
		"connect": func() error {
			_, _, err := s.Link(ctx, owner, onlyProvider(t, s, owner), id, sess.Session.ID, "")
			return err
		},
		"disconnect": func() error { return s.Unlink(ctx, owner, onlyProvider(t, s, owner), id, "") },
	} {
		if err := try(); !errors.Is(err, ErrNoPassword) || !strings.Contains(err.Error(), "ask an instance admin") {
			t.Errorf("%s: %v", name, err)
		}
	}
	after, err := s.Users.UpdateSelf(ctx, owner, id, SelfInput{Username: u.Username, DisplayName: "New Name"})
	if err != nil || after.DisplayName != "New Name" || after.Username != u.Username || after.Email != "" || len(after.Connections) != 1 {
		t.Fatalf("name: %+v %v", after, err)
	}

	// Another instance admin, or the operator, opens the way.
	if _, err = s.Users.Edit(ctx, owner, owner, id, UserInput{Username: u.Username, DisplayName: "New Name", Role: "MEMBER", Password: "given-passphrase", CurrentPassword: "garden-passphrase"}); err != nil {
		t.Fatal(err)
	}
	if after, err = s.Users.UpdateSelf(ctx, owner, id, SelfInput{Username: "newcomer", DisplayName: "New Name", CurrentPassword: "given-passphrase"}); err != nil || after.Username != "newcomer" {
		t.Fatalf("with a password from an admin: %+v %v", after, err)
	}
	if _, err = s.Users.Pool.Exec(ctx, "UPDATE auth_users SET password_hash='',instance_admin=true WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	if err = s.Users.ResetPassword(ctx, "newcomer", "operator-passphrase"); err != nil {
		t.Fatal(err)
	}
	if err = s.Unlink(ctx, owner, onlyProvider(t, s, owner), id, "operator-passphrase"); err != nil {
		t.Fatalf("with a password from the operator: %v", err)
	}
	if _, _, err = s.Users.Login(ctx, "newcomer", "operator-passphrase"); err != nil {
		t.Fatal(err)
	}
}
