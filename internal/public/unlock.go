package public

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kgh852/link/internal/links"
)

const (
	unlockCookie   = "unlock"
	unlockLifetime = 12 * time.Hour
)

type unlockCookies struct {
	secret []byte
	now    func() time.Time
}

func (u unlockCookies) issue(w http.ResponseWriter, l links.Link) {
	expires := u.now().Add(unlockLifetime).Unix()
	http.SetCookie(w, &http.Cookie{
		Name:     unlockCookie,
		Value:    strconv.FormatInt(expires, 10) + "." + u.sign(l, expires),
		Path:     "/" + l.Code,
		MaxAge:   int(unlockLifetime.Seconds()),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

func (u unlockCookies) valid(r *http.Request, l links.Link) bool {
	if l.PasswordHash == "" {
		return true
	}
	c, err := r.Cookie(unlockCookie)
	if err != nil {
		return false
	}
	rawExpiry, signature, ok := strings.Cut(c.Value, ".")
	expires, err := strconv.ParseInt(rawExpiry, 10, 64)
	if !ok || err != nil || u.now().Unix() >= expires {
		return false
	}
	return hmac.Equal([]byte(signature), []byte(u.sign(l, expires)))
}

func (u unlockCookies) sign(l links.Link, expires int64) string {
	mac := hmac.New(sha256.New, u.secret)
	mac.Write([]byte("unlock\x00" + l.Code + "\x00" + strconv.FormatInt(expires, 10) + "\x00" + l.PasswordHash))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
