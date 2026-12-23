package auth_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/kgh852/link/internal/auth"
	"github.com/kgh852/link/internal/auth/oidctest"
	"github.com/kgh852/link/internal/cache"
)

type flow struct {
	t         *testing.T
	router    chi.Router
	pageGuard func(http.Handler) http.Handler
	provider  *oidctest.Provider
	depErrs   []string
	reached   int
}

func newFlow(t *testing.T) *flow {
	return newFlowWith(t, func(d *auth.Deps) {})
}

func newFlowWith(t *testing.T, tweak func(*auth.Deps)) *flow {
	t.Helper()
	f := &flow{t: t, router: chi.NewRouter(), provider: oidctest.New(t)}
	sessions, _ := newSessions(t, redisClient(t))
	deps := auth.Deps{
		Provider:          newOIDC(f.provider),
		Sessions:          sessions,
		Secret:            secret,
		AdminGroup:        "lab-admins",
		Now:               time.Now,
		Logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		OnDependencyError: func(dep string) { f.depErrs = append(f.depErrs, dep) },
	}
	tweak(&deps)
	a := auth.New(deps)
	a.Mount(f.router)
	f.pageGuard = a.RequireAdminPage
	f.router.Group(func(r chi.Router) {
		r.Use(a.RequireAdmin)
		f.mountProbe(r)
	})
	return f
}

func (f *flow) mountProbe(r chi.Router) {
	ok := func(w http.ResponseWriter, _ *http.Request) { f.reached++; w.WriteHeader(http.StatusNoContent) }
	r.Get("/api/probe", ok)
	r.Post("/api/probe", ok)
	r.Delete("/api/probe", ok)
}

