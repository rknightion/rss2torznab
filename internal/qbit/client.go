// Package qbit renames grabbed torrents in qBittorrent, so that Sonarr reads the served title when it
// imports them. Renaming is local to qBittorrent: the infohash and seeding are unaffected.
package qbit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	requestTimeout = 2 * time.Second
	// signInBackoff is how long no sign-in is tried after a refused one. qBittorrent bans an address
	// after a few failed sign-ins, and the address may be shared.
	signInBackoff = 10 * time.Minute
	maxReply      = 8 << 20
)

var errAuth = errors.New("qbittorrent: sign-in refused")

// statusError is a reply qBittorrent gave that is not a success.
type statusError int

func (e statusError) Error() string { return fmt.Sprintf("qbittorrent: status %d", int(e)) }

// Options configure a Client.
type Options struct {
	URL      string
	Username string // empty: never sign in
	Password string
}

// Client speaks the few qBittorrent Web API calls a rename needs. It is safe for concurrent use.
type Client struct {
	opts Options
	base string
	hc   *http.Client

	mu           sync.Mutex // guards signing in
	session      int        // counts successful sign-ins
	refusedUntil time.Time
}

// NewClient builds a Client.
func NewClient(o Options) *Client {
	jar, _ := cookiejar.New(nil) // never fails without options
	return &Client{opts: o, base: strings.TrimRight(o.URL, "/") + "/api/v2/", hc: &http.Client{
		Timeout: requestTimeout, Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Torrent is one torrent as qBittorrent lists it.
type Torrent struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	// The torrent's own share limits: -2 takes the global one, -1 is none.
	RatioLimit    json.Number  `json:"ratio_limit"`
	SeedingLimit  json.Number  `json:"seeding_time_limit"`
	InactiveLimit *json.Number `json:"inactive_seeding_time_limit"` // nil before qBittorrent 4.6
	LimitAction   string       `json:"share_limit_action"`
	LimitsMode    string       `json:"share_limits_mode"`
}

// inactiveLimited reports whether the global inactive-seeding limit applies to the torrent.
func (t Torrent) inactiveLimited() bool {
	return t.InactiveLimit != nil && t.InactiveLimit.String() == "-2"
}

// Torrent returns the torrent with an infohash, or ok false when there is none.
func (c *Client) Torrent(ctx context.Context, hash string) (t Torrent, ok bool, err error) {
	b, err := c.do(ctx, http.MethodGet, "torrents/info", url.Values{"hashes": {hash}})
	if err != nil {
		return Torrent{}, false, err
	}
	var list []Torrent
	if err := json.Unmarshal(b, &list); err != nil {
		return Torrent{}, false, errors.New("qbittorrent: unreadable torrent list")
	}
	if len(list) == 0 {
		return Torrent{}, false, nil
	}
	return list[0], true, nil
}

// Files returns the paths of a torrent's files, in the torrent's order.
func (c *Client) Files(ctx context.Context, hash string) ([]string, error) {
	b, err := c.do(ctx, http.MethodGet, "torrents/files", url.Values{"hash": {hash}})
	if err != nil {
		return nil, err
	}
	var list []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, errors.New("qbittorrent: unreadable file list")
	}
	out := make([]string, len(list))
	for i, f := range list {
		out[i] = f.Name
	}
	return out, nil
}

// Rename sets a torrent's display name.
func (c *Client) Rename(ctx context.Context, hash, name string) error {
	_, err := c.do(ctx, http.MethodPost, "torrents/rename", url.Values{"hash": {hash}, "name": {name}})
	return err
}

// RenameFile changes the path of one file of a torrent. qBittorrent applies it asynchronously.
func (c *Client) RenameFile(ctx context.Context, hash, from, to string) error {
	_, err := c.do(ctx, http.MethodPost, "torrents/renameFile", url.Values{"hash": {hash}, "oldPath": {from}, "newPath": {to}})
	return err
}

// LiftInactiveLimit stops the global inactive-seeding limit applying to t, keeping its other limits.
func (c *Client) LiftInactiveLimit(ctx context.Context, hash string, t Torrent) error {
	_, err := c.do(ctx, http.MethodPost, "torrents/setShareLimits", url.Values{
		"hashes": {hash}, "ratioLimit": {t.RatioLimit.String()}, "seedingTimeLimit": {t.SeedingLimit.String()},
		"inactiveSeedingTimeLimit": {"-1"}, "shareLimitAction": {t.LimitAction}, "shareLimitsMode": {t.LimitsMode},
	})
	return err
}

func unauthorised(err error) bool {
	var s statusError
	return errors.As(err, &s) && (s == http.StatusForbidden || s == http.StatusUnauthorized)
}

// do sends one call, signing in and repeating it once when qBittorrent asks for a session.
func (c *Client) do(ctx context.Context, method, path string, v url.Values) ([]byte, error) {
	c.mu.Lock()
	session := c.session
	c.mu.Unlock()
	b, err := c.send(ctx, method, path, v)
	if !unauthorised(err) || c.opts.Username == "" {
		return b, err
	}
	if err := c.signIn(ctx, session); err != nil {
		return nil, err
	}
	b, err = c.send(ctx, method, path, v)
	if unauthorised(err) { // a fresh session is not enough, so another would not be either
		c.mu.Lock()
		c.refusedUntil = time.Now().Add(signInBackoff)
		c.mu.Unlock()
	}
	return b, err
}

// signIn starts a session, unless another caller has started one since session was read or a sign-in
// was refused recently.
func (c *Client) signIn(ctx context.Context, session int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.refusedUntil) {
		return errAuth
	}
	if c.session != session {
		return nil
	}
	b, err := c.send(ctx, http.MethodPost, "auth/login", url.Values{"username": {c.opts.Username}, "password": {c.opts.Password}})
	var s statusError
	if errors.As(err, &s) && s < 500 || err == nil && strings.HasPrefix(string(b), "Fails") {
		c.refusedUntil = time.Now().Add(signInBackoff)
		return errAuth
	}
	if err != nil {
		return err
	}
	c.session++
	return nil
}

// send makes one request. Its errors never hold the URL or the form.
func (c *Client) send(ctx context.Context, method, path string, v url.Values) ([]byte, error) {
	u, body := c.base+path, io.Reader(nil)
	if method == http.MethodGet {
		u += "?" + v.Encode()
	} else {
		body = strings.NewReader(v.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, errors.New("qbittorrent: bad request")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("qbittorrent: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	if err != nil {
		return nil, fmt.Errorf("qbittorrent: read reply: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, statusError(resp.StatusCode)
	}
	return b, nil
}
