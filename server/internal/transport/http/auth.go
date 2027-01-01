// Package httpx carries transport-layer HTTP endpoints: the auth surface,
// the owner-scoped request principal, CSRF/Origin guards and the private
// media/export authorization hooks. Bytes and cookies live here, never in
// the business graph (02-architecture).
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	dbgen "canopy/server/db/generated"
	"canopy/server/internal/identity"
	"canopy/server/internal/platform"
)

type Auth struct {
	owners   *identity.OwnerService
	sessions *identity.SessionManager
	limiter  *identity.Limiter // accounts
	// addresses is apart, so made-up addresses cannot push out account counters.
	addresses *identity.Limiter
	// strangers holds the sign-ins from unknown browsers that are being checked.
	strangers chan struct{}
	cfg       identity.SessionConfig
	log       *slog.Logger
	users     *identity.Users
	oidc      *identity.OIDC
	// Logs holds recent server messages for instance administrators. Optional.
	Logs *platform.LogBuffer
}

func NewAuth(owners *identity.OwnerService, sessions *identity.SessionManager, limiter *identity.Limiter, cfg identity.SessionConfig, log *slog.Logger) *Auth {
	return &Auth{owners: owners, sessions: sessions, limiter: limiter, addresses: limiter.NewSibling(), strangers: make(chan struct{}, identity.StrangerTurns), cfg: cfg, log: log}
}

// Register mounts password/session endpoints and private-content guards.
// EnableUsers adds first-run setup, administration and OIDC. The media/export
// handlers are guards only: later tasks attach byte handlers behind the
// same RequirePrincipal, and 501 is honest PENDING semantics, never a
// success stub.
func (a *Auth) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/login", a.handleLogin)
	mux.HandleFunc("GET /api/auth/session", a.handleSession)
	mux.HandleFunc("POST /api/auth/logout", a.RequirePrincipal(a.handleLogout))
	mux.HandleFunc("POST /api/auth/password", a.RequirePrincipal(a.handlePassword))
	mux.HandleFunc("GET /api/media/{path...}", a.RequirePrincipal(a.notImplemented))
	// guard for every export subroute; the real download handler is
	// mounted on the exact pattern by the composition root and wins here
	mux.HandleFunc("GET /api/exports/{id}/{action...}", a.RequirePrincipal(a.notImplemented))
}

// Principal is the owner-scoped request identity injected by
// RequirePrincipal; downstream tasks read it instead of parsing cookies.
type Principal struct {
	OwnerID     pgtype.UUID
	WorkspaceID pgtype.UUID
	SessionID   pgtype.UUID
	CSRFToken   string
	UserID      pgtype.UUID
	Role        string
	// InstanceAdmin manages the installation; Role covers only the garden.
	InstanceAdmin bool
}

type principalKey struct{}

func (a *Auth) RequirePrincipal(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, ok := a.sessionFromRequest(w, r)
		if !ok {
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !a.originOK(r) {
				platform.WriteProblem(w, r, a.log, http.StatusForbidden, "ORIGIN_REJECTED", "Origin rejected")
				return
			}
			if !identity.MatchesCSRF(sess, r.Header.Get("X-CSRF-Token")) {
				platform.WriteProblem(w, r, a.log, http.StatusForbidden, "CSRF_REJECTED", "CSRF token rejected")
				return
			}
		}
		ws, err := a.owners.Workspace(r.Context(), sess.OwnerID)
		if err != nil {
			platform.WriteProblem(w, r, a.log, http.StatusInternalServerError, "INTERNAL", "Internal server error")
			return
		}
		userID, role, instanceAdmin := sess.OwnerID, "ADMIN", true
		if a.users != nil {
			u, err := a.users.ForSession(r.Context(), sess)
			if err != nil || u.Disabled {
				platform.WriteProblem(w, r, a.log, 401, "UNAUTHENTICATED", "Not authenticated")
				return
			}
			userID = pgtype.UUID{Bytes: uuid.MustParse(u.ID), Valid: true}
			role, instanceAdmin = u.Role, u.InstanceAdmin
		}
		ctx := context.WithValue(r.Context(), principalKey{}, Principal{
			UserID: userID, Role: role, InstanceAdmin: instanceAdmin,
			OwnerID:     sess.OwnerID,
			WorkspaceID: ws.ID,
			SessionID:   sess.ID,
			CSRFToken:   sess.CsrfToken,
		})
		next(w, r.WithContext(ctx))
	}
}

