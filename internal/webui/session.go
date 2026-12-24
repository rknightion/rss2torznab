package webui

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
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
	key     []byte
	hashKey [sha256.Size]byte
	keyMAC  []byte
	now     func() time.Time
}

func newSessions(apiKey string, now func() time.Time) *sessions {
	m := hmac.New(sha256.New, []byte(apiKey))
	m.Write([]byte("rss2torznab web session v1"))
	var hashKey [sha256.Size]byte
	if _, err := rand.Read(hashKey[:]); err != nil {
		panic(err)
	}
	return &sessions{
		key:     m.Sum(nil),
		hashKey: hashKey,
		keyMAC:  keyDigest(hashKey[:], apiKey),
		now:     now,
	}
}

func keyDigest(hashKey []byte, value string) []byte {
	m := hmac.New(sha256.New, hashKey)
	m.Write([]byte(value))
	return m.Sum(nil)
}

// keyOK compares the API key in constant time; keyed HMAC-SHA256 hides its length too.
func (s *sessions) keyOK(got string) bool {
	return hmac.Equal(keyDigest(s.hashKey[:], got), s.keyMAC)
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
