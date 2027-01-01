package identity

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"canopy/server/internal/platform"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/oauth2"
)

var ErrOIDC = errors.New("sign-in could not be verified; try again or use your password")

// ErrNeedsPassword stops an instance admin from closing their only way in.
var ErrNeedsPassword = fmt.Errorf("%w: set yourself a password first, or you could not sign in again", ErrInput)
var ErrScopes = fmt.Errorf("%w: enter the scopes as plain words separated by commas", ErrInput)
var ErrProviderName = errors.New("another provider has that name; choose another")
var ErrProviderGone = errors.New("this provider was removed; reload the page")
var ErrNotLinked = errors.New("this SSO identity is not linked; sign in with your password and connect it in Settings")

// OIDCSettings is a saved provider as admins see it.
type OIDCSettings struct {
	ID string `json:"id"`
	// Identifier is its name in links to start signing in.
	Identifier  string `json:"identifier"`
	DisplayName string `json:"displayName"`
	Issuer      string `json:"issuer"`
	ClientID    string `json:"clientId"`
	// HasSecret is false when the saved one cannot be read any more.
	HasSecret bool   `json:"hasSecret"`
	Scopes    string `json:"scopes"`
	Enabled   bool   `json:"enabled"`
	AutoJoin  bool   `json:"autoJoin"`
	Revision  int    `json:"revision"`
	// Connected counts the people connected to it, and Stranded those of them who
	// have no password and no other provider that is on.
	Connected int `json:"connected"`
	Stranded  int `json:"stranded"`
}
type OIDCInput struct {
	DisplayName  string `json:"displayName"`
	Issuer       string `json:"issuer"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	// Omitted keeps what a saved provider has.
	Scopes   *string `json:"scopes"`
	Enabled  bool    `json:"enabled"`
	AutoJoin bool    `json:"autoJoin"`
	Revision int     `json:"revision"`
	// CurrentPassword is the acting admin's own. See trustsAnew.
	CurrentPassword string `json:"currentPassword"`
}
type OIDC struct {
	Users     *Users
	PublicURL string
	box       *credentialBox
	Client    *http.Client
}

// maxProviderAnswer is far more than provider details or keys ever need.
const maxProviderAnswer = 1 << 20

// cappedTransport fails a read past the cap, so no address an admin types in can
// fill the server's memory.
type cappedTransport struct{ next http.RoundTripper }

func (t cappedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := t.next.RoundTrip(r)
	if err == nil {
		res.Body = http.MaxBytesReader(nil, res.Body, maxProviderAnswer)
	}
	return res, err
}

func NewOIDC(users *Users, keyPath, publicURL string) (*OIDC, error) {
	publicURL = strings.TrimSuffix(publicURL, "/")
	u, err := url.Parse(publicURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("CANOPY_PUBLIC_URL must be an HTTP or HTTPS origin")
	}
	box, err := loadCredentialBox(keyPath)
	if err != nil {
		return nil, err
	}
	return &OIDC{Users: users, PublicURL: publicURL, box: box, Client: &http.Client{Transport: cappedTransport{http.DefaultTransport}, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// Local HTTP deployments can keep using passwords. OIDC itself requires a secure
// public origin, except for loopback development.
func validOIDCURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return u.Scheme == "http" && (u.Hostname() == "localhost" || ip != nil && ip.IsLoopback())
}

// CallbackURL is the same for every provider: the pending sign-in says which
// one was started.
func (s *OIDC) CallbackURL() string { return s.PublicURL + "/api/auth/oidc/callback" }

const providerColumns = `p.id::text,p.identifier,p.display_name,p.issuer,p.client_id,p.secret,p.scopes,p.enabled,p.auto_join,p.revision,
 (SELECT count(*) FROM oidc_identities i WHERE i.provider_id=p.id AND i.issuer=p.issuer),
 (SELECT count(*) FROM oidc_identities i JOIN auth_users u ON u.id=i.user_id WHERE i.provider_id=p.id AND i.issuer=p.issuer
   AND NOT u.is_primary AND u.password_hash='' AND NOT EXISTS(SELECT 1 FROM oidc_identities j JOIN oidc_connections q
     ON q.id=j.provider_id AND q.issuer=j.issuer AND q.enabled WHERE j.user_id=u.id AND q.id<>p.id))`

func (s *OIDC) readProvider(row pgx.Row, owner pgtype.UUID) (out OIDCSettings, secret []byte, err error) {
	err = row.Scan(&out.ID, &out.Identifier, &out.DisplayName, &out.Issuer, &out.ClientID, &secret, &out.Scopes, &out.Enabled, &out.AutoJoin, &out.Revision, &out.Connected, &out.Stranded)
	out.HasSecret = err == nil && s.readable(secret, owner)
	return
}

// Providers lists them in the order they were added.
func (s *OIDC) Providers(ctx context.Context, owner pgtype.UUID) ([]OIDCSettings, error) {
	rows, err := s.Users.Pool.Query(ctx, "SELECT "+providerColumns+" FROM oidc_connections p WHERE p.owner_id=$1 ORDER BY p.created_at,p.id", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OIDCSettings{}
	for rows.Next() {
		p, _, err := s.readProvider(rows, owner)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// saved reads one, or reports ErrProviderGone.
func (s *OIDC) saved(ctx context.Context, owner, id pgtype.UUID) (OIDCSettings, []byte, error) {
	p, secret, err := s.readProvider(s.Users.Pool.QueryRow(ctx, "SELECT "+providerColumns+" FROM oidc_connections p WHERE p.owner_id=$1 AND p.id=$2", owner, id), owner)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrProviderGone
	}
	return p, secret, err
}

// Offered finds the provider behind a button on the sign-in page. Without an
// identifier, as in links from before there could be several, it is the first
// one that is on.
func (s *OIDC) Offered(ctx context.Context, owner pgtype.UUID, identifier string) (id pgtype.UUID, err error) {
	err = s.Users.Pool.QueryRow(ctx, "SELECT id FROM oidc_connections WHERE owner_id=$1 AND enabled AND ($2='' OR identifier=$2) ORDER BY created_at,id LIMIT 1", owner, identifier).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrOIDC
	}
	return
}

func (s *OIDC) readable(secret []byte, owner pgtype.UUID) bool {
	_, err := s.box.open(secret, uuidString(owner))
	return err == nil
}

// trustsAnew says whether saving in over old lets a provider, or a different
// one, vouch for people: whoever runs it could then sign in as an admin who is
// connected. Renaming, turning off and who may join as a user do not.
func trustsAnew(in OIDCInput, old OIDCSettings) bool {
	return old.Revision == 0 || in.Issuer != old.Issuer || in.ClientID != old.ClientID || in.ClientSecret != "" || in.Enabled && !old.Enabled
}

// lockAsAdmin takes the lock that every change of access shares and checks that
// actor may still manage sign-in.
func lockAsAdmin(ctx context.Context, tx pgx.Tx, owner, actor pgtype.UUID) error {
	if _, err := tx.Exec(ctx, "SELECT id FROM owner WHERE id=$1 FOR UPDATE", owner); err != nil {
		return err
	}
	var admin bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM auth_users WHERE id=$1 AND owner_id=$2 AND instance_admin AND NOT disabled)", actor, owner).Scan(&admin); err != nil {
		return err
	}
	if !admin {
		return ErrAccess
	}
	return nil
}

// otherWayIn says whether user can sign in through a provider besides except.
func (s *OIDC) otherWayIn(ctx context.Context, tx pgx.Tx, owner, user, except pgtype.UUID) (bool, error) {
	rows, err := tx.Query(ctx, `SELECT p.secret FROM oidc_identities i JOIN oidc_connections p ON p.id=i.provider_id AND p.issuer=i.issuer
 WHERE i.user_id=$1 AND p.enabled AND p.id<>$2`, user, except)
	if err != nil {
		return false, err
	}
	secrets, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	return slices.ContainsFunc(secrets, func(secret []byte) bool { return s.readable(secret, owner) }), err
}

// identifier names a new provider in links, after its button. It never changes.
func identifier(name string, taken []string) string {
	base := strings.Trim(notInIdentifier.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if base == "" {
		base = "sso"
	}
	out := base
	for n := 2; slices.Contains(taken, out); n++ {
		out = base + "-" + strconv.Itoa(n)
	}
	return out
}

var notInIdentifier = regexp.MustCompile(`[^a-z0-9]+`)

// Save changes the provider with this id, or adds one when id is not valid. The
// acting admin's own password comes first when trustsAnew.
func (s *OIDC) Save(ctx context.Context, owner, actor, id pgtype.UUID, in OIDCInput) (OIDCSettings, error) {
	in.Issuer = strings.TrimSpace(in.Issuer)
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	in.ClientID = strings.TrimSpace(in.ClientID)
	if !validOIDCURL(in.Issuer) || len(in.Issuer) > 2048 || len(in.DisplayName) == 0 || len(in.DisplayName) > 80 || len(in.ClientID) == 0 || len(in.ClientID) > 1024 || len(in.ClientSecret) > 8192 {
		return OIDCSettings{}, ErrInput
	}
	if in.Scopes != nil {
		scopes, ok := cleanScopes(*in.Scopes)
		if !ok || len(*in.Scopes) > maxScopes {
			return OIDCSettings{}, ErrScopes
		}
		in.Scopes = &scopes
	}
	if in.Enabled && !validOIDCURL(s.PublicURL) {
		return OIDCSettings{}, errors.New("configure CANOPY_PUBLIC_URL with HTTPS before enabling SSO")
	}
	me, err := s.Users.ByID(ctx, owner, actor)
	if err != nil {
		return OIDCSettings{}, err
	}
	if !me.InstanceAdmin || me.Disabled {
		return OIDCSettings{}, ErrAccess
	}
	var old OIDCSettings
	var secret []byte
	if id.Valid {
		if old, secret, err = s.saved(ctx, owner, id); err != nil {
			return OIDCSettings{}, err
		}
	}
	// A save in between raises the revision, which the transaction looks at again.
	if old.Revision != in.Revision {
		return OIDCSettings{}, ErrConflict
	}
	trusts, proved := trustsAnew(in, old), ""
	if trusts {
		if proved, err = s.Users.confirmAdmin(ctx, owner, actor, in.CurrentPassword); err != nil {
			return OIDCSettings{}, err
		}
	}
	tx, err := s.Users.Pool.Begin(ctx)
	if err != nil {
		return OIDCSettings{}, err
	}
	defer tx.Rollback(ctx)
	if err = lockAsAdmin(ctx, tx, owner, actor); err != nil {
		return OIDCSettings{}, err
	}
	if trusts {
		if err = stillConfirmed(ctx, tx, owner, actor, proved); err != nil {
			return OIDCSettings{}, err
		}
	}
	if !me.HasPassword && (!in.Enabled || in.Issuer != old.Issuer) {
		if other, err := s.otherWayIn(ctx, tx, owner, actor, id); err != nil {
			return OIDCSettings{}, err
		} else if !other {
			return OIDCSettings{}, ErrNeedsPassword
		}
	}
	if in.ClientSecret != "" {
		secret, err = s.box.seal(in.ClientSecret, uuidString(owner))
		if err != nil {
			return OIDCSettings{}, err
		}
	}
	if len(secret) == 0 || (in.ClientSecret == "" && (old.Issuer != in.Issuer || old.ClientID != in.ClientID || in.Enabled && !old.HasSecret)) {
		return OIDCSettings{}, errors.New("enter the client secret for this connection")
	}
	if id.Valid {
		err = tx.QueryRow(ctx, `UPDATE oidc_connections SET display_name=$3,issuer=$4,client_id=$5,secret=$6,enabled=$7,auto_join=$8,scopes=coalesce($9,scopes),revision=revision+1
 WHERE id=$1 AND owner_id=$2 AND revision=$10 RETURNING id`, id, owner, in.DisplayName, in.Issuer, in.ClientID, secret, in.Enabled, in.AutoJoin, in.Scopes, old.Revision).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			err = ErrConflict
		}
	} else {
		var taken []string
		if err = tx.QueryRow(ctx, "SELECT coalesce(array_agg(identifier),'{}') FROM oidc_connections WHERE owner_id=$1", owner).Scan(&taken); err != nil {
			return OIDCSettings{}, err
		}
		err = tx.QueryRow(ctx, `INSERT INTO oidc_connections(owner_id,identifier,display_name,issuer,client_id,secret,enabled,auto_join,scopes,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,coalesce($9,$10),clock_timestamp()) RETURNING id`,
			owner, identifier(in.DisplayName, taken), in.DisplayName, in.Issuer, in.ClientID, secret, in.Enabled, in.AutoJoin, in.Scopes, newProviderScopes).Scan(&id)
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		err = ErrProviderName
	}
	if err != nil {
		return OIDCSettings{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return OIDCSettings{}, err
	}
	out, _, err := s.saved(ctx, owner, id)
	return out, err
}

// config is a saved provider with its client secret, for signing in.
func (s *OIDC) config(ctx context.Context, owner, id pgtype.UUID) (OIDCSettings, string, error) {
	cfg, sealed, err := s.saved(ctx, owner, id)
	if err != nil {
		return cfg, "", ErrOIDC
	}
	secret, err := s.box.open(sealed, uuidString(owner))
	return cfg, secret, err
}
func usableProvider(p *oidc.Provider) bool {
	var metadata struct {
		JWKS string `json:"jwks_uri"`
	}
	ep := p.Endpoint()
	return p.Claims(&metadata) == nil && validOIDCURL(ep.AuthURL) && validOIDCURL(ep.TokenURL) && validOIDCURL(metadata.JWKS)
}
func (s *OIDC) provider(ctx context.Context, cfg OIDCSettings, secret string) (*oidc.Provider, oauth2.Config, error) {
	p, err := oidc.NewProvider(oidc.ClientContext(ctx, s.Client), cfg.Issuer)
	if err != nil {
		return nil, oauth2.Config{}, ErrOIDC
	}
	if !usableProvider(p) {
		return nil, oauth2.Config{}, ErrOIDC
	}
	return p, s.client(p, cfg, secret), nil
}
func (s *OIDC) client(p *oidc.Provider, cfg OIDCSettings, secret string) oauth2.Config {
	return oauth2.Config{ClientID: cfg.ClientID, ClientSecret: secret, RedirectURL: s.CallbackURL(), Endpoint: p.Endpoint(), Scopes: strings.Split(cfg.Scopes, ",")}
}

// discoveryProblem names the cause without repeating what the other server said.
func discoveryProblem(err error) string {
	var dns *net.DNSError
	var timeout net.Error
	var unknown x509.UnknownAuthorityError
	var host x509.HostnameError
	var expired x509.CertificateInvalidError
	switch text := err.Error(); {
	case errors.As(err, &dns):
		return "That address was not found. Check the host name in the issuer address."
	case errors.As(err, &unknown), errors.As(err, &host), errors.As(err, &expired):
		return "The provider’s HTTPS certificate is not trusted, has expired or is for another name."
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return "The provider did not answer in time. Check that Canopy’s server can reach it."
	case errors.Is(err, syscall.ECONNREFUSED):
		return "The connection was refused. Check the port and that the provider is running."
	case strings.Contains(text, "body too large"):
		return "That address answered with far more than provider details. Check the issuer address."
	case strings.Contains(text, "issuer did not match"), strings.Contains(text, "issuer URL provided to client"):
		return "The provider calls itself by another issuer address. Copy it exactly, including any slash at the end."
	case strings.HasPrefix(text, "404"):
		return "The server answered, but there is no provider at that address (404). Check the path."
	case len(text) > 3 && text[3] == ' ' && text[0] >= '3' && text[0] <= '5':
		return "The server answered with status " + text[:3] + " instead of its provider details."
	case strings.Contains(text, "failed to decode"):
		return "That address answered, but not as an OpenID Connect provider."
	}
	return "The provider could not be reached. Check the issuer address."
}
func (s *OIDC) Start(ctx context.Context, owner, provider, user, session pgtype.UUID) (authURL, state, browser string, err error) {
	return s.start(ctx, owner, provider, user, session, pgtype.UUID{})
}

// Link starts connecting the signed-in person's own account at a provider. Their
// password comes first: nothing is sent to the provider without it. The session
// that asked must still be open when they come back, and a new password, a role
// given by someone else or a disabled account closes it.
func (s *OIDC) Link(ctx context.Context, owner, provider, user, session pgtype.UUID, current string) (authURL, browser string, err error) {
	if _, err = s.Users.Confirm(ctx, owner, user, current); err != nil {
		return "", "", err
	}
	authURL, _, browser, err = s.Start(ctx, owner, provider, user, session)
	if err != nil {
		return "", "", fmt.Errorf("%w: %w", ErrOIDC, err)
	}
	return authURL, browser, nil
}

// StartInvite signs in someone new. Their invite is used up only once the
// provider has confirmed who they are.
func (s *OIDC) StartInvite(ctx context.Context, token string, provider pgtype.UUID) (authURL, state, browser string, err error) {
	id, owner, err := s.Users.invite(ctx, token)
	if err != nil {
		return "", "", "", err
	}
	return s.start(ctx, owner, provider, pgtype.UUID{}, pgtype.UUID{}, id)
}
func (s *OIDC) start(ctx context.Context, owner, provider, user, session, invite pgtype.UUID) (authURL, state, browser string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if !validOIDCURL(s.PublicURL) {
		err = ErrOIDC
		return
	}
	cfg, secret, err := s.config(ctx, owner, provider)
	if err != nil {
		return "", "", "", err
	}
	if !cfg.Enabled {
		return "", "", "", ErrOIDC
	}
	_, client, err := s.provider(ctx, cfg, secret)
	if err != nil {
		return "", "", "", err
	}
	state, err = randomToken(rand.Reader)
	if err != nil {
		return
	}
	browser, err = randomToken(rand.Reader)
	if err != nil {
		return
	}
	nonce, err := randomToken(rand.Reader)
	if err != nil {
		return
	}
	verifier := oauth2.GenerateVerifier()
	_, err = s.Users.Pool.Exec(ctx, "DELETE FROM oidc_attempts WHERE expires_at<now()")
	if err != nil {
		return
	}
	_, err = s.Users.Pool.Exec(ctx, `INSERT INTO oidc_attempts(state_hash,browser_hash,owner_id,user_id,session_id,nonce,verifier,revision,invite_id,provider_id,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,now()+interval '5 minutes')`, HashToken(state), HashToken(browser), owner, user, session, nonce, verifier, cfg.Revision, invite, provider)
	if err != nil {
		return
	}
	authURL = client.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
	return
}

// Finish completes what start began, with the provider it was started for and no
// other. issuer is who the answer says it is from, if it says. For a first sign-in whose username is taken
// here the error is a *ConnectOffer, or says why that account cannot be connected.
func (s *OIDC) Finish(ctx context.Context, state, browser, code, issuer string) (User, IssuedSession, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if state == "" || browser == "" || len(state) > 128 || len(browser) > 128 || len(code) > 8192 {
		return User{}, IssuedSession{}, false, ErrOIDC
	}
	var owner, provider, user, session, invite pgtype.UUID
	var nonce, verifier string
	var revision int
	err := s.Users.Pool.QueryRow(ctx, `DELETE FROM oidc_attempts WHERE state_hash=$1 AND browser_hash=$2 AND expires_at>now() RETURNING owner_id,user_id,session_id,nonce,verifier,revision,invite_id,provider_id`, HashToken(state), HashToken(browser)).Scan(&owner, &user, &session, &nonce, &verifier, &revision, &invite, &provider)
	if err != nil {
		return User{}, IssuedSession{}, false, ErrOIDC
	}
	if code == "" {
		return User{}, IssuedSession{}, false, ErrOIDC
	}
	cfg, secret, err := s.config(ctx, owner, provider)
	if err != nil || cfg.Revision != revision || issuer != "" && issuer != cfg.Issuer || !cfg.Enabled {
		return User{}, IssuedSession{}, false, ErrOIDC
	}
	p, client, err := s.provider(ctx, cfg, secret)
	if err != nil {
		return User{}, IssuedSession{}, false, ErrOIDC
	}
	token, err := client.Exchange(oidc.ClientContext(ctx, s.Client), code, oauth2.VerifierOption(verifier))
	if err != nil {
		return User{}, IssuedSession{}, false, ErrOIDC
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok {
		return User{}, IssuedSession{}, false, ErrOIDC
	}
	verified, err := p.Verifier(&oidc.Config{ClientID: cfg.ClientID}).Verify(oidc.ClientContext(ctx, s.Client), raw)
	if err != nil || verified.Subject == "" || subtle.ConstantTimeCompare([]byte(verified.Nonce), []byte(nonce)) != 1 {
		return User{}, IssuedSession{}, false, ErrOIDC
	}
	tx, err := s.Users.Pool.Begin(ctx)
	if err != nil {
		return User{}, IssuedSession{}, false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT id FROM owner WHERE id=$1 FOR UPDATE", owner); err != nil {
		return User{}, IssuedSession{}, false, err
	}
	var current int
	if err = tx.QueryRow(ctx, "SELECT revision FROM oidc_connections WHERE id=$1", provider).Scan(&current); err != nil || current != revision {
		return User{}, IssuedSession{}, false, ErrOIDC
	}
	linking := user.Valid
	if linking {
		var live bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sessions s JOIN auth_users u ON u.id=$3 AND u.owner_id=$2 WHERE s.id=$1 AND s.owner_id=$2 AND coalesce(s.user_id,s.owner_id)=u.id AND s.revoked_at IS NULL AND s.expires_at>now() AND coalesce(s.last_seen_at,s.created_at)>now()-interval '12 hours' AND NOT u.disabled)`, session, owner, user).Scan(&live)
		if err != nil || !live {
			return User{}, IssuedSession{}, false, ErrOIDC
		}
		var linked pgtype.UUID
		err = tx.QueryRow(ctx, "SELECT user_id FROM oidc_identities WHERE provider_id=$1 AND issuer=$2 AND subject=$3", provider, cfg.Issuer, verified.Subject).Scan(&linked)
		if errors.Is(err, pgx.ErrNoRows) {
			linked, err = user, connectIdentity(ctx, tx, provider, cfg.Issuer, verified.Subject, user, false)
		}
		if err != nil {
			return User{}, IssuedSession{}, false, err
		}
		if linked != user {
			return User{}, IssuedSession{}, false, ErrConflict
		}
	} else {
		err = tx.QueryRow(ctx, `UPDATE oidc_identities i SET last_used_at=now() FROM auth_users u
 WHERE u.id=i.user_id AND i.provider_id=$1 AND i.issuer=$2 AND i.subject=$3 AND u.owner_id=$4 AND NOT u.disabled RETURNING u.id`, provider, cfg.Issuer, verified.Subject, owner).Scan(&user)
		if errors.Is(err, pgx.ErrNoRows) {
			// A disabled identity is never silently replaced with a fresh account.
			var bound bool
			if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM oidc_identities WHERE provider_id=$1 AND issuer=$2 AND subject=$3)", provider, cfg.Issuer, verified.Subject).Scan(&bound); err != nil {
				return User{}, IssuedSession{}, false, err
			}
			if bound {
				return User{}, IssuedSession{}, false, ErrLinkDisabled
			}
			var claims struct {
				Name     string `json:"name"`
				Username string `json:"preferred_username"`
			}
			_ = verified.Claims(&claims)
			username := strings.ToLower(strings.TrimSpace(claims.Username))
			usable := usernamePattern.MatchString(username)
			if usable {
				// Comes before joining, so nobody gets a second account and an invite
				// is not spent on someone who has one.
				offer, err := offerConnect(ctx, tx, owner, provider, cfg.Issuer, verified.Subject, username, revision)
				if err == nil && offer != nil {
					if err = tx.Commit(ctx); err == nil {
						err = offer
					}
				}
				if err != nil {
					return User{}, IssuedSession{}, false, err
				}
			}
			role := "MEMBER"
			switch {
			case invite.Valid:
				if role, err = claimInvite(ctx, tx, invite); err != nil {
					return User{}, IssuedSession{}, false, err
				}
			case !cfg.AutoJoin:
				return User{}, IssuedSession{}, false, ErrNotLinked
			}
			user = platform.UUIDv4{}.New()
			name := strings.TrimSpace(claims.Name)
			if name == "" || len(name) > 160 {
				name = "Garden member"
			}
			// Their usual username when it is valid, so people can recognize them.
			if !usable {
				username = "sso-" + strings.ReplaceAll(uuidString(user), "-", "")
			}
			_, err = tx.Exec(ctx, "INSERT INTO auth_users(id,owner_id,username,display_name,role) VALUES($1,$2,$3,$4,$5)", user, owner, username, name, role)
			if err != nil {
				return User{}, IssuedSession{}, false, err
			}
			err = connectIdentity(ctx, tx, provider, cfg.Issuer, verified.Subject, user, true)
		}
		if err != nil {
			return User{}, IssuedSession{}, false, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return User{}, IssuedSession{}, false, err
	}
	if linking {
		u, err := s.Users.ByID(ctx, owner, user)
		return u, IssuedSession{}, err == nil, err
	}
	u, sess, err := s.Users.SignIn(ctx, owner, user)
	return u, sess, false, err
}

