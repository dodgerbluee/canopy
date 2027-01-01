package httpx

import (
	"errors"
	"net/http"

	"canopy/server/internal/identity"
	"canopy/server/internal/platform"
	"github.com/jackc/pgx/v5/pgtype"
)

func (a *Auth) handleOIDCSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	cfg, err := a.oidc.Settings(r.Context(), p.OwnerID)
	if err != nil {
		a.userError(w, r, err)
		return
	}
	writeJSON(w, 200, cfg)
}
func (a *Auth) handleOIDCSave(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	var in identity.OIDCInput
	if !a.decode(w, r, &in) || !a.passwordTry(w, r, p, in.CurrentPassword) {
		return
	}
	cfg, err := a.oidc.Save(r.Context(), p.OwnerID, p.UserID, in)
	if err != nil {
		known := false
		for _, e := range []error{identity.ErrAccess, identity.ErrConflict, identity.ErrNeedsPassword, identity.ErrInvalidCredential, identity.ErrAdminNoPassword, identity.ErrBusy, identity.ErrScopes} {
			known = known || errors.Is(err, e)
		}
		if !known {
			platform.WriteProblem(w, r, a.log, 400, "INVALID_CONNECTION", "Check the issuer, client ID and secret. Changing issuer or client ID requires entering the secret again. SSO requires an HTTPS public URL.")
			return
		}
		a.userError(w, r, err)
		return
	}
	a.log.Info("auth.oidc_settings_changed", "actor_id", uuidString(p.UserID))
	writeJSON(w, 200, cfg)
}
func (a *Auth) handleOIDCTest(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	// With a body it tests what is typed in the form; without one, what is saved.
	var draft *identity.OIDCInput
	if r.ContentLength != 0 {
		draft = &identity.OIDCInput{}
		if !a.decode(w, r, draft) {
			return
		}
	}
	if !a.limiter.Allow("oidc-test:" + uuidString(p.UserID)) {
		platform.WriteProblem(w, r, a.log, http.StatusTooManyRequests, "RATE_LIMITED", "Too many tests. Wait a few minutes and try again.")
		return
	}
	check, err := a.oidc.Test(r.Context(), p.OwnerID, draft)
	if err != nil {
		a.userError(w, r, err)
		return
	}
	if check.Works == nil || !*check.Works {
		a.log.Warn("auth.oidc_test_did_not_succeed", "reason", check.Reason)
	}
	writeJSON(w, 200, check)
}
func (a *Auth) handleOIDCDisconnect(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	id := asUUID(r.PathValue("id"))
	if !id.Valid {
		a.userError(w, r, identity.ErrInput)
		return
	}
	if err := a.oidc.Disconnect(r.Context(), p.OwnerID, p.UserID, id); err != nil {
		a.userError(w, r, err)
		return
	}
	a.log.Info("auth.oidc_disconnected", "actor_id", uuidString(p.UserID), "user_id", uuidString(id))
	writeJSON(w, 200, map[string]bool{"disconnected": true})
}
func (a *Auth) oidcCookie(w http.ResponseWriter, value string, remove bool) {
	age := 300
	if remove {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: "canopy_oidc", Value: value, Path: "/api/auth/oidc", HttpOnly: true, Secure: a.cfg.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: age})
}
func (a *Auth) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	if !a.allowAddress(w, r, "oidc") {
		return
	}
	var owner pgtype.UUID
	if err := a.users.Pool.QueryRow(r.Context(), "SELECT id FROM owner ORDER BY created_at LIMIT 1").Scan(&owner); err != nil {
		http.Redirect(w, r, "/login?oidc=failed", 303)
		return
	}
	target, _, browser, err := a.oidc.Start(r.Context(), owner, pgtype.UUID{}, pgtype.UUID{})
	if err != nil {
		http.Redirect(w, r, "/login?oidc=failed", 303)
		return
	}
	a.oidcCookie(w, browser, false)
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target, 303)
}

// currentPassword reads the confirmation for connecting and disconnecting.
func (a *Auth) currentPassword(w http.ResponseWriter, r *http.Request, p Principal) (password string, ok bool) {
	var in struct {
		CurrentPassword string `json:"currentPassword"`
	}
	ok = a.decode(w, r, &in) && a.passwordTry(w, r, p, in.CurrentPassword)
	return in.CurrentPassword, ok
}
func (a *Auth) handleOIDCLink(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	password, ok := a.currentPassword(w, r, p)
	if !ok {
		return
	}
	target, browser, err := a.oidc.Link(r.Context(), p.OwnerID, p.UserID, p.SessionID, password)
	if errors.Is(err, identity.ErrOIDC) {
		platform.WriteProblem(w, r, a.log, 400, "CONNECTION_FAILED", "Could not start SSO. Check the connection and HTTPS public URL.")
		return
	}
	if err != nil {
		a.userError(w, r, err)
		return
	}
	a.oidcCookie(w, browser, false)
	writeJSON(w, 200, map[string]string{"url": target})
}
func (a *Auth) handleOIDCUnlink(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	password, ok := a.currentPassword(w, r, p)
	if !ok {
		return
	}
	if err := a.oidc.Unlink(r.Context(), p.OwnerID, p.UserID, password); err != nil {
		a.userError(w, r, err)
		return
	}
	a.log.Info("auth.oidc_disconnected", "actor_id", uuidString(p.UserID), "user_id", uuidString(p.UserID))
	writeJSON(w, 200, map[string]bool{"disconnected": true})
}
func (a *Auth) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	cookie, err := r.Cookie("canopy_oidc")
	a.oidcCookie(w, "", true)
	if err != nil {
		http.Redirect(w, r, "/login?oidc=failed", 303)
		return
	}
	// The service consumes state once, including failed provider/code responses.
	u, sess, linked, err := a.oidc.Finish(r.Context(), r.URL.Query().Get("state"), cookie.Value, r.URL.Query().Get("code"))
	var offer *identity.ConnectOffer
	if errors.As(err, &offer) {
		a.connectCookie(w, offer.Token, false)
		http.Redirect(w, r, "/connect-account", 303)
		return
	}
	if err != nil {
		code := "failed"
		for known, name := range map[error]string{
			identity.ErrNotLinked: "unlinked", identity.ErrInvite: "invite",
			identity.ErrLinkDisabled: "disabled", identity.ErrLinkNoPassword: "nopassword", identity.ErrLinkTaken: "taken",
		} {
			if errors.Is(err, known) {
				code = name
			}
		}
		a.log.Warn("auth.oidc_refused", "reason", code)
		destination := "/login?oidc=" + code
		if current, cookieErr := r.Cookie(a.cfg.CookieName); cookieErr == nil {
			if _, sessionErr := a.sessions.Verify(r.Context(), current.Value); sessionErr == nil {
				destination = "/settings/account?oidc=failed"
			}
		}
		http.Redirect(w, r, destination, 303)
		return
	}
	a.log.Info("auth.oidc_verified", "user_id", u.ID, "linked", linked)
	if linked {
		http.Redirect(w, r, "/settings/account?oidc=linked", 303)
		return
	}
	a.setCookie(w, sess.Token)
	http.Redirect(w, r, "/", 303)
}
