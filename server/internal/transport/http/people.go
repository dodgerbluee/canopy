package httpx

import (
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"canopy/server/internal/identity"
	"canopy/server/internal/platform"
	"github.com/jackc/pgx/v5/pgtype"
)

func (a *Auth) enablePeople(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/auth/me", a.RequirePrincipal(a.handleMeUpdate))
	mux.HandleFunc("DELETE /api/auth/me", a.RequirePrincipal(a.handleMeRemove))
	mux.HandleFunc("PUT /api/auth/me/avatar", a.RequirePrincipal(a.handleAvatarSave))
	mux.HandleFunc("DELETE /api/auth/me/avatar", a.RequirePrincipal(a.handleAvatarSave))
	mux.HandleFunc("GET /api/auth/avatars/{id}", a.RequirePrincipal(a.handleAvatar))

	mux.HandleFunc("GET /api/auth/garden", a.RequirePrincipal(a.handleGarden))
	mux.HandleFunc("PUT /api/auth/garden/people/{id}", a.gardenAdmin(a.handleRole))
	mux.HandleFunc("DELETE /api/auth/garden/people/{id}", a.gardenAdmin(a.handleRemove))
	mux.HandleFunc("POST /api/auth/garden/invites", a.gardenAdmin(a.handleInviteCreate))
	mux.HandleFunc("DELETE /api/auth/garden/invites/{id}", a.gardenAdmin(a.handleInviteRevoke))

	mux.HandleFunc("POST /api/auth/invite", a.handleInviteOffer)
	mux.HandleFunc("POST /api/auth/invite/accept", a.handleInviteAccept)
	mux.HandleFunc("POST /api/auth/invite/oidc", a.handleInviteOIDC)

	mux.HandleFunc("DELETE /api/auth/users/{id}", a.instanceAdmin(a.handleRemove))
	mux.HandleFunc("DELETE /api/auth/oidc/providers/{id}", a.instanceAdmin(a.handleOIDCDelete))
	mux.HandleFunc("GET /api/auth/logs", a.instanceAdmin(a.handleLogs))
}

// gardenAdmin guards what a garden's administrator does: people and invites.
func (a *Auth) gardenAdmin(next http.HandlerFunc) http.HandlerFunc {
	return a.require(func(p Principal) bool { return p.Role == "ADMIN" }, next)
}

// instanceAdmin guards the installation: every account, sign-in and messages.
func (a *Auth) instanceAdmin(next http.HandlerFunc) http.HandlerFunc {
	return a.require(func(p Principal) bool { return p.InstanceAdmin }, next)
}
func (a *Auth) require(allowed func(Principal) bool, next http.HandlerFunc) http.HandlerFunc {
	return a.RequirePrincipal(func(w http.ResponseWriter, r *http.Request) {
		if p, _ := PrincipalFrom(r.Context()); !allowed(p) {
			a.userError(w, r, identity.ErrAccess)
			return
		}
		next(w, r)
	})
}

func (a *Auth) handleMeUpdate(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	var in identity.SelfInput
	if !a.decode(w, r, &in) || !a.passwordTry(w, r, p, in.CurrentPassword) {
		return
	}
	u, err := a.users.UpdateSelf(r.Context(), p.OwnerID, p.UserID, in)
	if err != nil {
		a.userError(w, r, err)
		return
	}
	a.log.Info("auth.profile_changed", "user_id", u.ID)
	writeJSON(w, 200, u)
}