// connectIdentity connects user to a provider, in place of an earlier connection
// to it. used says that they signed in with it just now. The caller holds the
// owner row and knows that nobody has this subject.
func connectIdentity(ctx context.Context, tx pgx.Tx, provider pgtype.UUID, issuer, subject string, user pgtype.UUID, used bool) error {
	_, err := tx.Exec(ctx, `INSERT INTO oidc_identities(provider_id,issuer,subject,user_id,connected_at,last_used_at) VALUES($1,$2,$3,$4,now(),CASE WHEN $5 THEN now() END)
 ON CONFLICT(user_id,provider_id) DO UPDATE SET issuer=excluded.issuer,subject=excluded.subject,connected_at=excluded.connected_at,last_used_at=excluded.last_used_at`, provider, issuer, subject, user, used)
	return err
}

// Delete removes a provider with everyone's connection to it and all that was
// half-finished, which the database deletes along. Adding the same one again
// connects nobody. Accounts, passwords and open sessions stay.
func (s *OIDC) Delete(ctx context.Context, owner, actor, id pgtype.UUID) (name string, disconnected int, err error) {
	u, err := s.Users.ByID(ctx, owner, actor)
	if err != nil {
		return "", 0, err
	}
	tx, err := s.Users.Pool.Begin(ctx)
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback(ctx)
	if err = lockAsAdmin(ctx, tx, owner, actor); err != nil {
		return "", 0, err
	}
	if !u.HasPassword {
		if other, err := s.otherWayIn(ctx, tx, owner, actor, id); err != nil {
			return "", 0, err
		} else if !other {
			return "", 0, ErrNeedsPassword
		}
	}
	err = tx.QueryRow(ctx, `WITH gone AS (DELETE FROM oidc_connections WHERE id=$1 AND owner_id=$2 RETURNING id,display_name)
 SELECT display_name,(SELECT count(*) FROM oidc_identities i WHERE i.provider_id=gone.id) FROM gone`, id, owner).Scan(&name, &disconnected)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrProviderGone
	}
	if err != nil {
		return "", 0, err
	}
	return name, disconnected, tx.Commit(ctx)
}

