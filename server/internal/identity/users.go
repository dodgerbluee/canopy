package identity

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	dbgen "canopy/server/db/generated"
	"canopy/server/internal/platform"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrAccess = errors.New("only an admin can do this")
var ErrInvite = errors.New("this invite has expired or was already used; ask for a new one")
var ErrProtected = errors.New("this person is an instance admin; only another instance admin can change their access")
var ErrConflict = errors.New("this changed in the meantime; reload the page and try again")
var ErrUsername = errors.New("that username is taken; choose another")
var ErrNoUser = errors.New("no account has that username")
var ErrLastAdmin = errors.New("keep at least one active garden admin and one active instance admin")
var ErrInput = errors.New("invalid account details")

// ErrNoPassword refuses a change to an account that only has single sign-on:
// there is no password to confirm it with.
var ErrNoPassword = errors.New("this account has no password to confirm this with; ask an instance admin to set one for you")

// ErrAdminNoPassword is the same for someone who is an instance admin already.
var ErrAdminNoPassword = errors.New("your account has no password to confirm this with; ask another instance admin to set one, or run admin owner recover on the server")

const MinPasswordLength = 10

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{1,63}$`)

type User struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
	Role        string `json:"role"`
	Disabled    bool   `json:"disabled"`
	Primary     bool   `json:"primary"`
	HasPassword bool   `json:"hasPassword"`
	// Connections are the providers this person can sign in with.
	Connections []ProviderConnection `json:"connections"`
	// InstanceAdmin manages every account, sign-in and server messages. It is
	// separate from Role, which is what this person may do in the garden.
	InstanceAdmin bool       `json:"instanceAdmin"`
	Avatar        string     `json:"avatar"`
	CreatedAt     time.Time  `json:"createdAt"`
	LastLoginAt   *time.Time `json:"lastLoginAt"`
}

// ProviderConnection is someone's connection to a sign-in provider. The dates
// are nil when it was made before they were recorded, or has not been used.
type ProviderConnection struct {
	ProviderID  string     `json:"providerId"`
	Provider    string     `json:"provider"`
	Enabled     bool       `json:"enabled"`
	ConnectedAt *time.Time `json:"connectedAt"`
	LastUsedAt  *time.Time `json:"lastUsedAt"`
}
type UserInput struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
	Disabled    bool   `json:"disabled"`
	Password    string `json:"password"`
	// Optional. Omitted keeps what an existing account has.
	Email *string `json:"email"`
	// Omitted keeps what an existing account has, and is false for a new one.
	InstanceAdmin *bool `json:"instanceAdmin"`
	// CurrentPassword is the acting admin's own. See Edit for when it is needed.
	CurrentPassword string `json:"currentPassword"`
}
type SetupInput struct {
	Username      string `json:"username"`
	DisplayName   string `json:"displayName"`
	Password      string `json:"password"`
	WorkspaceName string `json:"workspaceName"`
	Timezone      string `json:"timezone"`
	Currency      string `json:"currency"`
}
type Users struct {
	Pool     *pgxpool.Pool
	Hasher   *PasswordHasher
	Sessions *SessionManager
}

func NewUsers(pool *pgxpool.Pool, sessions *SessionManager) *Users {
	return &Users{Pool: pool, Hasher: NewPasswordHasher(ProductionParams), Sessions: sessions}
}
func validUser(in UserInput) bool {
	return usernamePattern.MatchString(in.Username) && len(in.DisplayName) > 0 && len(in.DisplayName) <= 160 && (in.Role == "ADMIN" || in.Role == "MEMBER")
}

// cleanEmail accepts an empty address, which removes it. It is only for people
// to read: nobody signs in or is matched by it.
func cleanEmail(v *string) (*string, error) {
	if v == nil {
		return nil, nil
	}
	email := strings.TrimSpace(*v)
	if email != "" {
		a, err := mail.ParseAddress(email)
		if err != nil || a.Address != email || len(email) > 254 {
			return nil, fmt.Errorf("%w: enter an email address such as name@example.com, or leave it empty", ErrInput)
		}
	}
	return &email, nil
}
func (s *Users) password(ctx context.Context, v string) (string, error) {
	if utf8.RuneCountInString(v) < MinPasswordLength || len(v) > MaxPasswordLen {
		return "", fmt.Errorf("%w: use at least %d characters and at most %d bytes", ErrInput, MinPasswordLength, MaxPasswordLen)
	}
	return s.Hasher.Hash(ctx, v)
}
func (s *Users) SetupAvailable(ctx context.Context) (bool, error) {
	var n int
	err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM owner").Scan(&n)
	return n == 0, err
}

// Setup's transaction lock serializes first registration across API processes.
// Owner, primary user and garden are committed together or not at all.
func (s *Users) Setup(ctx context.Context, in SetupInput) (User, dbgen.Workspace, error) {
	in.Username = strings.ToLower(strings.TrimSpace(in.Username))
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if in.DisplayName == "" {
		in.DisplayName = in.Username
	}
	if !validUser(UserInput{Username: in.Username, DisplayName: in.DisplayName, Role: "ADMIN"}) || len(strings.TrimSpace(in.WorkspaceName)) == 0 || len(in.WorkspaceName) > 160 {
		return User{}, dbgen.Workspace{}, ErrInput
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil {
		return User{}, dbgen.Workspace{}, ErrInput
	}
	if !regexp.MustCompile(`^[A-Z]{3}$`).MatchString(in.Currency) {
		return User{}, dbgen.Workspace{}, ErrInput
	}
	// Hashing is expensive, so refuse first. The transaction checks again.
	if open, err := s.SetupAvailable(ctx); err != nil {
		return User{}, dbgen.Workspace{}, err
	} else if !open {
		return User{}, dbgen.Workspace{}, ErrOwnerExists
	}
	hash, err := s.password(ctx, in.Password)
	if err != nil {
		return User{}, dbgen.Workspace{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return User{}, dbgen.Workspace{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(190001701)"); err != nil {
		return User{}, dbgen.Workspace{}, err
	}
	var n int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM owner").Scan(&n); err != nil {
		return User{}, dbgen.Workspace{}, err
	}
	if n > 0 {
		return User{}, dbgen.Workspace{}, ErrOwnerExists
	}
	q := dbgen.New(tx)
	ids := platform.UUIDv4{}
	owner, err := q.InsertOwner(ctx, dbgen.InsertOwnerParams{ID: ids.New(), PasswordHash: hash})
	if err != nil {
		return User{}, dbgen.Workspace{}, err
	}
	if _, err = tx.Exec(ctx, "UPDATE auth_users SET username=$2,display_name=$3 WHERE id=$1", owner.ID, in.Username, in.DisplayName); err != nil {
		return User{}, dbgen.Workspace{}, taken(err)
	}
	ws, err := q.InsertWorkspace(ctx, dbgen.InsertWorkspaceParams{ID: ids.New(), OwnerID: owner.ID, DisplayName: in.WorkspaceName, Timezone: in.Timezone, DefaultCurrency: in.Currency})
	if err != nil {
		return User{}, dbgen.Workspace{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return User{}, dbgen.Workspace{}, err
	}
	u, err := s.ByID(ctx, owner.ID, owner.ID)
	return u, ws, err
}

// A provider vouches only for connections made at its current address.
const userColumns = `u.id::text,u.username,u.display_name,coalesce(u.email,''),u.role,u.disabled,u.is_primary,(u.is_primary OR u.password_hash<>''),coalesce((SELECT jsonb_agg(jsonb_build_object('providerId',p.id,'provider',p.display_name,'enabled',p.enabled,'connectedAt',i.connected_at,'lastUsedAt',i.last_used_at) ORDER BY p.created_at,p.id)
 FROM oidc_identities i JOIN oidc_connections p ON p.id=i.provider_id AND p.issuer=i.issuer WHERE i.user_id=u.id),'[]'),coalesce(u.instance_admin,false),CASE WHEN u.avatar IS NULL THEN '' ELSE '/api/auth/avatars/'||u.id||'?v='||extract(epoch FROM u.avatar_updated_at)::bigint END,u.created_at,u.last_login_at`

func readUser(row pgx.Row) (u User, err error) {
	err = row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Email, &u.Role, &u.Disabled, &u.Primary, &u.HasPassword, &u.Connections, &u.InstanceAdmin, &u.Avatar, &u.CreatedAt, &u.LastLoginAt)
	return
}
func (s *Users) ByID(ctx context.Context, owner, id pgtype.UUID) (User, error) {
	return readUser(s.Pool.QueryRow(ctx, "SELECT "+userColumns+" FROM auth_users u WHERE u.owner_id=$1 AND u.id=$2", owner, id))
}
func (s *Users) ForSession(ctx context.Context, sess dbgen.Session) (User, error) {
	id := sess.UserID
	if !id.Valid {
		id = sess.OwnerID
	}
	return s.ByID(ctx, sess.OwnerID, id)
}
func (s *Users) Login(ctx context.Context, username, password string) (User, IssuedSession, error) {
	a, err := s.account(ctx, username)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && a.hash == "") {
		// Take as long as a wrong password does, so timing names no accounts.
		return User{}, IssuedSession{}, VerifyPassword(ctx, s.Hasher.Decoy(), password)
	}
	if err != nil {
		return User{}, IssuedSession{}, err
	}
	if err := VerifyPassword(ctx, a.hash, password); err != nil {
		return User{}, IssuedSession{}, err
	}
	return s.SignIn(ctx, a.owner, a.id)
}

// SignIn opens a session and remembers when, for the people list.
func (s *Users) SignIn(ctx context.Context, owner, id pgtype.UUID) (User, IssuedSession, error) {
	if _, err := s.Pool.Exec(ctx, "UPDATE auth_users SET last_login_at=now() WHERE id=$1 AND owner_id=$2", id, owner); err != nil {
		return User{}, IssuedSession{}, err
	}
	u, err := s.ByID(ctx, owner, id)
	if err != nil {
		return User{}, IssuedSession{}, err
	}
	sess, err := s.Sessions.NewForUser(ctx, owner, id)
	return u, sess, err
}
func (s *Users) List(ctx context.Context, owner pgtype.UUID) ([]User, error) {
	rows, err := s.Pool.Query(ctx, "SELECT "+userColumns+" FROM auth_users u WHERE owner_id=$1 ORDER BY u.created_at,u.id", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := readUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// Edit creates or changes any account. Only an instance administrator may. Making
// an instance admin and replacing a password also take the acting admin's own
// password, so a stolen session cannot leave itself a lasting way in.
func (s *Users) Edit(ctx context.Context, owner, actor, id pgtype.UUID, in UserInput) (User, error) {
	in.Username = strings.ToLower(strings.TrimSpace(in.Username))
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if !validUser(in) {
		return User{}, ErrInput
	}
	hash := ""
	email, err := cleanEmail(in.Email)
	if err != nil {
		return User{}, err
	}
	creating := !id.Valid
	proved, err := s.confirmEdit(ctx, owner, actor, id, in)
	if err != nil {
		return User{}, err
	}
	if in.Password != "" {
		hash, err = s.password(ctx, in.Password)
		if err != nil {
			return User{}, err
		}
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	// All role/disable edits in a garden share this lock, protecting the last admin.
	if _, err = tx.Exec(ctx, "SELECT id FROM owner WHERE id=$1 FOR UPDATE", owner); err != nil {
		return User{}, err
	}
	var allowed bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM auth_users WHERE id=$1 AND owner_id=$2 AND instance_admin AND NOT disabled)", actor, owner).Scan(&allowed); err != nil {
		return User{}, err
	}
	if !allowed {
		return User{}, ErrAccess
	}
	accessChanged := false
	if creating {
		if needsConfirming(in, true, false) {
			if err = stillConfirmed(ctx, tx, owner, actor, proved); err != nil {
				return User{}, err
			}
		}
		if hash == "" {
			return User{}, fmt.Errorf("%w: set an initial password", ErrInput)
		}
		id = platform.UUIDv4{}.New()
		_, err = tx.Exec(ctx, `INSERT INTO auth_users(id,owner_id,username,display_name,role,disabled,password_hash,instance_admin,email) VALUES($1,$2,$3,$4,$5,$6,$7,coalesce($8,false),nullif($9,''))`, id, owner, in.Username, in.DisplayName, in.Role, in.Disabled, hash, in.InstanceAdmin, email)
	} else {
		var primary, instance bool
		var role string
		if err = tx.QueryRow(ctx, "SELECT is_primary,role,coalesce(instance_admin,false) FROM auth_users WHERE id=$1 AND owner_id=$2", id, owner).Scan(&primary, &role, &instance); err != nil {
			return User{}, ErrConflict
		}
		if needsConfirming(in, false, instance) {
			if err = stillConfirmed(ctx, tx, owner, actor, proved); err != nil {
				return User{}, err
			}
		}
		if in.Disabled || role != in.Role || (in.InstanceAdmin != nil && *in.InstanceAdmin != instance) {
			if err = endConnecting(ctx, tx, id); err != nil {
				return User{}, err
			}
		}
		accessChanged = id != actor && (role != in.Role || (in.InstanceAdmin != nil && *in.InstanceAdmin != instance))
		_, err = tx.Exec(ctx, "UPDATE auth_users SET username=$3,display_name=$4,role=$5,disabled=$6,instance_admin=coalesce($7,instance_admin),email=CASE WHEN $8::text IS NULL THEN email ELSE nullif($8,'') END WHERE id=$1 AND owner_id=$2", id, owner, in.Username, in.DisplayName, in.Role, in.Disabled, in.InstanceAdmin, email)
		if err == nil && hash != "" {
			if primary {
				_, err = tx.Exec(ctx, "UPDATE owner SET password_hash=$2 WHERE id=$1", owner, hash)
			} else {
				_, err = tx.Exec(ctx, "UPDATE auth_users SET password_hash=$2 WHERE id=$1", id, hash)
			}
		}
	}
	if err != nil {
		return User{}, taken(err)
	}
	if err = settleAdmins(ctx, tx, owner); err != nil {
		return User{}, err
	}
	// Permissions are resolved on every request. A disabled account, a new password
	// or other access given by someone else also ends that person's sessions.
	if in.Disabled || hash != "" || accessChanged {
		if err = endSessions(ctx, tx, owner, id); err != nil {
			return User{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return User{}, err
	}
	return s.ByID(ctx, owner, id)
}

// needsConfirming says whether an edit makes an instance admin or replaces the
// password of an account that exists. That includes the admin's own account:
// otherwise a stolen session could choose the password it is then asked for.
func needsConfirming(in UserInput, creating, instance bool) bool {
	return in.InstanceAdmin != nil && *in.InstanceAdmin && !instance || !creating && in.Password != ""
}

// confirmEdit checks the acting admin's password when the edit needs it. It
// comes before the new password is hashed and before the transaction, which
// repeats the decision on what it finds once locked.
func (s *Users) confirmEdit(ctx context.Context, owner, actor, id pgtype.UUID, in UserInput) (proved string, err error) {
	me, err := s.ByID(ctx, owner, actor)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (!me.InstanceAdmin || me.Disabled) {
		return "", ErrAccess
	}
	if err != nil {
		return "", err
	}
	var before User
	if id.Valid {
		before, err = s.ByID(ctx, owner, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrConflict
		}
		if err != nil {
			return "", err
		}
	}
	if !needsConfirming(in, !id.Valid, before.InstanceAdmin) {
		return "", nil
	}
	return s.confirmAdmin(ctx, owner, actor, in.CurrentPassword)
}

// confirmAdmin is Confirm for someone who has nobody above them to ask.
func (s *Users) confirmAdmin(ctx context.Context, owner, actor pgtype.UUID, current string) (string, error) {
	proved, err := s.Confirm(ctx, owner, actor, current)
	if errors.Is(err, ErrNoPassword) {
		err = ErrAdminNoPassword
	}
	return proved, err
}

// stillConfirmed refuses when the acting admin's password changed since.
func stillConfirmed(ctx context.Context, tx pgx.Tx, owner, actor pgtype.UUID, proved string) error {
	var hash string
	if err := tx.QueryRow(ctx, `SELECT CASE WHEN u.is_primary THEN o.password_hash ELSE u.password_hash END
 FROM auth_users u JOIN owner o ON o.id=u.owner_id WHERE u.id=$1 AND u.owner_id=$2`, actor, owner).Scan(&hash); err != nil {
		return err
	}
	return confirmed(hash, proved)
}

// endConnecting drops connections to single sign-on that were started but not
// finished, and known browsers. Ending someone's sessions does the same, since finishing needs the
// session that started it; this is for people who change their own role.
func endConnecting(ctx context.Context, tx pgx.Tx, person pgtype.UUID) error {
	if _, err := tx.Exec(ctx, "DELETE FROM oidc_attempts WHERE user_id=$1", person); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM oidc_pending_links WHERE user_id=$1", person); err != nil {
		return err
	}
	return forgetBrowsers(ctx, tx, person)
}
func endSessions(ctx context.Context, tx pgx.Tx, owner, person pgtype.UUID) error {
	if _, err := tx.Exec(ctx, "UPDATE sessions SET revoked_at=now() WHERE owner_id=$1 AND coalesce(user_id,owner_id)=$2 AND revoked_at IS NULL", owner, person); err != nil {
		return err
	}
	return forgetBrowsers(ctx, tx, person)
}

// prove returns the stored hash that a signed-in person's current password
// matches, or "" when it matches none. Checking can wait for a turn, so it comes
// before the transaction, which then compares the hash it finds with this one.
func (s *Users) prove(ctx context.Context, owner, id pgtype.UUID, current string) (string, error) {
	var hash string
	err := s.Pool.QueryRow(ctx, `SELECT CASE WHEN u.is_primary THEN o.password_hash ELSE u.password_hash END
 FROM auth_users u JOIN owner o ON o.id=u.owner_id WHERE u.id=$1 AND u.owner_id=$2 AND NOT u.disabled`, id, owner).Scan(&hash)
	if err == nil {
		err = VerifyPassword(ctx, hash, current)
	}
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, ErrInvalidCredential) {
		return "", nil
	}
	return hash, err
}

// Confirm lets someone change how they, or others, get in only with their own
// current password, so a stolen session cannot make itself permanent. It returns
// the stored hash that matched.
func (s *Users) Confirm(ctx context.Context, owner, id pgtype.UUID, current string) (string, error) {
	proved, err := s.prove(ctx, owner, id, current)
	if err != nil || proved != "" {
		return proved, err
	}
	u, err := s.ByID(ctx, owner, id)
	if err != nil {
		return "", err
	}
	if !u.HasPassword {
		return "", ErrNoPassword
	}
	return "", ErrInvalidCredential
}

// confirmed says whether proved, from prove, is still the stored hash.
func confirmed(hash, proved string) error {
	if hash == "" {
		return ErrNoPassword
	}
	if hash != proved {
		return ErrInvalidCredential
	}
	return nil
}
func (s *Users) ChangePassword(ctx context.Context, owner, id pgtype.UUID, current, next string) (IssuedSession, error) {
	proved, err := s.prove(ctx, owner, id, current)
	if err == nil && proved == "" {
		err = ErrInvalidCredential
	}
	if err != nil {
		return IssuedSession{}, err
	}
	hash, err := s.password(ctx, next)
	if err != nil {
		return IssuedSession{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return IssuedSession{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT id FROM owner WHERE id=$1 FOR UPDATE", owner); err != nil {
		return IssuedSession{}, err
	}
	var old string
	var primary bool
	err = tx.QueryRow(ctx, `SELECT CASE WHEN u.is_primary THEN o.password_hash ELSE u.password_hash END,u.is_primary
 FROM auth_users u JOIN owner o ON o.id=u.owner_id WHERE u.id=$1 AND u.owner_id=$2 AND NOT u.disabled FOR UPDATE OF u,o`, id, owner).Scan(&old, &primary)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (old == "" || old != proved)) {
		return IssuedSession{}, ErrInvalidCredential
	}
	if err != nil {
		return IssuedSession{}, err
	}
	if primary {
		_, err = tx.Exec(ctx, "UPDATE owner SET password_hash=$2 WHERE id=$1", owner, hash)
	} else {
		_, err = tx.Exec(ctx, "UPDATE auth_users SET password_hash=$2 WHERE id=$1", id, hash)
	}
	if err != nil {
		return IssuedSession{}, err
	}
	if err = endSessions(ctx, tx, owner, id); err != nil {
		return IssuedSession{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return IssuedSession{}, err
	}
	return s.Sessions.NewForUser(ctx, owner, id)
}

// ResetPassword is the operator's way in when an administrator is locked out: it
// sets a new password, enables the account and signs it out everywhere.
func (s *Users) ResetPassword(ctx context.Context, username, next string) error {
	hash, err := s.password(ctx, next)
	if err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id, owner pgtype.UUID
	var primary bool
	err = tx.QueryRow(ctx, "UPDATE auth_users SET disabled=false,password_hash=CASE WHEN is_primary THEN password_hash ELSE $2 END WHERE username=$1 RETURNING id,owner_id,is_primary",
		strings.ToLower(strings.TrimSpace(username)), hash).Scan(&id, &owner, &primary)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoUser
	}
	if err != nil {
		return err
	}
	if primary {
		if _, err = tx.Exec(ctx, "UPDATE owner SET password_hash=$2 WHERE id=$1", owner, hash); err != nil {
			return err
		}
	}
	if err = endSessions(ctx, tx, owner, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// taken tells a username someone already has from any other failed save.
func taken(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return ErrUsername
	}
	return err
}