func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// beginSignIn counts a password try before the password is checked. It writes
// the answer itself when this try must wait. account is the key it was counted
// under; call done once the password has been checked.
//
// A browser that signed in to this account before has a count of its own, so
// strangers cannot use it up. Everyone else shares the account's count:
//   - Behind a trusted proxy each device is limited first, so the account allows
//     ten times as many and one device cannot use them all up.
//   - Otherwise everyone may share one address, so using that up refuses nobody.
//     It only lowers how many tries each account has left.
func (a *Auth) beginSignIn(w http.ResponseWriter, r *http.Request, username string) (account string, done func(), ok bool) {
	known := false
	if a.users != nil {
		mark := ""
		if cookie, err := r.Cookie(knownBrowserCookie); err == nil {
			mark = cookie.Value
		}
		var err error
		// A blank username is the first account's, and counts as that one.
		if username, known, err = a.users.SigningIn(r.Context(), username, mark); err != nil {
			a.userError(w, r, err)
			return "", nil, false
		}
	}
	limited := func() (string, func(), bool) {
		platform.WriteProblem(w, r, a.log, http.StatusTooManyRequests, "RATE_LIMITED", "Too many attempts. Wait a few minutes and try again.")
		return "", nil, false
	}
	username = username[:min(len(username), 64)] // no longer one exists, and the limiter keeps it
	account = "account:" + username
	if known {
		account = "known:" + username
		if !a.limiter.Allow(account) {
			return limited()
		}
		return account, func() {}, true
	}
	allow := a.limiter.Allow
	source, vouched := a.clientIP(r)
	if !a.addresses.Allow("ip:" + network(source)) {
		if vouched {
			return limited()
		}
		allow = a.limiter.AllowFew
	} else if vouched {
		allow = a.limiter.AllowMany
	}
	if !allow(account) {
		return limited()
	}
	select {
	case a.strangers <- struct{}{}:
		return account, func() { <-a.strangers }, true
	default:
		a.limiter.Refund(account) // no password was checked
		a.userError(w, r, identity.ErrBusy)
		return "", nil, false
	}
}

func (a *Auth) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !a.originOK(r) {
		platform.WriteProblem(w, r, a.log, http.StatusForbidden, "ORIGIN_REJECTED", "Origin rejected")
		return
	}
	// JSON-only: form-encoded submissions are the classic CSRF vector.
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		platform.WriteProblem(w, r, a.log, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Expected application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	var body struct {
		Password string `json:"password"`
		Username string `json:"username"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		platform.WriteProblem(w, r, a.log, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}
	account, done, ok := a.beginSignIn(w, r, body.Username)
	if !ok {
		return
	}
	defer done()
	var sess identity.IssuedSession
	var owner dbgen.Owner
	var err error
	if a.users != nil {
		var u identity.User
		u, sess, err = a.users.Login(r.Context(), body.Username, body.Password)
		owner.ID = sess.Session.OwnerID
		if err == nil {
			a.log.Info("auth.login_success", "user_id", u.ID)
		}
	} else {
		owner, sess, err = a.owners.Login(r.Context(), body.Password)
	}
	if errors.Is(err, identity.ErrBusy) {
		a.limiter.Refund(account) // no password was checked
		a.userError(w, r, err)
		return
	}
	if errors.Is(err, identity.ErrInvalidCredential) {
		// generic for unknown owner AND wrong password; no enumeration
		a.logWrongPassword(r)
		platform.WriteProblem(w, r, a.log, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid credentials")
		return
	}
	if err != nil {
		platform.WriteProblem(w, r, a.log, http.StatusInternalServerError, "INTERNAL", "Internal server error")
		return
	}
	a.limiter.Forget(account)
	ws, err := a.owners.Workspace(r.Context(), owner.ID)
	if err != nil {
		platform.WriteProblem(w, r, a.log, http.StatusInternalServerError, "INTERNAL", "Internal server error")
		return
	}
	a.setCookie(w, sess.Token)
	a.writeSession(r.Context(), w, sess.Session, sess.CSRFToken, ws.ID)
}

// logWrongPassword names where it came from, never what was typed.
func (a *Auth) logWrongPassword(r *http.Request) {
	source, _ := a.clientIP(r)
	a.log.Warn("auth.wrong_password", "source", source, "path", r.URL.Path)
}

func (a *Auth) handleSession(w http.ResponseWriter, r *http.Request) {
	sess, ok := a.sessionFromRequest(w, r)
	if !ok {
		return
	}
	ws, err := a.owners.Workspace(r.Context(), sess.OwnerID)
	if err != nil {
		platform.WriteProblem(w, r, a.log, http.StatusInternalServerError, "INTERNAL", "Internal server error")
		return
	}
	// the CSRF synchronizer token is returned only after authentication
	// and must remain retrievable after a page reload (03-contracts)
	a.writeSession(r.Context(), w, sess, sess.CsrfToken, ws.ID)
}

func (a *Auth) handleLogout(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	if err := a.sessions.Revoke(r.Context(), p.SessionID, p.OwnerID); err != nil && !errors.Is(err, identity.ErrSessionNotFound) {
		platform.WriteProblem(w, r, a.log, http.StatusInternalServerError, "INTERNAL", "Internal server error")
		return
	}
	a.clearCookie(w)
	a.log.Info("auth.logout", "owner_id", uuidString(p.OwnerID), "session_id", uuidString(p.SessionID))
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"authenticated":false}`))
}