// Unlink disconnects the signed-in person from one provider.
func (s *OIDC) Unlink(ctx context.Context, owner, provider, user pgtype.UUID, current string) error {
	if _, err := s.Users.Confirm(ctx, owner, user, current); err != nil {
		return err
	}
	tag, err := s.Users.Pool.Exec(ctx, "DELETE FROM oidc_identities WHERE user_id=$1 AND provider_id=$2", user, provider)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrDisconnectNotLinked
	}
	return err
}

// Reasons an admin cannot disconnect someone's single sign-on.
var (
	ErrDisconnectSelf       = errors.New("disconnect your own single sign-on under Settings > Account")
	ErrDisconnectNotLinked  = errors.New("this account is not connected to that provider")
	ErrDisconnectNoPassword = errors.New("set a password first, or they can’t get in")
)

// Disconnect removes someone else's connection to one provider and signs them out. Their
// invites and everything else stay, since what they may do has not changed.
func (s *OIDC) Disconnect(ctx context.Context, owner, actor, person, provider pgtype.UUID) error {
	if actor == person {
		return ErrDisconnectSelf
	}
	return s.Users.changePerson(ctx, owner, actor, person, func(tx pgx.Tx) error {
		var instanceAdmin, linked bool
		var hash string
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_users a WHERE a.id=$2 AND a.instance_admin),EXISTS(SELECT 1 FROM oidc_identities i WHERE i.user_id=u.id AND i.provider_id=$3),`+accountPassword+`
 FROM auth_users u JOIN owner o ON o.id=u.owner_id WHERE u.id=$1`, person, actor, provider).Scan(&instanceAdmin, &linked, &hash); err != nil {
			return err
		}
		switch {
		case !instanceAdmin:
			return ErrAccess
		case !linked:
			return ErrDisconnectNotLinked
		case hash == "":
			return ErrDisconnectNoPassword
		}
		if _, err := tx.Exec(ctx, "DELETE FROM oidc_identities WHERE user_id=$1 AND provider_id=$2", person, provider); err != nil {
			return err
		}
		if err := endConnecting(ctx, tx, person); err != nil {
			return err
		}
		return endSessions(ctx, tx, owner, person)
	})
}
