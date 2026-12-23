package auth_test

import (
	"context"
	"net/url"
	"slices"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/kgh852/link/internal/auth"
	"github.com/kgh852/link/internal/auth/oidctest"
)

const redirectURL = "https://go.example/auth/callback"

func newOIDC(p *oidctest.Provider) *auth.OIDC {
	return auth.NewOIDC(auth.OIDCConfig{
		Issuer: p.Issuer, ClientID: oidctest.ClientID, ClientSecret: oidctest.ClientSecret, RedirectURL: redirectURL,
	})
}

func login(t *testing.T, o *auth.OIDC, p *oidctest.Provider, l oidctest.Login) (auth.Identity, error) {
	t.Helper()
	verifier := oauth2.GenerateVerifier()
	authURL, err := o.AuthURL(t.Context(), "state-1", "nonce-1", verifier)
	if err != nil {
		t.Fatal(err)
	}
	back, _ := url.Parse(p.Approve(t, authURL, l))
	return o.Exchange(t.Context(), back.Query().Get("code"), verifier, "nonce-1")
}

var admin = oidctest.Login{Subject: "u-1", Username: "kgh", Groups: []string{"users", "lab-admins"}}

func TestDiscoveryWaitsForTheFirstLogin(t *testing.T) {
	p := oidctest.New(t)
	o := newOIDC(p)
	if p.Discoveries.Load() != 0 {
		t.Fatal("discovered at construction")
	}

	for range 2 {
		if _, err := o.AuthURL(t.Context(), "s", "n", "v"); err != nil {
			t.Fatal(err)
		}
	}

	if p.Discoveries.Load() != 1 {
		t.Errorf("discovered %d times, want once", p.Discoveries.Load())
	}
}

func TestFailedDiscoveryIsRetried(t *testing.T) {
	p := oidctest.New(t)
	o := newOIDC(p)
	p.Down.Store(true)
	if _, err := o.AuthURL(t.Context(), "s", "n", "v"); err == nil {
		t.Fatal("want an error while the provider is down")
	}

	p.Down.Store(false)

	if _, err := o.AuthURL(t.Context(), "s", "n", "v"); err != nil {
		t.Errorf("after recovery: %v", err)
	}
}

func TestDiscoveryOutlivesTheRequestThatTriggeredIt(t *testing.T) {
	p := oidctest.New(t)
	o := newOIDC(p)
	ctx, cancel := context.WithCancel(t.Context())
	if _, err := o.AuthURL(ctx, "s", "n", "v"); err != nil {
		t.Fatal(err)
	}
	cancel()

	if _, err := login(t, o, p, admin); err != nil {
		t.Errorf("keys could not be fetched after the first request ended: %v", err)
	}
}

func TestAuthURL(t *testing.T) {
	p := oidctest.New(t)

	raw, err := newOIDC(p).AuthURL(t.Context(), "the-state", "the-nonce", "the-verifier")

	if err != nil {
		t.Fatal(err)
	}
	q, _ := url.Parse(raw)
	v := q.Query()
	if v.Get("state") != "the-state" || v.Get("nonce") != "the-nonce" || v.Get("redirect_uri") != redirectURL ||
		v.Get("scope") != "openid profile" || v.Get("code_challenge_method") != "S256" || v.Get("code_challenge") == "" {
		t.Errorf("query %v", v)
	}
}

func TestLoginReturnsIdentity(t *testing.T) {
	p := oidctest.New(t)

	id, err := login(t, newOIDC(p), p, admin)

	if err != nil {
		t.Fatal(err)
	}
	if id.Subject != "u-1" || id.Username != "kgh" || !slices.Equal(id.Groups, admin.Groups) {
		t.Errorf("identity %+v", id)
	}
	if !id.InGroup("lab-admins") || id.InGroup("lab") {
		t.Error("group check wrong")
	}
}

func TestRejectedTokens(t *testing.T) {
	cases := map[string]func(map[string]any){
		"wrong nonce":    func(c map[string]any) { c["nonce"] = "other" },
		"wrong audience": func(c map[string]any) { c["aud"] = "another-app" },
		"expired":        func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() },
		"wrong issuer":   func(c map[string]any) { c["iss"] = "https://evil.example/app/" },
	}
	for name, override := range cases {
		t.Run(name, func(t *testing.T) {
			p := oidctest.New(t)
			l := admin
			l.Override = override
			if _, err := login(t, newOIDC(p), p, l); err == nil {
				t.Error("token accepted")
			}
		})
	}
}

func TestTokenSignedByAnotherKeyIsRejected(t *testing.T) {
	p := oidctest.New(t)
	p.SignWithUnknownKey(t)

	if _, err := login(t, newOIDC(p), p, admin); err == nil {
		t.Error("token accepted")
	}
}

func TestWrongVerifierIsRejected(t *testing.T) {
	p := oidctest.New(t)
	o := newOIDC(p)
	authURL, _ := o.AuthURL(t.Context(), "s", "nonce-1", oauth2.GenerateVerifier())
	back, _ := url.Parse(p.Approve(t, authURL, admin))

	if _, err := o.Exchange(t.Context(), back.Query().Get("code"), oauth2.GenerateVerifier(), "nonce-1"); err == nil {
		t.Error("code exchanged with another verifier")
	}
}

func TestEndSessionURL(t *testing.T) {
	p := oidctest.New(t)

	got, err := newOIDC(p).EndSessionURL(t.Context())

	if err != nil || got != p.EndSessionURL() {
		t.Errorf("got %q err %v", got, err)
	}
}
