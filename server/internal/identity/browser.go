package identity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	dbgen "canopy/server/db/generated"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// A browser that signed in to an account before keeps a mark that says so. Its
// password tries are counted apart from everyone else's, so a stranger who
// keeps guessing at the account cannot keep its owner out. The mark opens
// nothing: the password is still needed.

// BrowserLifetime is how long a browser is remembered after it was last used.
const BrowserLifetime = 90 * 24 * time.Hour

// StrangerTurns is how many sign-ins from unknown browsers may be checked or
// wait at once. It leaves room in the queue for everyone who is known.
const StrangerTurns = maxHashing + maxWaiting - 5

type browserMark struct {
	User    string `json:"user"`
	Epoch   int    `json:"epoch"`
	Expires int64  `json:"expires"`
}

// sign uses the stored password hash as the key. Nobody outside can know it, and
// a new password ends every mark.
func (m browserMark) sign(hash string) string {
	body, _ := json.Marshal(m)
	mac := hmac.New(sha256.New, []byte(hash))
	mac.Write([]byte("canopy known browser\n"))
	mac.Write(body)
	return base64.RawURLEncoding.EncodeToString(body) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// account is who signs in under a username. Password-only clients send none and
// keep the original owner's login, even if renamed.
type account struct {
	id, owner pgtype.UUID
	username  string
	hash      string // empty without a password
	epoch     int
}

func (s *Users) account(ctx context.Context, username string) (a account, err error) {
	err = s.Pool.QueryRow(ctx, "SELECT u.id,u.owner_id,u.username,u.browser_epoch,"+accountPassword+`
 FROM auth_users u JOIN owner o ON o.id=u.owner_id WHERE NOT u.disabled AND
 (($1='' AND u.is_primary) OR u.username=$1) ORDER BY o.created_at LIMIT 1`, cleanUsername(username)).Scan(&a.id, &a.owner, &a.username, &a.epoch, &a.hash)
	return
}
func cleanUsername(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

// SigningIn says which username a password try counts against, and whether mark
// shows that this browser signed in to that account before.
func (s *Users) SigningIn(ctx context.Context, username, mark string) (name string, known bool, err error) {
	a, err := s.account(ctx, username)
	if errors.Is(err, pgx.ErrNoRows) {
		return cleanUsername(username), false, nil
	}
	if err != nil {
		return "", false, err
	}
	body, _, _ := strings.Cut(mark, ".")
	raw, err := base64.RawURLEncoding.DecodeString(body)
	var m browserMark
	if err != nil || json.Unmarshal(raw, &m) != nil || a.hash == "" {
		return a.username, false, nil
	}
	known = m.User == uuidString(a.id) && m.Epoch == a.epoch && time.Now().Unix() < m.Expires &&
		hmac.Equal([]byte(mark), []byte(m.sign(a.hash)))
	return a.username, known, nil
}

// BrowserMark is what the browser that holds this session should keep. It is
// empty for an account without a password.
func (s *Users) BrowserMark(ctx context.Context, sess dbgen.Session) (string, error) {
	id := sess.UserID
	if !id.Valid {
		id = sess.OwnerID
	}
	m := browserMark{User: uuidString(id), Expires: time.Now().Add(BrowserLifetime).Unix()}
	var hash string
	err := s.Pool.QueryRow(ctx, "SELECT u.browser_epoch,"+accountPassword+" FROM auth_users u JOIN owner o ON o.id=u.owner_id WHERE u.id=$1", id).Scan(&m.Epoch, &hash)
	if err != nil || hash == "" {
		return "", err
	}
	return m.sign(hash), nil
}

// forgetBrowsers ends every mark of an account.
func forgetBrowsers(ctx context.Context, tx pgx.Tx, person pgtype.UUID) error {
	_, err := tx.Exec(ctx, "UPDATE auth_users SET browser_epoch=browser_epoch+1 WHERE id=$1", person)
	return err
}
