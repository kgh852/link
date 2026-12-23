package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/kgh852/link/internal/auth/oidctest"
	"github.com/kgh852/link/internal/store/storetest"
)

func cookieIn(r reply, name string) *http.Cookie {
	for _, c := range r.cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestAdminSignsInThroughOIDCAndUsesTheAPI(t *testing.T) {
	redisURL := os.Getenv("LINK_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("LINK_TEST_REDIS_URL not set")
	}
	idp := oidctest.New(t)
	env := validEnv(storetest.New(t).URL, "")
	env["LINK_REDIS_URL"], env["LINK_OIDC_ISSUER"] = redisURL, idp.Issuer
	env["LINK_OIDC_CLIENT_ID"], env["LINK_OIDC_CLIENT_SECRET"] = oidctest.ClientID, oidctest.ClientSecret
	addr, _ := startApp(t, env)
	site := "http://" + addr

	start := send(t, http.MethodGet, site+"/auth/login", "", "")
	back, _ := url.Parse(idp.Approve(t, start.location, oidctest.Login{Subject: "u-1", Username: "kgh", Groups: []string{"lab-admins"}}))
	if back.Host != "localhost:8080" || back.Path != "/auth/callback" {
		t.Fatalf("redirect_uri %s, want LINK_BASE_URL + /auth/callback", back)
	}
	done := send(t, http.MethodGet, site+back.RequestURI(), "", "", cookieIn(start, "__Host-login"))
	session := cookieIn(done, "__Host-session")
	if done.status != http.StatusFound || session == nil {
		t.Fatalf("callback %d %s", done.status, done.body)
	}
	var info struct {
		CSRF string `json:"csrf_token"`
	}
	_ = json.Unmarshal([]byte(send(t, http.MethodGet, site+"/api/session", "", "", session).body), &info)

	create := func(token string) int {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, site+"/api/bundles", strings.NewReader(`{"title":"x"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", token)
		req.AddCookie(session)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := create(""); got != http.StatusForbidden {
		t.Errorf("without CSRF token: %d, want 403", got)
	}
	if got := create(info.CSRF); got != http.StatusCreated {
		t.Errorf("with CSRF token: %d, want 201", got)
	}
}

func TestAdminPageSendsToLoginAndBack(t *testing.T) {
	redisURL := os.Getenv("LINK_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("LINK_TEST_REDIS_URL not set")
	}
	idp := oidctest.New(t)
	env := validEnv(storetest.New(t).URL, "")
	env["LINK_REDIS_URL"], env["LINK_OIDC_ISSUER"] = redisURL, idp.Issuer
	env["LINK_OIDC_CLIENT_ID"], env["LINK_OIDC_CLIENT_SECRET"] = oidctest.ClientID, oidctest.ClientSecret
	addr, _ := startApp(t, env)
	site := "http://" + addr

	first := send(t, http.MethodGet, site+"/admin/links?q=x", "", "")
	if first.status != http.StatusSeeOther || first.location != "/auth/login?next=%2Fadmin%2Flinks%3Fq%3Dx" {
		t.Fatalf("anonymous /admin: %d %q", first.status, first.location)
	}
	start := send(t, http.MethodGet, site+first.location, "", "")
	back, _ := url.Parse(idp.Approve(t, start.location, oidctest.Login{Subject: "u-1", Username: "kgh", Groups: []string{"lab-admins"}}))
	done := send(t, http.MethodGet, site+back.RequestURI(), "", "", cookieIn(start, "__Host-login"))
	if done.location != "/admin/links?q=x" {
		t.Errorf("after login: %q, want the page that sent us", done.location)
	}

	session := cookieIn(done, "__Host-session")
	page := send(t, http.MethodGet, site+done.location, "", "", session)
	var info struct {
		CSRF string `json:"csrf_token"`
	}
	_ = json.Unmarshal([]byte(send(t, http.MethodGet, site+"/api/session", "", "", session).body), &info)
	if page.status != http.StatusOK || info.CSRF == "" || !strings.Contains(page.body, `<meta name="csrf-token" content="`+info.CSRF+`">`) || !strings.Contains(page.body, "kgh") {
		t.Errorf("admin page %d without the session's CSRF token", page.status)
	}
	if api := send(t, http.MethodGet, site+"/api/links", "", ""); api.status != http.StatusUnauthorized {
		t.Errorf("API without a session: %d, want 401 not a redirect", api.status)
	}
}
