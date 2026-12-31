package httpx

import (
	"errors"
	"net/http"

	"canopy/server/internal/identity"
	"canopy/server/internal/platform"
)

// Connecting an account that already has the provider's username. The browser
// that signed in holds the offer in a cookie no page or other site can read.

func (a *Auth) connectCookie(w http.ResponseWriter, value string, remove bool) {
	age := 600
	if remove {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: "canopy_connect", Value: value, Path: "/api/auth/oidc", HttpOnly: true, Secure: a.cfg.CookieSecure, SameSite: http.SameSiteStrictMode, MaxAge: age})
}

// connectToken reads the offer's cookie; an empty one matches no offer.
func connectToken(r *http.Request) string {
	cookie, err := r.Cookie("canopy_connect")
	if err != nil {
		return ""
	}
	return cookie.Value
}

// connectFailed also drops the cookie of an offer that is over.
func (a *Auth) connectFailed(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, identity.ErrConnectGone) {
		a.connectCookie(w, "", true)
	}
	a.userError(w, r, err)
}
func (a *Auth) handleConnectOffer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	offer, err := a.oidc.Pending(r.Context(), connectToken(r))
	if err != nil {
		a.connectFailed(w, r, err)
		return
	}
	writeJSON(w, 200, offer)
}

// handleConnect counts tries exactly as the sign-in form does, for the same
// account and address, so this is no second way to guess.
func (a *Auth) handleConnect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.originOK(r) {
		platform.WriteProblem(w, r, a.log, 403, "ORIGIN_REJECTED", "Origin rejected")
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if !a.decode(w, r, &in) {
		return
	}
	token := connectToken(r)
	offer, err := a.oidc.Pending(r.Context(), token)
	if err != nil {
		a.connectFailed(w, r, err)
		return
	}
	if in.Password == "" {
		a.userError(w, r, identity.ErrInvalidCredential)
		return
	}
	allow, ok := a.signInBudget(r)
	account := accountKey(offer.Username)
	if !ok || !allow(account) {
		platform.WriteProblem(w, r, a.log, http.StatusTooManyRequests, "RATE_LIMITED", "Too many attempts. Wait a few minutes and try again.")
		return
	}
	u, sess, err := a.oidc.Connect(r.Context(), token, in.Password)
	if err != nil {
		if errors.Is(err, identity.ErrBusy) {
			a.limiter.Refund(account) // no password was checked
		}
		if errors.Is(err, identity.ErrInvalidCredential) {
			source, _ := a.clientIP(r)
			a.owners.LogLoginFailure(source)
		}
		a.connectFailed(w, r, err)
		return
	}
	a.limiter.Forget(account)
	a.connectCookie(w, "", true)
	a.log.Info("auth.oidc_connected", "user_id", u.ID)
	ws, err := a.owners.Workspace(r.Context(), sess.Session.OwnerID)
	if err != nil {
		a.userError(w, r, err)
		return
	}
	a.setCookie(w, sess.Token)
	a.writeSession(r.Context(), w, sess.Session, sess.CSRFToken, ws.ID)
}
func (a *Auth) handleConnectCancel(w http.ResponseWriter, r *http.Request) {
	if !a.originOK(r) {
		platform.WriteProblem(w, r, a.log, 403, "ORIGIN_REJECTED", "Origin rejected")
		return
	}
	a.connectCookie(w, "", true)
	if err := a.oidc.CancelConnect(r.Context(), connectToken(r)); err != nil {
		a.userError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"cancelled": true})
}
