package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	loginCookie = "__Host-login"
	loginTTL    = 10 * time.Minute
)

var errLoginState = errors.New("login state missing, forged or expired")

type LoginState struct {
	State    string `json:"state"`
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"`
	Next     string `json:"next"`
}

type signedState struct {
	LoginState
	Expires int64 `json:"exp"`
}

type LoginCookies struct {
	Secret []byte
	Now    func() time.Time
}

func (c LoginCookies) Set(w http.ResponseWriter, st LoginState) {
	body, _ := json.Marshal(signedState{LoginState: st, Expires: c.Now().Add(loginTTL).Unix()})
	payload := base64.RawURLEncoding.EncodeToString(body)
	http.SetCookie(w, &http.Cookie{
		Name: loginCookie, Value: payload + "." + c.sign(payload), Path: "/", MaxAge: int(loginTTL.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

func (c LoginCookies) Clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: loginCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func (c LoginCookies) Read(r *http.Request) (LoginState, error) {
	cookie, err := r.Cookie(loginCookie)
	if err != nil {
		return LoginState{}, errLoginState
	}
	payload, sig, found := strings.Cut(cookie.Value, ".")
	if !found || !hmac.Equal([]byte(sig), []byte(c.sign(payload))) {
		return LoginState{}, errLoginState
	}
	body, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return LoginState{}, fmt.Errorf("%w: %w", errLoginState, err)
	}
	var st signedState
	if err := json.Unmarshal(body, &st); err != nil {
		return LoginState{}, fmt.Errorf("%w: %w", errLoginState, err)
	}
	if c.Now().Unix() >= st.Expires {
		return LoginState{}, errLoginState
	}
	return st.LoginState, nil
}

func (c LoginCookies) sign(payload string) string {
	mac := hmac.New(sha256.New, c.Secret)
	_, _ = mac.Write([]byte("login\x00" + payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