func (a *Auth) handlePassword(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		platform.WriteProblem(w, r, a.log, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}
	if !a.passwordTry(w, r, p, body.CurrentPassword) {
		return
	}
	var sess identity.IssuedSession
	var err error
	if a.users != nil {
		sess, err = a.users.ChangePassword(r.Context(), p.OwnerID, p.UserID, body.CurrentPassword, body.NewPassword)
		if err == nil {
			a.log.Info("auth.password_change", "user_id", uuidString(p.UserID))
		}
	} else {
		_, sess, err = a.owners.ChangePassword(r.Context(), p.OwnerID, body.CurrentPassword, body.NewPassword)
	}
	switch {
	case errors.Is(err, identity.ErrBusy):
		a.userError(w, r, err)
		return
	case errors.Is(err, identity.ErrInvalidCredential):
		a.logWrongPassword(r)
		platform.WriteProblem(w, r, a.log, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid credentials")
		return
	case errors.Is(err, identity.ErrInvalidPassword), errors.Is(err, identity.ErrInput):
		// generic rejection; the attempted password never reaches client or log
		platform.WriteProblem(w, r, a.log, http.StatusBadRequest, "INVALID_REQUEST", "Password rejected")
		return
	case err != nil:
		platform.WriteProblem(w, r, a.log, http.StatusInternalServerError, "INTERNAL", "Internal server error")
		return
	}
	a.setCookie(w, sess.Token)
	a.writeSession(r.Context(), w, sess.Session, sess.CSRFToken, p.WorkspaceID)
}

func (a *Auth) notImplemented(w http.ResponseWriter, r *http.Request) {
	platform.WriteProblem(w, r, a.log, http.StatusNotImplemented, "NOT_IMPLEMENTED", "Not implemented")
}

// sessionFromRequest resolves the cookie; on any failure the cookie is
// cleared and a generic 401 written.
func (a *Auth) sessionFromRequest(w http.ResponseWriter, r *http.Request) (dbgen.Session, bool) {
	cookie, err := r.Cookie(a.cfg.CookieName)
	if err != nil {
		platform.WriteProblem(w, r, a.log, http.StatusUnauthorized, "UNAUTHENTICATED", "Not authenticated")
		return dbgen.Session{}, false
	}
	sess, err := a.sessions.Verify(r.Context(), cookie.Value)
	if errors.Is(err, identity.ErrSessionExpired) {
		a.clearCookie(w)
		// SESSION_EXPIRED only reflects what the client itself presented
		// (a stale cookie), so it leaks nothing; the client uses it to
		// explain the redirect after a cold load.
		platform.WriteProblem(w, r, a.log, http.StatusUnauthorized, "SESSION_EXPIRED", "Not authenticated")
		return dbgen.Session{}, false
	}
	if err != nil {
		platform.WriteProblem(w, r, a.log, http.StatusInternalServerError, "INTERNAL", "Internal server error")
		return dbgen.Session{}, false
	}
	return sess, true
}

// originOK enforces strict Origin matching: when a browser sends Origin on
// a state-changing request it must equal this request's scheme://host.
// Non-browser clients omit Origin; SameSite=Lax plus the CSRF synchronizer
// token cover the rest. X-Forwarded-Proto is honored only when the
// operator declared a trusted proxy (CANOPY_TRUST_PROXY=1).
func (a *Auth) originOK(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if a.cfg.TrustProxyProto {
		if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
			scheme = p
		}
	}
	return origin == scheme+"://"+r.Host
}

