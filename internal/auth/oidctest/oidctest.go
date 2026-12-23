package oidctest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

const (
	ClientID     = "link"
	ClientSecret = "client-secret"
	keyID        = "test-key"
)

type pending struct {
	claims      map[string]any
	challenge   string
	redirectURI string
}

type Provider struct {
	Issuer      string
	Down        atomic.Bool
	Discoveries atomic.Int32

	server  *httptest.Server
	key     *rsa.PrivateKey
	signKey *rsa.PrivateKey
	mu      sync.Mutex
	codes   map[string]pending
}

func New(t *testing.T) *Provider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &Provider{key: key, signKey: key, codes: map[string]pending{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /app/.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("GET /keys", p.keys)
	mux.HandleFunc("POST /token", p.token)
	p.server = httptest.NewServer(p.available(mux))
	t.Cleanup(p.server.Close)
	p.Issuer = p.server.URL + "/app/"
	return p
}

func (p *Provider) SignWithUnknownKey(t *testing.T) {
	t.Helper()
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p.signKey = other
}

func (p *Provider) EndSessionURL() string {
	return p.server.URL + "/end-session"
}

func (p *Provider) available(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.Down.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (p *Provider) discovery(w http.ResponseWriter, _ *http.Request) {
	p.Discoveries.Add(1)
	writeJSON(w, map[string]any{
		"issuer":                                p.Issuer,
		"authorization_endpoint":                p.server.URL + "/authorize",
		"token_endpoint":                        p.server.URL + "/token",
		"jwks_uri":                              p.server.URL + "/keys",
		"end_session_endpoint":                  p.EndSessionURL(),
		"id_token_signing_alg_values_supported": []string{"RS256"},
	})
}

func (p *Provider) keys(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &p.key.PublicKey, KeyID: keyID, Algorithm: "RS256", Use: "sig"}}})
}

type Login struct {
	Subject  string
	Username string
	Groups   []string
	Override func(claims map[string]any)
}

func (p *Provider) Approve(t *testing.T, authURL string, login Login) string {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("client_id") != ClientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("authorization request %v", q)
	}
	now := time.Now()
	claims := map[string]any{
		"iss": p.Issuer, "aud": ClientID, "sub": login.Subject, "preferred_username": login.Username,
		"groups": login.Groups, "nonce": q.Get("nonce"), "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
	}
	if login.Override != nil {
		login.Override(claims)
	}
	code := rand.Text()
	p.mu.Lock()
	p.codes[code] = pending{claims: claims, challenge: q.Get("code_challenge"), redirectURI: q.Get("redirect_uri")}
	p.mu.Unlock()
	back, _ := url.Parse(q.Get("redirect_uri"))
	back.RawQuery = url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
	return back.String()
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	p.mu.Lock()
	login, found := p.codes[r.PostForm.Get("code")]
	delete(p.codes, r.PostForm.Get("code"))
	p.mu.Unlock()
	switch {
	case id != ClientID || secret != ClientSecret:
		tokenError(w, http.StatusUnauthorized, "invalid_client")
	case !found || login.redirectURI != r.PostForm.Get("redirect_uri"):
		tokenError(w, http.StatusBadRequest, "invalid_grant")
	case challenge(r.PostForm.Get("code_verifier")) != login.challenge:
		tokenError(w, http.StatusBadRequest, "invalid_grant")
	default:
		writeJSON(w, map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 300, "id_token": p.sign(login.claims)})
	}
}

func (p *Provider) sign(claims map[string]any) string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.signKey}, (&jose.SignerOptions{}).WithHeader("kid", keyID))
	if err != nil {
		panic(err)
	}
	payload, _ := json.Marshal(claims)
	obj, err := signer.Sign(payload)
	if err != nil {
		panic(err)
	}
	token, _ := obj.CompactSerialize()
	return token
}

func challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func tokenError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}
