package identity

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png" // avatars may arrive as PNG
	"strings"
	"time"

	"canopy/server/internal/platform"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// InviteLifetime is how long an unused invite link works.
const InviteLifetime = 7 * 24 * time.Hour

const (
	MaxAvatarBytes = 1 << 20
	// What the page sends after cropping. A small file can unpack to far more.
	maxAvatarPixels = 512
)

// Member is what everyone in a garden may know about each other.
type Member struct {
	ID            string `json:"id"`
	Username      string `json:"username"`
	DisplayName   string `json:"displayName"`
	Role          string `json:"role"`
	Avatar        string `json:"avatar"`
	InstanceAdmin bool   `json:"instanceAdmin"`
	Primary       bool   `json:"primary"`
	Disabled      bool   `json:"disabled"`
}
type Invite struct {
	ID        string    `json:"id"`
	Role      string    `json:"role"`
	CreatedBy string    `json:"createdBy"`
	ExpiresAt time.Time `json:"expiresAt"`
}
type InviteOffer struct {
	GardenName string `json:"gardenName"`
	Role       string `json:"role"`
	InvitedBy  string `json:"invitedBy"`
}

// settleAdmins runs after any change of access, inside its transaction. It
// refuses to leave nobody in charge, and drops open invites from people who
// may no longer invite, so nobody can let themselves back in.
func settleAdmins(ctx context.Context, tx pgx.Tx, owner pgtype.UUID) error {
	var garden, instance int
	if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE role='ADMIN'),count(*) FILTER (WHERE instance_admin)
 FROM auth_users WHERE owner_id=$1 AND NOT disabled`, owner).Scan(&garden, &instance); err != nil {
		return err
	}
	if garden == 0 || instance == 0 {
		return ErrLastAdmin
	}
	_, err := tx.Exec(ctx, `DELETE FROM garden_invites g USING auth_users u
 WHERE g.owner_id=$1 AND u.id=g.created_by AND g.used_at IS NULL AND (u.disabled OR u.role<>'ADMIN')`, owner)
	return err
}

// changePerson locks the garden's accounts, checks that actor may change
// person, applies fn and settles who is in charge.
func (s *Users) changePerson(ctx context.Context, owner, actor, person pgtype.UUID, fn func(pgx.Tx) error) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT id FROM owner WHERE id=$1 FOR UPDATE", owner); err != nil {
		return err
	}
	var gardenAdmin, instanceAdmin bool
	err = tx.QueryRow(ctx, "SELECT role='ADMIN',coalesce(instance_admin,false) FROM auth_users WHERE id=$1 AND owner_id=$2 AND NOT disabled", actor, owner).Scan(&gardenAdmin, &instanceAdmin)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !gardenAdmin && !instanceAdmin) {
		return ErrAccess
	}
	if err != nil {
		return err
	}
	var protected bool
	err = tx.QueryRow(ctx, "SELECT coalesce(instance_admin,false) FROM auth_users WHERE id=$1 AND owner_id=$2", person, owner).Scan(&protected)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if protected && !instanceAdmin {
		return ErrProtected
	}
	if err = fn(tx); err != nil {
		return err
	}
	if err = settleAdmins(ctx, tx, owner); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Members lists the garden's people; invites come only for its administrators.
func (s *Users) Members(ctx context.Context, owner pgtype.UUID) ([]Member, error) {
	users, err := s.List(ctx, owner)
	if err != nil {
		return nil, err
	}
	out := make([]Member, 0, len(users))
	for _, u := range users {
		out = append(out, Member{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Role: u.Role,
			Avatar: u.Avatar, InstanceAdmin: u.InstanceAdmin, Primary: u.Primary, Disabled: u.Disabled})
	}
	return out, nil
}
func (s *Users) SetRole(ctx context.Context, owner, actor, person pgtype.UUID, role string) error {
	if role != "ADMIN" && role != "MEMBER" {
		return ErrInput
	}
	return s.changePerson(ctx, owner, actor, person, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE auth_users SET role=$3 WHERE id=$1 AND owner_id=$2 AND role<>$3", person, owner, role)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if err = endConnecting(ctx, tx, person); err != nil || person == actor {
			return err
		}
		return endSessions(ctx, tx, owner, person)
	})
}

// Remove deletes an account. What the person recorded belongs to the garden and stays.
func (s *Users) Remove(ctx context.Context, owner, actor, person pgtype.UUID) error {
	if actor == person {
		return fmt.Errorf("%w: ask another admin to remove your account", ErrInput)
	}
	return s.changePerson(ctx, owner, actor, person, func(tx pgx.Tx) error {
		var primary bool
		if err := tx.QueryRow(ctx, "SELECT is_primary FROM auth_users WHERE id=$1", person).Scan(&primary); err != nil {
			return err
		}
		if primary {
			return errFirstAccount
		}
		return deleteAccount(ctx, tx, owner, person)
	})
}

// RemoveSelf deletes the signed-in person's own account. The first account holds
// the garden itself, and somebody must stay in charge, so those are refused.
func (s *Users) RemoveSelf(ctx context.Context, owner, id pgtype.UUID, current string) error {
	proved, err := s.prove(ctx, owner, id, current)
	if err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT id FROM owner WHERE id=$1 FOR UPDATE", owner); err != nil {
		return err
	}
	var primary bool
	var hash string
	if err = tx.QueryRow(ctx, "SELECT is_primary,password_hash FROM auth_users WHERE id=$1 AND owner_id=$2", id, owner).Scan(&primary, &hash); err != nil {
		return err
	}
	if primary {
		return errFirstAccount
	}
	if err = confirmed(hash, proved); err != nil {
		return err
	}
	if err = deleteAccount(ctx, tx, owner, id); err != nil {
		return err
	}
	if err = settleAdmins(ctx, tx, owner); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

var errFirstAccount = fmt.Errorf("%w: the first account belongs to the garden and cannot be removed", ErrInput)

func deleteAccount(ctx context.Context, tx pgx.Tx, owner, person pgtype.UUID) error {
	if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1 AND owner_id=$2", person, owner); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "DELETE FROM auth_users WHERE id=$1 AND owner_id=$2", person, owner)
	return err
}

// SelfInput is what people may change about themselves. An omitted email keeps
// the one they have.
type SelfInput struct {
	Username        string  `json:"username"`
	DisplayName     string  `json:"displayName"`
	Email           *string `json:"email"`
	CurrentPassword string  `json:"currentPassword"`
}

// UpdateSelf changes the signed-in person's own details. A new username, which
// is what they sign in with, or email also takes their current password.
func (s *Users) UpdateSelf(ctx context.Context, owner, id pgtype.UUID, in SelfInput) (User, error) {
	in.Username = strings.ToLower(strings.TrimSpace(in.Username))
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if !validUser(UserInput{Username: in.Username, DisplayName: in.DisplayName, Role: "MEMBER"}) {
		return User{}, ErrInput
	}
	email, err := cleanEmail(in.Email)
	if err != nil {
		return User{}, err
	}
	proved, err := s.prove(ctx, owner, id, in.CurrentPassword)
	if err != nil {
		return User{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	var old, oldEmail, hash string
	if err = tx.QueryRow(ctx, `SELECT u.username,coalesce(u.email,''),CASE WHEN u.is_primary THEN o.password_hash ELSE u.password_hash END
 FROM auth_users u JOIN owner o ON o.id=u.owner_id WHERE u.id=$1 AND u.owner_id=$2 FOR UPDATE OF u`, id, owner).Scan(&old, &oldEmail, &hash); err != nil {
		return User{}, err
	}
	if email == nil {
		email = &oldEmail
	}
	if in.Username != old || *email != oldEmail {
		if err = confirmed(hash, proved); err != nil {
			return User{}, err
		}
	}
	if _, err = tx.Exec(ctx, "UPDATE auth_users SET username=$3,display_name=$4,email=nullif($5,'') WHERE id=$1 AND owner_id=$2", id, owner, in.Username, in.DisplayName, *email); err != nil {
		return User{}, taken(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return User{}, err
	}
	return s.ByID(ctx, owner, id)
}

// SetAvatar stores a small JPEG drawn again from the upload, so nothing else
// in the file (location, comments, trailing data) is kept. nil removes it.
func (s *Users) SetAvatar(ctx context.Context, owner, id pgtype.UUID, upload []byte) (User, error) {
	var stored []byte
	if upload != nil {
		if len(upload) > MaxAvatarBytes {
			return User{}, fmt.Errorf("%w: choose a smaller picture", ErrInput)
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(upload))
		if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxAvatarPixels || cfg.Height > maxAvatarPixels {
			return User{}, fmt.Errorf("%w: choose a JPEG or PNG picture up to %d pixels wide", ErrInput, maxAvatarPixels)
		}
		img, _, err := image.Decode(bytes.NewReader(upload))
		if err != nil {
			return User{}, fmt.Errorf("%w: this picture could not be read", ErrInput)
		}
		var out bytes.Buffer
		if err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 88}); err != nil {
			return User{}, err
		}
		stored = out.Bytes()
	}
	if _, err := s.Pool.Exec(ctx, "UPDATE auth_users SET avatar=$3,avatar_updated_at=now() WHERE id=$1 AND owner_id=$2", id, owner, stored); err != nil {
		return User{}, err
	}
	return s.ByID(ctx, owner, id)
}

// Avatar returns the JPEG, or nil when there is none in this garden.
func (s *Users) Avatar(ctx context.Context, owner, id pgtype.UUID) ([]byte, error) {
	var out []byte
	err := s.Pool.QueryRow(ctx, "SELECT avatar FROM auth_users WHERE id=$1 AND owner_id=$2", id, owner).Scan(&out)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return out, err
}

func (s *Users) Invites(ctx context.Context, owner pgtype.UUID) ([]Invite, error) {
	rows, err := s.Pool.Query(ctx, `SELECT g.id::text,g.role,u.username,g.expires_at FROM garden_invites g JOIN auth_users u ON u.id=g.created_by
 WHERE g.owner_id=$1 AND g.used_at IS NULL AND g.expires_at>now() ORDER BY g.created_at DESC`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invite{}
	for rows.Next() {
		var i Invite
		if err = rows.Scan(&i.ID, &i.Role, &i.CreatedBy, &i.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// CreateInvite returns the token once; only its hash is stored.
func (s *Users) CreateInvite(ctx context.Context, owner, actor pgtype.UUID, role string) (Invite, string, error) {
	if role != "ADMIN" && role != "MEMBER" {
		return Invite{}, "", ErrInput
	}
	token, err := randomToken(rand.Reader)
	if err != nil {
		return Invite{}, "", err
	}
	if _, err = s.Pool.Exec(ctx, "DELETE FROM garden_invites WHERE owner_id=$1 AND (used_at IS NOT NULL OR expires_at<now())", owner); err != nil {
		return Invite{}, "", err
	}
	inv := Invite{ID: uuidString(platform.UUIDv4{}.New()), Role: role}
	err = s.Pool.QueryRow(ctx, `INSERT INTO garden_invites(id,owner_id,role,token_hash,created_by,expires_at)
 SELECT $1,$2,$3,$4,u.id,now()+$6::interval FROM auth_users u WHERE u.id=$5 AND u.owner_id=$2 AND u.role='ADMIN' AND NOT u.disabled
 RETURNING expires_at,(SELECT username FROM auth_users WHERE id=$5)`, inv.ID, owner, role, HashToken(token), actor, InviteLifetime).Scan(&inv.ExpiresAt, &inv.CreatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return Invite{}, "", ErrAccess
	}
	return inv, token, err
}
func (s *Users) RevokeInvite(ctx context.Context, owner, id pgtype.UUID) error {
	_, err := s.Pool.Exec(ctx, "DELETE FROM garden_invites WHERE id=$1 AND owner_id=$2 AND used_at IS NULL", id, owner)
	return err
}

// makerMayInvite holds while whoever made an invite may still give its role.
// Losing that deletes their invites too; this is for a way that forgets to.
const makerMayInvite = " AND EXISTS(SELECT 1 FROM auth_users u WHERE u.id=garden_invites.created_by AND u.role='ADMIN' AND NOT u.disabled)"

// invite resolves a link that still works.
func (s *Users) invite(ctx context.Context, token string) (id, owner pgtype.UUID, err error) {
	if len(token) < 32 || len(token) > 128 {
		return id, owner, ErrInvite
	}
	err = s.Pool.QueryRow(ctx, "SELECT id,owner_id FROM garden_invites WHERE token_hash=$1 AND used_at IS NULL AND expires_at>now()"+makerMayInvite, HashToken(token)).Scan(&id, &owner)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrInvite
	}
	return
}
func (s *Users) InviteOffer(ctx context.Context, token string) (InviteOffer, error) {
	id, _, err := s.invite(ctx, token)
	if err != nil {
		return InviteOffer{}, err
	}
	var o InviteOffer
	err = s.Pool.QueryRow(ctx, `SELECT w.display_name,g.role,u.username FROM garden_invites g
 JOIN workspace w ON w.owner_id=g.owner_id JOIN auth_users u ON u.id=g.created_by WHERE g.id=$1`, id).Scan(&o.GardenName, &o.Role, &o.InvitedBy)
	return o, err
}

// claimInvite uses an invite up. One statement claims and checks, so a link
// opened twice at once still lets in only one person.
func claimInvite(ctx context.Context, tx pgx.Tx, id pgtype.UUID) (role string, err error) {
	err = tx.QueryRow(ctx, "UPDATE garden_invites SET used_at=now() WHERE id=$1 AND used_at IS NULL AND expires_at>now()"+makerMayInvite+" RETURNING role", id).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrInvite
	}
	return
}

// AcceptInvite creates the invited person's account and signs them in.
func (s *Users) AcceptInvite(ctx context.Context, token string, in UserInput) (User, IssuedSession, error) {
	in.Username = strings.ToLower(strings.TrimSpace(in.Username))
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if in.DisplayName == "" {
		in.DisplayName = in.Username
	}
	if !validUser(UserInput{Username: in.Username, DisplayName: in.DisplayName, Role: "MEMBER"}) {
		return User{}, IssuedSession{}, ErrInput
	}
	invite, owner, err := s.invite(ctx, token)
	if err != nil {
		return User{}, IssuedSession{}, err
	}
	hash, err := s.password(ctx, in.Password)
	if err != nil {
		return User{}, IssuedSession{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return User{}, IssuedSession{}, err
	}
	defer tx.Rollback(ctx)
	role, err := claimInvite(ctx, tx, invite)
	if err != nil {
		return User{}, IssuedSession{}, err
	}
	id := platform.UUIDv4{}.New()
	if _, err = tx.Exec(ctx, "INSERT INTO auth_users(id,owner_id,username,display_name,role,password_hash) VALUES($1,$2,$3,$4,$5,$6)", id, owner, in.Username, in.DisplayName, role, hash); err != nil {
		return User{}, IssuedSession{}, taken(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return User{}, IssuedSession{}, err
	}
	return s.SignIn(ctx, owner, id)
}