// passwordTry limits guesses at the current password from an open session. Each
// session has its own count, so a stolen one cannot shut its owner out; getting
// another session takes the password.
func (a *Auth) passwordTry(w http.ResponseWriter, r *http.Request, p Principal, password string) bool {
	if password == "" || a.limiter.Allow("confirm:"+uuidString(p.SessionID)) {
		return true
	}
	platform.WriteProblem(w, r, a.log, 429, "RATE_LIMITED", "Too many attempts. Wait a few minutes and try again.")
	return false
}
func (a *Auth) handleMeRemove(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	var in struct {
		CurrentPassword string `json:"currentPassword"`
	}
	if !a.decode(w, r, &in) || !a.passwordTry(w, r, p, in.CurrentPassword) {
		return
	}
	if err := a.users.RemoveSelf(r.Context(), p.OwnerID, p.UserID, in.CurrentPassword); err != nil {
		a.userError(w, r, err)
		return
	}
	a.clearCookie(w)
	a.log.Info("auth.account_deleted", "user_id", uuidString(p.UserID))
	writeJSON(w, 200, map[string]bool{"removed": true})
}
func (a *Auth) handleAvatarSave(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	var picture []byte
	if r.Method == http.MethodPut {
		var err error
		picture, err = io.ReadAll(http.MaxBytesReader(w, r.Body, identity.MaxAvatarBytes))
		if err != nil || len(picture) == 0 {
			platform.WriteProblem(w, r, a.log, 400, "INVALID_REQUEST", "Choose a picture under 1 MB.")
			return
		}
	}
	u, err := a.users.SetAvatar(r.Context(), p.OwnerID, p.UserID, picture)
	if err != nil {
		a.userError(w, r, err)
		return
	}
	a.log.Info("auth.avatar_changed", "user_id", u.ID, "removed", picture == nil)
	writeJSON(w, 200, u)
}
func (a *Auth) handleAvatar(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	picture, err := a.users.Avatar(r.Context(), p.OwnerID, asUUID(r.PathValue("id")))
	if err != nil {
		a.userError(w, r, err)
		return
	}
	if picture == nil {
		http.NotFound(w, r)
		return
	}
	// The address changes with the picture, so a browser may keep it.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(picture)))
	_, _ = w.Write(picture)
}

func (a *Auth) handleGarden(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	people, err := a.users.Members(r.Context(), p.OwnerID)
	if err != nil {
		a.userError(w, r, err)
		return
	}
	invites := []identity.Invite{}
	if p.Role == "ADMIN" {
		if invites, err = a.users.Invites(r.Context(), p.OwnerID); err != nil {
			a.userError(w, r, err)
			return
		}
	}
	writeJSON(w, 200, map[string]any{"people": people, "invites": invites})
}

// pathID reads {id}; ok is false once the error has been written.
func (a *Auth) pathID(w http.ResponseWriter, r *http.Request) (id pgtype.UUID, ok bool) {
	if id = asUUID(r.PathValue("id")); !id.Valid {
		a.userError(w, r, identity.ErrInput)
	}
	return id, id.Valid
}
func (a *Auth) handleRole(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	id, ok := a.pathID(w, r)
	var in struct {
		Role string `json:"role"`
	}
	if !ok || !a.decode(w, r, &in) {
		return
	}
	if err := a.users.SetRole(r.Context(), p.OwnerID, p.UserID, id, in.Role); err != nil {
		a.userError(w, r, err)
		return
	}
	a.log.Info("auth.role_changed", "actor_id", uuidString(p.UserID), "user_id", uuidString(id), "role", in.Role)
	writeJSON(w, 200, map[string]bool{"saved": true})
}
func (a *Auth) handleRemove(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	id, ok := a.pathID(w, r)
	if !ok {
		return
	}
	if err := a.users.Remove(r.Context(), p.OwnerID, p.UserID, id); err != nil {
		a.userError(w, r, err)
		return
	}
	a.log.Info("auth.user_removed", "actor_id", uuidString(p.UserID), "user_id", uuidString(id))
	writeJSON(w, 200, map[string]bool{"removed": true})
}
func (a *Auth) handleInviteCreate(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	var in struct {
		Role string `json:"role"`
	}
	if !a.decode(w, r, &in) {
		return
	}
	invite, token, err := a.users.CreateInvite(r.Context(), p.OwnerID, p.UserID, in.Role)
	if err != nil {
		a.userError(w, r, err)
		return
	}
	a.log.Info("auth.invite_created", "actor_id", uuidString(p.UserID), "invite_id", invite.ID, "role", invite.Role)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"invite": invite, "token": token})
}
func (a *Auth) handleInviteRevoke(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	id, ok := a.pathID(w, r)
	if !ok {
		return
	}
	if err := a.users.RevokeInvite(r.Context(), p.OwnerID, id); err != nil {
		a.userError(w, r, err)
		return
	}
	a.log.Info("auth.invite_cancelled", "actor_id", uuidString(p.UserID), "invite_id", uuidString(id))
	writeJSON(w, 200, map[string]bool{"removed": true})
}

