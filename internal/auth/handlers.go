package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/oauth2"
)

const (
	sessionCookie = "__Host-session"
	SessionTTL    = 12 * time.Hour
	defaultNext   = "/admin"
	csrfHeader    = "X-CSRF-Token"
	csrfField     = "csrf_token"
	formType      = "application/x-www-form-urlencoded"
)

type Provider interface {
	AuthURL(ctx context.Context, state, nonce, verifier string) (string, error)
	Exchange(ctx context.Context, code, verifier, nonce string) (Identity, error)
	EndSessionURL(ctx context.Context) (string, error)
}

type SessionStore interface {
	Create(ctx context.Context, id Identity) (string, Session, error)
	Get(ctx context.Context, sessionID string) (Session, error)
	Delete(ctx context.Context, sessionID string) error
}

type Deps struct {
	Provider          Provider
	Sessions          SessionStore
	Secret            []byte
	AdminGroup        string
	Now               func() time.Time
	Logger            *slog.Logger
	OnDependencyError func(dependency string)
}

type Auth struct {
	deps  Deps
	login LoginCookies
}

func New(deps Deps) *Auth {
	return &Auth{deps: deps, login: LoginCookies{Secret: deps.Secret, Now: deps.Now}}
}

func (a *Auth) Mount(r chi.Router) {
	r.Get("/auth/login", a.startLogin)
	r.Get("/auth/callback", a.callback)
	r.With(a.RequireAdmin).Post("/auth/logout", a.logout)
	r.With(a.RequireAdmin).Get("/api/session", SessionInfo)
}

func (a *Auth) startLogin(w http.ResponseWriter, r *http.Request) {
	st := LoginState{State: randomToken(), Nonce: randomToken(), Verifier: oauth2.GenerateVerifier(), Next: safeNext(r.URL.Query().Get("next"))}
	target, err := a.deps.Provider.AuthURL(r.Context(), st.State, st.Nonce, st.Verifier)
	if err != nil {
		a.deps.OnDependencyError("oidc")
		a.deps.Logger.WarnContext(r.Context(), "login unavailable", "error", err)
		plain(w, http.StatusServiceUnavailable, "로그인 서버에 연결할 수 없습니다. 잠시 뒤 다시 시도해 주세요.")
		return
	}
	a.login.Set(w, st)
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target, http.StatusFound)
}

func (a *Auth) callback(w http.ResponseWriter, r *http.Request) {
	st, err := a.login.Read(r)
	if err != nil || subtle.ConstantTimeCompare([]byte(st.State), []byte(r.URL.Query().Get("state"))) != 1 {
		plain(w, http.StatusBadRequest, "로그인을 처음부터 다시 시작해 주세요.")
		return
	}
	a.login.Clear(w)
	if r.URL.Query().Get("error") != "" {
		plain(w, http.StatusForbidden, "로그인이 거절되었습니다.")
		return
	}
	id, err := a.deps.Provider.Exchange(r.Context(), r.URL.Query().Get("code"), st.Verifier, st.Nonce)
	if err != nil {
		a.deps.Logger.WarnContext(r.Context(), "login failed", "error", err)
		plain(w, http.StatusBadRequest, "로그인을 확인하지 못했습니다. 다시 시도해 주세요.")
		return
	}
	if !id.InGroup(a.deps.AdminGroup) {
		a.deps.Logger.InfoContext(r.Context(), "login refused, not an admin", "subject", id.Subject)
		plain(w, http.StatusForbidden, "관리자 그룹에 속한 계정이 아닙니다.")
		return
	}
	a.startSession(w, r, id, st.Next)
}

func (a *Auth) startSession(w http.ResponseWriter, r *http.Request, id Identity, next string) {
	sessionID, _, err := a.deps.Sessions.Create(r.Context(), id)
	if err != nil {
		a.deps.OnDependencyError("redis")
		a.deps.Logger.ErrorContext(r.Context(), "start session", "error", err)
		plain(w, http.StatusServiceUnavailable, "세션을 만들 수 없습니다. 잠시 뒤 다시 시도해 주세요.")
		return
	}
	setSessionCookie(w, sessionID, int(SessionTTL.Seconds()))
	http.Redirect(w, r, next, http.StatusFound)
}

func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := a.deps.Sessions.Delete(r.Context(), c.Value); err != nil {
			a.deps.OnDependencyError("redis")
			a.deps.Logger.ErrorContext(r.Context(), "end session", "error", err)
		}
	}
	setSessionCookie(w, "", -1)
	target, err := a.deps.Provider.EndSessionURL(r.Context())
	if err != nil || target == "" {
		target = "/"
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (a *Auth) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, ok := a.loadSession(r, func() { apiError(w, http.StatusUnauthorized, "login required") },
			func() { apiError(w, http.StatusServiceUnavailable, "session store unavailable") })
		if !ok {
			return
		}
		if changesState(r.Method) && !validCSRF(r, session.CSRF) {
			apiError(w, http.StatusForbidden, "missing or wrong "+csrfHeader)
			return
		}
		next.ServeHTTP(w, r.WithContext(withSession(r.Context(), session)))
	})
}

func (a *Auth) RequireAdminPage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		toLogin := func() {
			http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
		}
		unavailable := func() {
			plain(w, http.StatusServiceUnavailable, "세션 저장소에 연결할 수 없습니다. 잠시 뒤 다시 시도해 주세요.")
		}
		session, ok := a.loadSession(r, toLogin, unavailable)
		if !ok {
			return
		}
		next.ServeHTTP(w, r.WithContext(withSession(r.Context(), session)))
	})
}

func (a *Auth) loadSession(r *http.Request, missing, unavailable func()) (Session, bool) {
	session, err := a.session(r)
	if errors.Is(err, ErrNoSession) {
		missing()
		return Session{}, false
	}
	if err != nil {
		a.deps.OnDependencyError("redis")
		a.deps.Logger.ErrorContext(r.Context(), "read session", "error", err)
		unavailable()
		return Session{}, false
	}
	return session, true
}

func (a *Auth) session(r *http.Request) (Session, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return Session{}, ErrNoSession
	}
	return a.deps.Sessions.Get(r.Context(), c.Value)
}

func DevBypass(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(withSession(r.Context(), Session{Subject: "dev", Username: "dev"})))
	})
}

func SessionInfo(w http.ResponseWriter, r *http.Request) {
	s := SessionFrom(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"username": s.Username, "csrf_token": s.CSRF})
}

func validCSRF(r *http.Request, want string) bool {
	got := r.Header.Get(csrfHeader)
	if got == "" && isForm(r) {
		got = r.PostFormValue(csrfField)
	}
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func isForm(r *http.Request) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && media == formType
}

func changesState(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return defaultNext
	}
	return next
}

func setSessionCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", MaxAge: maxAge,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

type sessionKey struct{}

func withSession(ctx context.Context, s Session) context.Context {
	return context.WithValue(ctx, sessionKey{}, s)
}

func SessionFrom(ctx context.Context) Session {
	s, _ := ctx.Value(sessionKey{}).(Session)
	return s
}

func plain(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(message + "\n"))
}

func apiError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