type sessionResponse struct {
	Authenticated bool   `json:"authenticated"`
	CSRFToken     string `json:"csrfToken,omitempty"`
	ExpiresAt     string `json:"expiresAt,omitempty"`
	WorkspaceID   string `json:"workspaceId,omitempty"`
	// Version is the release this server was built as, for the account menu.
	Version string         `json:"version"`
	User    *identity.User `json:"user,omitempty"`
}

func (a *Auth) writeSession(ctx context.Context, w http.ResponseWriter, s dbgen.Session, csrf string, workspaceID pgtype.UUID) {
	expires := ""
	if s.ExpiresAt.Valid {
		expires = s.ExpiresAt.Time.UTC().Format(time.RFC3339)
	}
	var user *identity.User
	if a.users != nil {
		u, err := a.users.ForSession(ctx, s)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		user = &u
		a.rememberBrowser(ctx, w, s)
	}
	writeJSON(w, http.StatusOK, sessionResponse{
		User:          user,
		Authenticated: true,
		CSRFToken:     csrf,
		ExpiresAt:     expires,
		WorkspaceID:   uuidString(workspaceID),
		Version:       platform.Version(),
	})
}

func (a *Auth) setCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     a.cfg.CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(a.cfg.AbsoluteTimeout.Seconds()),
	})
}

const knownBrowserCookie = "canopy_known_browser"

// rememberBrowser also runs each time the page loads, so browsers that were
// signed in before marks existed get theirs.
func (a *Auth) rememberBrowser(ctx context.Context, w http.ResponseWriter, s dbgen.Session) {
	mark, err := a.users.BrowserMark(ctx, s)
	if err != nil {
		a.log.Warn("auth.known_browser", "err", err)
		return
	}
	if mark == "" {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     knownBrowserCookie,
		Value:    mark,
		Path:     "/api/auth",
		HttpOnly: true,
		Secure:   a.cfg.CookieSecure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(identity.BrowserLifetime.Seconds()),
	})
}

func (a *Auth) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     a.cfg.CookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0).UTC(),
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// The bundled web server names the device a request came from and the machine
// that connected to it. It always overwrites whatever the client sent. The two
// differ only when that machine is a proxy listed in CANOPY_TRUSTED_PROXY.
const (
	ClientIPHeader = "X-Canopy-Client-IP"
	PeerIPHeader   = "X-Canopy-Peer-IP"
)

// clientIP is what rate limits count by, so a client must not be able to choose
// it. The headers count only from the web server inside the same container;
// anyone else is known by the address they connect from. vouched is true when a
// trusted proxy named the device, so the address is not shared by everyone.
func (a *Auth) clientIP(r *http.Request) (address string, vouched bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr, false
	}
	if a.cfg.TrustProxyProto && net.ParseIP(host).IsLoopback() {
		if ip := net.ParseIP(r.Header.Get(ClientIPHeader)); ip != nil {
			peer := net.ParseIP(r.Header.Get(PeerIPHeader))
			return ip.String(), peer != nil && !peer.Equal(ip)
		}
	}
	return host, false
}

// network is what to count an address by. One household or server usually holds
// a whole IPv6 /64, so counting single addresses there would limit nothing.
func network(address string) string {
	ip, err := netip.ParseAddr(address)
	if err != nil || ip.Unmap().Is4() {
		return address
	}
	prefix, _ := ip.WithZone("").Prefix(64)
	return prefix.String()
}

// allowAddress limits the public calls that check a one-use token or start
// single sign-on. No account is being guessed at, so an address everyone may
// share is not limited: one person could stop the rest from getting in.
func (a *Auth) allowAddress(w http.ResponseWriter, r *http.Request, action string) bool {
	address, vouched := a.clientIP(r)
	if a.addresses.Allow(action+":"+network(address)) || !vouched {
		return true
	}
	platform.WriteProblem(w, r, a.log, http.StatusTooManyRequests, "RATE_LIMITED", "Too many attempts. Wait a few minutes and try again.")
	return false
}

func uuidString(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	return uuid.UUID(u.Bytes).String()
}

// WithPrincipal is for trusted in-process adapters after independent identity
// verification. Public HTTP handlers still require their own authentication.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}
