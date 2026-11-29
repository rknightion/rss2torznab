package webui

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	cookieName  = "rss2torznab_session"
	sessionLife = 30 * 24 * time.Hour
)

// sessions issues and checks stateless session tokens. A token is "<expiry>.<mac>", where the MAC key
// is derived from the API key: a restart keeps sessions and changing the API key ends all of them.
type sessions struct {
	key    []byte
	keySum [sha256.Size]byte
	now    func() time.Time
}

func newSessions(apiKey string, now func() time.Time) *sessions {
	m := hmac.New(sha256.New, []byte(apiKey))
	m.Write([]byte("rss2torznab web session v1"))
	return &sessions{key: m.Sum(nil), keySum: sha256.Sum256([]byte(apiKey)), now: now}
}

// keyOK compares the API key in constant time; hashing first hides its length.
func (s *sessions) keyOK(got string) bool {
	sum := sha256.Sum256([]byte(got))
	return subtle.ConstantTimeCompare(sum[:], s.keySum[:]) == 1
}

func (s *sessions) mac(exp string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(exp))
	return m.Sum(nil)
}

func (s *sessions) issue() (token string, expires time.Time) {
	expires = s.now().Add(sessionLife)
	exp := strconv.FormatInt(expires.Unix(), 10)
	return exp + "." + base64.RawURLEncoding.EncodeToString(s.mac(exp)), expires
}

func (s *sessions) valid(token string) bool {
	exp, sig, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	mac, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(mac, s.mac(exp)) {
		return false
	}
	at, err := strconv.ParseInt(exp, 10, 64)
	return err == nil && s.now().Unix() < at
}

func (s *sessions) signedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && s.valid(c.Value)
}

// cookie builds the session cookie. Secure follows the scheme the browser used, so a plain-HTTP
// deployment on a home network still works.
func cookie(r *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{ // #nosec G124 -- Secure is set whenever the browser used https
		Name: cookieName, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	}
}
