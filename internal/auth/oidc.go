package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const providerTimeout = 10 * time.Second

var errNonce = errors.New("id token nonce does not match the login")

type OIDCConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURL  string
}

type Identity struct {
	Subject  string
	Username string
	Groups   []string
}

func (i Identity) InGroup(group string) bool {
	return slices.Contains(i.Groups, group)
}

type OIDC struct {
	cfg    OIDCConfig
	client *http.Client

	mu         sync.Mutex
	provider   *oidc.Provider
	oauth      oauth2.Config
	verifier   *oidc.IDTokenVerifier
	endSession string
}

func NewOIDC(cfg OIDCConfig) *OIDC {
	return &OIDC{cfg: cfg, client: &http.Client{Timeout: providerTimeout}}
}

func (o *OIDC) AuthURL(ctx context.Context, state, nonce, verifier string) (string, error) {
	if err := o.discover(ctx); err != nil {
		return "", err
	}
	return o.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), nil
}

func (o *OIDC) Exchange(ctx context.Context, code, verifier, nonce string) (Identity, error) {
	if err := o.discover(ctx); err != nil {
		return Identity{}, err
	}
	ctx = oidc.ClientContext(ctx, o.client)
	token, err := o.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return Identity{}, fmt.Errorf("exchange code: %w", err)
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok {
		return Identity{}, errors.New("token response has no id_token")
	}
	idToken, err := o.verifier.Verify(ctx, raw)
	if err != nil {
		return Identity{}, fmt.Errorf("verify id token: %w", err)
	}
	if idToken.Nonce != nonce {
		return Identity{}, errNonce
	}
	var claims struct {
		Username string   `json:"preferred_username"`
		Groups   []string `json:"groups"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return Identity{}, fmt.Errorf("read id token claims: %w", err)
	}
	return Identity{Subject: idToken.Subject, Username: claims.Username, Groups: claims.Groups}, nil
}

func (o *OIDC) EndSessionURL(ctx context.Context) (string, error) {
	if err := o.discover(ctx); err != nil {
		return "", err
	}
	return o.endSession, nil
}

func (o *OIDC) discover(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.provider != nil {
		return nil
	}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, o.client), o.cfg.Issuer)
	if err != nil {
		return fmt.Errorf("oidc discovery: %w", err)
	}
	var extra struct {
		EndSession string `json:"end_session_endpoint"`
	}
	if err := provider.Claims(&extra); err != nil {
		return fmt.Errorf("oidc discovery claims: %w", err)
	}
	o.provider, o.endSession = provider, extra.EndSession
	o.verifier = provider.Verifier(&oidc.Config{ClientID: o.cfg.ClientID})
	o.oauth = oauth2.Config{
		ClientID: o.cfg.ClientID, ClientSecret: o.cfg.ClientSecret, RedirectURL: o.cfg.RedirectURL,
		Endpoint: provider.Endpoint(), Scopes: []string{oidc.ScopeOpenID, "profile"},
	}
	return nil
}
