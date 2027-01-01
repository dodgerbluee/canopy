package identity

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Someone who signs in through the provider for the first time may already have
// an account here under the same username. Only that account's password connects
// the two: a matching name proves nothing, and a second account would split them.

// ConnectOffer is returned by Finish instead of a session. Token belongs in the
// browser that signed in; it is the only thing that can use the offer.
type ConnectOffer struct{ Token string }

func (*ConnectOffer) Error() string { return "an account with this username already exists" }

// Reasons the matching account cannot be connected with a password.
var (
	ErrLinkDisabled   = errors.New("that account is disabled; ask an admin to enable it")
	ErrLinkNoPassword = errors.New("that account has no password to confirm with; ask an admin to set one")
	ErrLinkTaken      = errors.New("that account is already connected to another single sign-on account; ask an admin for help")
	ErrConnectGone    = errors.New("connecting has expired or was already used")
)

// ConnectLifetime is how long an offer waits for the password.
const ConnectLifetime = "10 minutes"

const accountPassword = "CASE WHEN u.is_primary THEN o.password_hash ELSE u.password_hash END"

// offerConnect answers a first sign-in whose username is taken. nil means nobody
// here has that name. The caller holds the owner row and commits.
func offerConnect(ctx context.Context, tx pgx.Tx, owner, provider pgtype.UUID, issuer, subject, username string, revision int) (*ConnectOffer, error) {
	var user pgtype.UUID
	var disabled, linked bool
	var hash string
	err := tx.QueryRow(ctx, "SELECT u.id,u.disabled,"+accountPassword+`,EXISTS(SELECT 1 FROM oidc_identities i WHERE i.user_id=u.id AND i.provider_id=$2 AND i.issuer=$3)
 FROM auth_users u JOIN owner o ON o.id=u.owner_id WHERE u.username=$1`, username, provider, issuer).Scan(&user, &disabled, &hash, &linked)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	case disabled:
		return nil, ErrLinkDisabled
	case linked:
		return nil, ErrLinkTaken
	case hash == "":
		return nil, ErrLinkNoPassword
	}
	token, err := randomToken(rand.Reader)
	if err != nil {
		return nil, err
	}
	// The newest sign-in replaces an earlier one, so these cannot pile up.
	if _, err = tx.Exec(ctx, "DELETE FROM oidc_pending_links WHERE expires_at<now() OR (provider_id=$1 AND subject=$2)", provider, subject); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO oidc_pending_links(browser_hash,owner_id,user_id,username,password_mark,issuer,subject,revision,provider_id,expires_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,now()+$10::interval)`, HashToken(token), owner, user, username, HashToken(hash), issuer, subject, revision, provider, ConnectLifetime)
	return &ConnectOffer{Token: token}, err
}

// Connection is an offer as its browser sees it.
type Connection struct {
	Username string `json:"username"`
	Provider string `json:"provider"`

	owner, user, provider pgtype.UUID
	hash                  string
	issuer, subject       string
}
type rowReader interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// connection finds an offer that still holds: the account has the same name and
// password, is enabled, neither it nor the identity is connected at this provider,
// and the provider has not changed.
func connection(ctx context.Context, db rowReader, token string) (c Connection, err error) {
	if token == "" || len(token) > 128 {
		return c, ErrConnectGone
	}
	var mark string
	err = db.QueryRow(ctx, "SELECT l.owner_id,l.user_id,l.username,l.provider_id,l.issuer,l.subject,l.password_mark,p.display_name,"+accountPassword+`
 FROM oidc_pending_links l JOIN owner o ON o.id=l.owner_id JOIN auth_users u ON u.id=l.user_id AND u.username=l.username AND NOT u.disabled
 JOIN oidc_connections p ON p.id=l.provider_id AND p.revision=l.revision AND p.enabled
 WHERE l.browser_hash=$1 AND l.expires_at>now() AND NOT EXISTS(SELECT 1 FROM oidc_identities i WHERE i.provider_id=p.id AND i.issuer=l.issuer AND (i.user_id=u.id OR i.subject=l.subject))`, HashToken(token)).
		Scan(&c.owner, &c.user, &c.Username, &c.provider, &c.issuer, &c.subject, &mark, &c.Provider, &c.hash)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (c.hash == "" || HashToken(c.hash) != mark) {
		return Connection{}, ErrConnectGone
	}
	return c, err
}

// Pending shows the offer this browser holds.
func (s *OIDC) Pending(ctx context.Context, token string) (Connection, error) {
	return connection(ctx, s.Users.Pool, token)
}

// Connect links the provider's identity to the account and signs in, if password
// is the account's. A wrong one leaves the offer open; callers limit the tries.
func (s *OIDC) Connect(ctx context.Context, token, password string) (User, IssuedSession, error) {
	c, err := s.Pending(ctx, token)
	if err != nil {
		return User{}, IssuedSession{}, err
	}
	// Checking can wait for its turn, so it comes before the transaction, which
	// then looks at everything again.
	if err = VerifyPassword(ctx, c.hash, password); err != nil {
		return User{}, IssuedSession{}, err
	}
	tx, err := s.Users.Pool.Begin(ctx)
	if err != nil {
		return User{}, IssuedSession{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT id FROM owner WHERE id=$1 FOR UPDATE", c.owner); err != nil {
		return User{}, IssuedSession{}, err
	}
	now, err := connection(ctx, tx, token)
	if err == nil && now.hash != c.hash {
		err = ErrConnectGone
	}
	if err != nil {
		return User{}, IssuedSession{}, err
	}
	if _, err = tx.Exec(ctx, "DELETE FROM oidc_pending_links WHERE (user_id=$1 AND provider_id=$2) OR browser_hash=$3", c.user, c.provider, HashToken(token)); err != nil {
		return User{}, IssuedSession{}, err
	}
	if err = connectIdentity(ctx, tx, c.provider, c.issuer, c.subject, c.user, true); err != nil {
		return User{}, IssuedSession{}, fmt.Errorf("connect: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return User{}, IssuedSession{}, err
	}
	return s.Users.SignIn(ctx, c.owner, c.user)
}

// CancelConnect forgets the offer this browser holds.
func (s *OIDC) CancelConnect(ctx context.Context, token string) error {
	_, err := s.Users.Pool.Exec(ctx, "DELETE FROM oidc_pending_links WHERE browser_hash=$1", HashToken(token))
	return err
}
