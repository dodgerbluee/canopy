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
	"strings"
	"syscall"
	"time"

	"canopy/server/internal/platform"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/oauth2"
)

var ErrOIDC = errors.New("sign-in could not be verified; try again or use your password")

// ErrNeedsPassword stops an instance admin from closing their only way in.
var ErrNeedsPassword = fmt.Errorf("%w: set yourself a password first, or you could not sign in again", ErrInput)
var ErrScopes = fmt.Errorf("%w: enter the scopes as plain words separated by commas", ErrInput)
var ErrNotLinked = errors.New("this SSO identity is not linked; sign in with your password and connect it in Settings")

type OIDCSettings struct {
	DisplayName string `json:"displayName"`
	Issuer      string `json:"issuer"`
	ClientID    string `json:"clientId"`
	// HasSecret is false when the saved one cannot be read any more.
	HasSecret   bool   `json:"hasSecret"`
	Scopes      string `json:"scopes"`
	Enabled     bool   `json:"enabled"`
	AutoJoin    bool   `json:"autoJoin"`
	Revision    int    `json:"revision"`
	CallbackURL string `json:"callbackUrl"`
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
func (s *OIDC) callback() string { return s.PublicURL + "/api/auth/oidc/callback" }
func (s *OIDC) Settings(ctx context.Context, owner pgtype.UUID) (out OIDCSettings, err error) {
	out.CallbackURL = s.callback()
	out.Scopes = newProviderScopes
	var secret []byte
	err = s.Users.Pool.QueryRow(ctx, `SELECT display_name,issuer,client_id,secret,scopes,enabled,auto_join,revision FROM oidc_connections WHERE owner_id=$1`, owner).Scan(&out.DisplayName, &out.Issuer, &out.ClientID, &secret, &out.Scopes, &out.Enabled, &out.AutoJoin, &out.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	out.HasSecret = s.readable(secret, owner)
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

// Save adds or changes the provider. The acting admin's own password comes
// first when trustsAnew.
func (s *OIDC) Save(ctx context.Context, owner, actor pgtype.UUID, in OIDCInput) (OIDCSettings, error) {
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
	old, err := s.Settings(ctx, owner)
	if err != nil {
		return OIDCSettings{}, err
	}
	proved := ""
	if trustsAnew(in, old) {
		if proved, err = s.Users.confirmAdmin(ctx, owner, actor, in.CurrentPassword); err != nil {
			return OIDCSettings{}, err
		}
	}
	tx, err := s.Users.Pool.Begin(ctx)
	if err != nil {
		return OIDCSettings{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT id FROM owner WHERE id=$1 FOR UPDATE", owner); err != nil {
		return OIDCSettings{}, err
	}
	var admin bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM auth_users WHERE id=$1 AND owner_id=$2 AND instance_admin AND NOT disabled)", actor, owner).Scan(&admin); err != nil {
		return OIDCSettings{}, err
	}
	if !admin {
		return OIDCSettings{}, ErrAccess
	}
	var secret []byte
	var revision int
	var oldIssuer, oldClient string
	var wasEnabled bool
	err = tx.QueryRow(ctx, "SELECT secret,revision,issuer,client_id,enabled FROM oidc_connections WHERE owner_id=$1", owner).Scan(&secret, &revision, &oldIssuer, &oldClient, &wasEnabled)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return OIDCSettings{}, err
	}
	if revision != in.Revision {
		return OIDCSettings{}, ErrConflict
	}
	if trustsAnew(in, OIDCSettings{Revision: revision, Issuer: oldIssuer, ClientID: oldClient, Enabled: wasEnabled}) {
		if err = stillConfirmed(ctx, tx, owner, actor, proved); err != nil {
			return OIDCSettings{}, err
		}
	}
	if !me.HasPassword && (!in.Enabled || in.Issuer != oldIssuer) {
		return OIDCSettings{}, ErrNeedsPassword
	}
	if in.ClientSecret != "" {
		secret, err = s.box.seal(in.ClientSecret, uuidString(owner))
		if err != nil {
			return OIDCSettings{}, err
		}
	}
	if len(secret) == 0 || (in.ClientSecret == "" && revision > 0 && (oldIssuer != in.Issuer || oldClient != in.ClientID || in.Enabled && !s.readable(secret, owner))) {
		return OIDCSettings{}, errors.New("enter the client secret for this connection")
	}
	_, err = tx.Exec(ctx, `INSERT INTO oidc_connections(owner_id,display_name,issuer,client_id,secret,enabled,auto_join,scopes) VALUES($1,$2,$3,$4,$5,$6,$7,coalesce($8,$9))
 ON CONFLICT(owner_id) DO UPDATE SET display_name=$2,issuer=$3,client_id=$4,secret=$5,enabled=$6,auto_join=$7,scopes=coalesce($8,oidc_connections.scopes),revision=oidc_connections.revision+1`, owner, in.DisplayName, in.Issuer, in.ClientID, secret, in.Enabled, in.AutoJoin, in.Scopes, newProviderScopes)
	if err != nil {
		return OIDCSettings{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return OIDCSettings{}, err
	}
	return s.Settings(ctx, owner)
}
func (s *OIDC) config(ctx context.Context, owner pgtype.UUID) (OIDCSettings, string, error) {
	cfg, err := s.Settings(ctx, owner)
	if err != nil || cfg.Revision == 0 {
		return cfg, "", ErrOIDC
	}
	var enc []byte
	if err = s.Users.Pool.QueryRow(ctx, "SELECT secret FROM oidc_connections WHERE owner_id=$1 AND revision=$2", owner, cfg.Revision).Scan(&enc); err != nil {
		return cfg, "", ErrOIDC
	}
	secret, err := s.box.open(enc, uuidString(owner))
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
	return oauth2.Config{ClientID: cfg.ClientID, ClientSecret: secret, RedirectURL: s.callback(), Endpoint: p.Endpoint(), Scopes: strings.Split(cfg.Scopes, ",")}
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
func (s *OIDC) Start(ctx context.Context, owner, user, session pgtype.UUID) (authURL, state, browser string, err error) {
	return s.start(ctx, owner, user, session, pgtype.UUID{})
}

// Link starts connecting the signed-in person's own provider account. Their
// password comes first: nothing is sent to the provider without it. The session
// that asked must still be open when they come back, and a new password, a role
// given by someone else or a disabled account closes it.
func (s *OIDC) Link(ctx context.Context, owner, user, session pgtype.UUID, current string) (authURL, browser string, err error) {
	if _, err = s.Users.Confirm(ctx, owner, user, current); err != nil {
		return "", "", err
	}
	authURL, _, browser, err = s.Start(ctx, owner, user, session)
	if err != nil {
		return "", "", fmt.Errorf("%w: %w", ErrOIDC, err)
	}
	return authURL, browser, nil
}

// StartInvite signs in someone new. Their invite is used up only once the
// provider has confirmed who they are.
func (s *OIDC) StartInvite(ctx context.Context, token string) (authURL, state, browser string, err error) {
	id, owner, err := s.Users.invite(ctx, token)
	if err != nil {
		return "", "", "", err
	}
	return s.start(ctx, owner, pgtype.UUID{}, pgtype.UUID{}, id)
}
func (s *OIDC) start(ctx context.Context, owner, user, session, invite pgtype.UUID) (authURL, state, browser string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if !validOIDCURL(s.PublicURL) {
		err = ErrOIDC
		return
	}
	cfg, secret, err := s.config(ctx, owner)
	if err != nil {
		return "", "", "", err
	}
	if !user.Valid && !cfg.Enabled {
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
	_, err = s.Users.Pool.Exec(ctx, `INSERT INTO oidc_attempts(state_hash,browser_hash,owner_id,user_id,session_id,nonce,verifier,revision,invite_id,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,now()+interval '5 minutes')`, HashToken(state), HashToken(browser), owner, user, session, nonce, verifier, cfg.Revision, invite)
	if err != nil {
		return
	}
	authURL = client.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
	return
}

// Finish completes what start began. For a first sign-in whose username is taken
// here the error is a *ConnectOffer, or says why that account cannot be connected.
func (s *OIDC) Finish(ctx context.Context, state, browser, code string) (User, IssuedSession, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if state == "" || browser == "" || len(state) > 128 || len(browser) > 128 || len(code) > 8192 {
		return User{}, IssuedSession{}, false, ErrOIDC
	}
	var owner, user, session, invite pgtype.UUID
	var nonce, verifier string
	var revision int
	err := s.Users.Pool.QueryRow(ctx, `DELETE FROM oidc_attempts WHERE state_hash=$1 AND browser_hash=$2 AND expires_at>now() RETURNING owner_id,user_id,session_id,nonce,verifier,revision,invite_id`, HashToken(state), HashToken(browser)).Scan(&owner, &user, &session, &nonce, &verifier, &revision, &invite)
	if err != nil {
		return User{}, IssuedSession{}, false, ErrOIDC
	}
	if code == "" {
		return User{}, IssuedSession{}, false, ErrOIDC
	}
	cfg, secret, err := s.config(ctx, owner)
	if err != nil || cfg.Revision != revision || (!user.Valid && !cfg.Enabled) {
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
	if err = tx.QueryRow(ctx, "SELECT revision FROM oidc_connections WHERE owner_id=$1", owner).Scan(&current); err != nil || current != revision {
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
		err = tx.QueryRow(ctx, "SELECT user_id FROM oidc_identities WHERE issuer=$1 AND subject=$2", cfg.Issuer, verified.Subject).Scan(&linked)
		if err == nil && linked != user {
			return User{}, IssuedSession{}, false, ErrConflict
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return User{}, IssuedSession{}, false, err
		}
		err = tx.QueryRow(ctx, `INSERT INTO oidc_identities(issuer,subject,user_id) VALUES($1,$2,$3)
 ON CONFLICT(issuer,subject) DO UPDATE SET user_id=oidc_identities.user_id
 WHERE oidc_identities.user_id=EXCLUDED.user_id RETURNING user_id`, cfg.Issuer, verified.Subject, user).Scan(&linked)
		if err != nil || linked != user {
			return User{}, IssuedSession{}, false, ErrConflict
		}
	} else {
		err = tx.QueryRow(ctx, "SELECT u.id FROM oidc_identities i JOIN auth_users u ON u.id=i.user_id WHERE i.issuer=$1 AND i.subject=$2 AND u.owner_id=$3 AND NOT u.disabled", cfg.Issuer, verified.Subject, owner).Scan(&user)
		if errors.Is(err, pgx.ErrNoRows) {
			// A disabled identity is never silently replaced with a fresh account.
			var bound bool
			if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM oidc_identities WHERE issuer=$1 AND subject=$2)", cfg.Issuer, verified.Subject).Scan(&bound); err != nil {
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
				offer, err := offerConnect(ctx, tx, owner, cfg.Issuer, verified.Subject, username, revision)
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
			_, err = tx.Exec(ctx, "INSERT INTO oidc_identities(issuer,subject,user_id) VALUES($1,$2,$3)", cfg.Issuer, verified.Subject, user)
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

// Delete forgets the provider. People keep their accounts and their link, so
// adding the same provider again lets them back in.
func (s *OIDC) Delete(ctx context.Context, owner, actor pgtype.UUID) error {
	u, err := s.Users.ByID(ctx, owner, actor)
	if err != nil {
		return err
	}
	if !u.InstanceAdmin || u.Disabled {
		return ErrAccess
	}
	if !u.HasPassword {
		return ErrNeedsPassword
	}
	_, err = s.Users.Pool.Exec(ctx, "DELETE FROM oidc_connections WHERE owner_id=$1", owner)
	return err
}
func (s *OIDC) Unlink(ctx context.Context, owner, user pgtype.UUID, current string) error {
	if _, err := s.Users.Confirm(ctx, owner, user, current); err != nil {
		return err
	}
	_, err := s.Users.Pool.Exec(ctx, "DELETE FROM oidc_identities WHERE user_id=$1", user)
	return err
}

// Reasons an admin cannot disconnect someone's single sign-on.
var (
	ErrDisconnectSelf       = errors.New("disconnect your own single sign-on under Settings > Account")
	ErrDisconnectNotLinked  = errors.New("this account is not connected to single sign-on")
	ErrDisconnectNoPassword = errors.New("set a password first, or they can’t get in")
)

// Disconnect removes someone else's single sign-on and signs them out. Their
// invites and everything else stay, since what they may do has not changed.
func (s *OIDC) Disconnect(ctx context.Context, owner, actor, person pgtype.UUID) error {
	if actor == person {
		return ErrDisconnectSelf
	}
	return s.Users.changePerson(ctx, owner, actor, person, func(tx pgx.Tx) error {
		var instanceAdmin, linked bool
		var hash string
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_users a WHERE a.id=$2 AND a.instance_admin),EXISTS(SELECT 1 FROM oidc_identities i WHERE i.user_id=u.id),`+accountPassword+`
 FROM auth_users u JOIN owner o ON o.id=u.owner_id WHERE u.id=$1`, person, actor).Scan(&instanceAdmin, &linked, &hash); err != nil {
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
		if _, err := tx.Exec(ctx, "DELETE FROM oidc_identities WHERE user_id=$1", person); err != nil {
			return err
		}
		if err := endConnecting(ctx, tx, person); err != nil {
			return err
		}
		return endSessions(ctx, tx, owner, person)
	})
}