func (f *flow) do(method, target string, body io.Reader, header http.Header, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(f.t.Context(), method, target, body)
	for k, v := range header {
		req.Header[k] = v
	}
	for _, c := range cookies {
		if c != nil {
			req.AddCookie(c)
		}
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func cookieNamed(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func (f *flow) callbackFor(login oidctest.Login, next string) (*httptest.ResponseRecorder, *http.Cookie) {
	start := f.do(http.MethodGet, "/auth/login?next="+url.QueryEscape(next), nil, nil)
	if start.Code != http.StatusFound {
		f.t.Fatalf("login: %d %s", start.Code, start.Body.String())
	}
	back, _ := url.Parse(f.provider.Approve(f.t, start.Header().Get("Location"), login))
	loginCookie := cookieNamed(start, "__Host-login")
	return f.do(http.MethodGet, back.RequestURI(), nil, nil, loginCookie), loginCookie
}

func (f *flow) signIn() (*http.Cookie, string) {
	rec, _ := f.callbackFor(admin, "/admin")
	session := cookieNamed(rec, "__Host-session")
	if session == nil {
		f.t.Fatalf("no session after login: %d %s", rec.Code, rec.Body.String())
	}
	info := f.do(http.MethodGet, "/api/session", nil, nil, session)
	var body struct {
		Username string `json:"username"`
		CSRF     string `json:"csrf_token"`
	}
	_ = json.Unmarshal(info.Body.Bytes(), &body)
	return session, body.CSRF
}

func TestLoginRedirectsToTheProvider(t *testing.T) {
	f := newFlow(t)

	rec := f.do(http.MethodGet, "/auth/login", nil, nil)

	loc, _ := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusFound || !strings.HasPrefix(loc.String(), f.provider.Issuer[:len(f.provider.Issuer)-len("app/")]+"authorize") {
		t.Fatalf("status %d location %s", rec.Code, loc)
	}
	if cookieNamed(rec, "__Host-login") == nil || loc.Query().Get("state") == "" || loc.Query().Get("nonce") == "" {
		t.Error("login state not set up")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("login redirect may be cached")
	}
}

func TestEachLoginGetsFreshState(t *testing.T) {
	f := newFlow(t)
	a, _ := url.Parse(f.do(http.MethodGet, "/auth/login", nil, nil).Header().Get("Location"))
	b, _ := url.Parse(f.do(http.MethodGet, "/auth/login", nil, nil).Header().Get("Location"))
	if a.Query().Get("state") == b.Query().Get("state") || a.Query().Get("nonce") == b.Query().Get("nonce") ||
		a.Query().Get("code_challenge") == b.Query().Get("code_challenge") {
		t.Error("state, nonce or PKCE challenge reused")
	}
}

func TestSuccessfulLoginStartsASession(t *testing.T) {
	f := newFlow(t)

	rec, _ := f.callbackFor(admin, "/admin/bundles?page=2")

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/admin/bundles?page=2" {
		t.Fatalf("status %d location %q body %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	s := cookieNamed(rec, "__Host-session")
	if s == nil || s.Path != "/" || !s.Secure || !s.HttpOnly || s.SameSite != http.SameSiteLaxMode || s.MaxAge != 12*3600 || s.Domain != "" {
		t.Errorf("session cookie %+v", s)
	}
	if c := cookieNamed(rec, "__Host-login"); c == nil || c.MaxAge >= 0 {
		t.Errorf("login cookie not cleared: %+v", c)
	}
	info := f.do(http.MethodGet, "/api/session", nil, nil, s)
	if strings.Contains(info.Body.String(), s.Value) {
		t.Error("session id readable from /api/session")
	}
	if info.Code != http.StatusOK || !strings.Contains(info.Body.String(), `"username":"kgh"`) || !strings.Contains(info.Body.String(), `"csrf_token":"`) {
		t.Errorf("session info %d %s", info.Code, info.Body.String())
	}
}

func TestUnsafeNextFallsBackToAdmin(t *testing.T) {
	for _, next := range []string{"//evil.example", "https://evil.example", "/\\evil.example", "evil", ""} {
		f := newFlow(t)
		rec, _ := f.callbackFor(admin, next)
		if rec.Header().Get("Location") != "/admin" {
			t.Errorf("next %q: redirected to %q", next, rec.Header().Get("Location"))
		}
	}
}

func TestCallbackRefusals(t *testing.T) {
	t.Run("not in the admin group", func(t *testing.T) {
		f := newFlow(t)
		rec, _ := f.callbackFor(oidctest.Login{Subject: "u-2", Username: "guest", Groups: []string{"users"}}, "/admin")
		if rec.Code != http.StatusForbidden || cookieNamed(rec, "__Host-session") != nil {
			t.Errorf("status %d, session %v", rec.Code, cookieNamed(rec, "__Host-session"))
		}
	})
	t.Run("state does not match", func(t *testing.T) {
		f := newFlow(t)
		start := f.do(http.MethodGet, "/auth/login", nil, nil)
		back, _ := url.Parse(f.provider.Approve(t, start.Header().Get("Location"), admin))
		q := back.Query()
		q.Set("state", "forged")
		rec := f.do(http.MethodGet, "/auth/callback?"+q.Encode(), nil, nil, cookieNamed(start, "__Host-login"))
		if rec.Code != http.StatusBadRequest || cookieNamed(rec, "__Host-session") != nil {
			t.Errorf("status %d", rec.Code)
		}
	})
	t.Run("no login cookie", func(t *testing.T) {
		f := newFlow(t)
		start := f.do(http.MethodGet, "/auth/login", nil, nil)
		back, _ := url.Parse(f.provider.Approve(t, start.Header().Get("Location"), admin))
		if rec := f.do(http.MethodGet, back.RequestURI(), nil, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("status %d", rec.Code)
		}
	})
	t.Run("provider reports an error", func(t *testing.T) {
		f := newFlow(t)
		start := f.do(http.MethodGet, "/auth/login", nil, nil)
		state, _ := url.Parse(start.Header().Get("Location"))
		rec := f.do(http.MethodGet, "/auth/callback?error=access_denied&state="+state.Query().Get("state"), nil, nil, cookieNamed(start, "__Host-login"))
		if rec.Code != http.StatusForbidden {
			t.Errorf("status %d", rec.Code)
		}
	})
	t.Run("token fails verification", func(t *testing.T) {
		f := newFlow(t)
		l := admin
		l.Override = func(c map[string]any) { c["aud"] = "other" }
		if rec, _ := f.callbackFor(l, "/admin"); rec.Code != http.StatusBadRequest || cookieNamed(rec, "__Host-session") != nil {
			t.Errorf("status %d", rec.Code)
		}
	})
}

func TestLoginWhileProviderIsDown(t *testing.T) {
	f := newFlow(t)
	f.provider.Down.Store(true)

	rec := f.do(http.MethodGet, "/auth/login", nil, nil)

	if rec.Code != http.StatusServiceUnavailable || len(f.depErrs) != 1 || f.depErrs[0] != "oidc" {
		t.Errorf("status %d dependency errors %v", rec.Code, f.depErrs)
	}
}

func TestAdminRoutesNeedASession(t *testing.T) {
	f := newFlow(t)
	for _, c := range []*http.Cookie{nil, {Name: "__Host-session", Value: "forged"}} {
		rec := f.do(http.MethodGet, "/api/probe", nil, nil, c)
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("Content-Type") != "application/json" {
			t.Errorf("cookie %v: %d %q", c, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
	if f.reached != 0 {
		t.Error("handler reached without a session")
	}
}

func TestStateChangesNeedTheCSRFToken(t *testing.T) {
	f := newFlow(t)
	session, token := f.signIn()

	cases := []struct {
		method string
		header string
		want   int
	}{
		{http.MethodGet, "", http.StatusNoContent},
		{http.MethodPost, "", http.StatusForbidden},
		{http.MethodPost, "wrong", http.StatusForbidden},
		{http.MethodDelete, "", http.StatusForbidden},
		{http.MethodPost, token, http.StatusNoContent},
		{http.MethodDelete, token, http.StatusNoContent},
	}
	for _, tc := range cases {
		h := http.Header{}
		if tc.header != "" {
			h.Set("X-CSRF-Token", tc.header)
		}
		if rec := f.do(tc.method, "/api/probe", nil, h, session); rec.Code != tc.want {
			t.Errorf("%s with %q: %d, want %d", tc.method, tc.header, rec.Code, tc.want)
		}
	}
}

func TestCSRFTokenInAFormFieldOnlyCountsForForms(t *testing.T) {
	f := newFlow(t)
	session, token := f.signIn()

	multipart := http.Header{"Content-Type": {"multipart/form-data; boundary=x"}}
	body := "--x\r\nContent-Disposition: form-data; name=\"csrf_token\"\r\n\r\n" + token + "\r\n--x--\r\n"
	if rec := f.do(http.MethodPost, "/api/probe", strings.NewReader(body), multipart, session); rec.Code != http.StatusForbidden {
		t.Errorf("multipart body was parsed for the token: %d", rec.Code)
	}
}

func TestSessionStoreOutageIsNotALogout(t *testing.T) {
	dead, _ := cache.Open("redis://127.0.0.1:1/0")
	t.Cleanup(func() { _ = dead.Close() })
	f := newFlowWith(t, func(d *auth.Deps) { d.Sessions = auth.NewSessions(dead, "x:", time.Hour) })

	rec := f.do(http.MethodGet, "/api/probe", nil, nil, &http.Cookie{Name: "__Host-session", Value: "abc"})

	if rec.Code != http.StatusServiceUnavailable || len(f.depErrs) != 1 || f.depErrs[0] != "redis" {
		t.Errorf("status %d dependency errors %v", rec.Code, f.depErrs)
	}
}

func TestLogout(t *testing.T) {
	f := newFlow(t)
	session, token := f.signIn()
	form := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}

	if rec := f.do(http.MethodPost, "/auth/logout", strings.NewReader(""), form, session); rec.Code != http.StatusForbidden {
		t.Errorf("logout without token: %d", rec.Code)
	}
	rec := f.do(http.MethodPost, "/auth/logout", strings.NewReader(url.Values{"csrf_token": {token}}.Encode()), form, session)

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != f.provider.EndSessionURL() {
		t.Fatalf("status %d location %q", rec.Code, rec.Header().Get("Location"))
	}
	if c := cookieNamed(rec, "__Host-session"); c == nil || c.MaxAge >= 0 {
		t.Errorf("session cookie not cleared: %+v", c)
	}
	if after := f.do(http.MethodGet, "/api/probe", nil, nil, session); after.Code != http.StatusUnauthorized {
		t.Errorf("old cookie after logout: %d", after.Code)
	}
}

func TestDevBypass(t *testing.T) {
	r := chi.NewRouter()
	reached := 0
	r.Group(func(r chi.Router) {
		r.Use(auth.DevBypass)
		r.Post("/api/probe", func(w http.ResponseWriter, _ *http.Request) { reached++ })
		r.Get("/api/session", auth.SessionInfo)
	})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/probe", nil))
	info := httptest.NewRecorder()
	r.ServeHTTP(info, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/session", nil))

	if reached != 1 || !strings.Contains(info.Body.String(), `"username":"dev"`) {
		t.Errorf("reached %d, session %s", reached, info.Body.String())
	}
}

type emptyTokenStore struct{ auth.SessionStore }

func (emptyTokenStore) Get(context.Context, string) (auth.Session, error) {
	return auth.Session{Subject: "u"}, nil
}

func TestSessionWithoutCSRFTokenCannotChangeState(t *testing.T) {
	f := newFlowWith(t, func(d *auth.Deps) { d.Sessions = emptyTokenStore{} })

	rec := f.do(http.MethodPost, "/api/probe", nil, nil, &http.Cookie{Name: "__Host-session", Value: "abc"})

	if rec.Code != http.StatusForbidden {
		t.Errorf("empty token matched an empty header: %d", rec.Code)
	}
}

func TestPagesSendVisitorsWithoutASessionToLogin(t *testing.T) {
	f := newFlow(t)
	reached := 0
	f.router.With(f.pageGuard).Get("/admin/links/{id}", func(w http.ResponseWriter, _ *http.Request) { reached++ })

	rec := f.do(http.MethodGet, "/admin/links/2?tab=files", nil, nil)

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/auth/login?next=%2Fadmin%2Flinks%2F2%3Ftab%3Dfiles" || reached != 0 {
		t.Errorf("status %d location %q reached %d", rec.Code, rec.Header().Get("Location"), reached)
	}
	session, _ := f.signIn()
	if rec := f.do(http.MethodGet, "/admin/links/2", nil, nil, session); rec.Code != http.StatusOK || reached != 1 {
		t.Errorf("with session: %d reached %d", rec.Code, reached)
	}
}

func TestPagesDuringSessionStoreOutage(t *testing.T) {
	dead, _ := cache.Open("redis://127.0.0.1:1/0")
	t.Cleanup(func() { _ = dead.Close() })
	f := newFlowWith(t, func(d *auth.Deps) { d.Sessions = auth.NewSessions(dead, "x:", time.Hour) })
	f.router.With(f.pageGuard).Get("/admin", func(http.ResponseWriter, *http.Request) {})

	rec := f.do(http.MethodGet, "/admin", nil, nil, &http.Cookie{Name: "__Host-session", Value: "abc"})

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503 rather than a login loop", rec.Code)
	}
}

func TestPagesWhileRedisCircuitIsOpen(t *testing.T) {
	dead, _ := cache.Open("redis://127.0.0.1:1/0")
	t.Cleanup(func() { _ = dead.Close() })
	dead.AddHook(cache.NewBreaker(cache.BreakerOptions{Threshold: 1, Cooldown: time.Hour, Now: time.Now, OnChange: func(bool) {}}))
	_ = dead.Ping(t.Context()).Err()
	f := newFlowWith(t, func(d *auth.Deps) { d.Sessions = auth.NewSessions(dead, "x:", time.Hour) })
	f.router.With(f.pageGuard).Get("/admin", func(http.ResponseWriter, *http.Request) {})

	rec := f.do(http.MethodGet, "/admin", nil, nil, &http.Cookie{Name: "__Host-session", Value: "abc"})

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503 while redis is skipped", rec.Code)
	}
}