type inviteBody struct {
	Token       string `json:"token"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Password    string `json:"password"`
	ProviderID  string `json:"providerId"`
}

// inviteRequest guards the public invite calls. The token comes in the body,
// never in the address, so it stays out of logs and browser history.
func (a *Auth) inviteRequest(w http.ResponseWriter, r *http.Request) (in inviteBody, ok bool) {
	if !a.originOK(r) {
		platform.WriteProblem(w, r, a.log, 403, "ORIGIN_REJECTED", "Origin rejected")
		return in, false
	}
	if !a.allowAddress(w, r, "invite") {
		return in, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return in, a.decode(w, r, &in)
}
func (a *Auth) handleInviteOffer(w http.ResponseWriter, r *http.Request) {
	in, ok := a.inviteRequest(w, r)
	if !ok {
		return
	}
	offer, err := a.users.InviteOffer(r.Context(), in.Token)
	if err != nil {
		a.userError(w, r, err)
		return
	}
	writeJSON(w, 200, offer)
}
func (a *Auth) handleInviteAccept(w http.ResponseWriter, r *http.Request) {
	in, ok := a.inviteRequest(w, r)
	if !ok {
		return
	}
	u, sess, err := a.users.AcceptInvite(r.Context(), in.Token, identity.UserInput{Username: in.Username, DisplayName: in.DisplayName, Password: in.Password})
	if err != nil {
		a.userError(w, r, err)
		return
	}
	ws, err := a.owners.Workspace(r.Context(), sess.Session.OwnerID)
	if err != nil {
		a.userError(w, r, err)
		return
	}
	a.log.Info("auth.invite_accepted", "user_id", u.ID, "role", u.Role)
	a.setCookie(w, sess.Token)
	a.writeSession(r.Context(), w, sess.Session, sess.CSRFToken, ws.ID)
}
func (a *Auth) handleInviteOIDC(w http.ResponseWriter, r *http.Request) {
	in, ok := a.inviteRequest(w, r)
	if !ok {
		return
	}
	target, _, browser, err := a.oidc.StartInvite(r.Context(), in.Token, asUUID(in.ProviderID))
	if err != nil {
		a.userError(w, r, err)
		return
	}
	a.oidcCookie(w, browser, false)
	writeJSON(w, 200, map[string]string{"url": target})
}

func (a *Auth) handleOIDCDelete(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	name, disconnected, err := a.oidc.Delete(r.Context(), p.OwnerID, p.UserID, asUUID(r.PathValue("id")))
	if err != nil {
		a.userError(w, r, err)
		return
	}
	a.log.Info("auth.oidc_removed", "actor_id", uuidString(p.UserID), "provider", name, "connections_deleted", disconnected)
	writeJSON(w, 200, map[string]any{"removed": true, "disconnected": disconnected})
}
func (a *Auth) handleLogs(w http.ResponseWriter, r *http.Request) {
	level := slog.LevelDebug
	_ = level.UnmarshalText([]byte(r.URL.Query().Get("level")))
	entries := []platform.LogEntry{}
	if a.Logs != nil {
		entries = a.Logs.Recent(level, 500)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"entries": entries})
}
