package auth_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kgh852/link/internal/auth"
)

var secret = []byte("0123456789abcdef0123456789abcdef")

func roundTrip(t *testing.T, issuer, reader auth.LoginCookies, st auth.LoginState) (auth.LoginState, error) {
	t.Helper()
	rec := httptest.NewRecorder()
	issuer.Set(rec, st)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/callback", nil)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	return reader.Read(req)
}

func TestLoginStateRoundTrip(t *testing.T) {
	now := time.Now()
	c := auth.LoginCookies{Secret: secret, Now: func() time.Time { return now }}
	want := auth.LoginState{State: "s", Nonce: "n", Verifier: "v", Next: "/admin?x=1"}

	got, err := roundTrip(t, c, c, want)

	if err != nil || got != want {
		t.Errorf("got %+v err %v", got, err)
	}
}

func TestLoginCookieAttributes(t *testing.T) {
	rec := httptest.NewRecorder()
	auth.LoginCookies{Secret: secret, Now: time.Now}.Set(rec, auth.LoginState{State: "s"})

	cookie := rec.Result().Cookies()[0]
	if cookie.Name != "__Host-login" || cookie.Path != "/" || !cookie.Secure || !cookie.HttpOnly ||
		cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge != 600 || cookie.Domain != "" {
		t.Errorf("cookie %+v", cookie)
	}
	if strings.Contains(cookie.Value, "\"v\"") {
		t.Error("cookie is not encoded")
	}
}

func TestLoginStateRejections(t *testing.T) {
	now := time.Now()
	c := auth.LoginCookies{Secret: secret, Now: func() time.Time { return now }}
	later := auth.LoginCookies{Secret: secret, Now: func() time.Time { return now.Add(11 * time.Minute) }}
	otherKey := auth.LoginCookies{Secret: []byte("another-secret-another-secret-xx"), Now: func() time.Time { return now }}

	if _, err := roundTrip(t, c, later, auth.LoginState{State: "s"}); err == nil {
		t.Error("expired login state accepted")
	}
	if _, err := roundTrip(t, otherKey, c, auth.LoginState{State: "s"}); err == nil {
		t.Error("login state signed with another key accepted")
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	if _, err := c.Read(req); err == nil {
		t.Error("missing cookie accepted")
	}
	for _, v := range []string{"garbage", "a.b", ".", "e30.AAAA"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: "__Host-login", Value: v})
		if _, err := c.Read(req); err == nil {
			t.Errorf("value %q accepted", v)
		}
	}
}
