// Package webui serves the web interface: the embedded single-page app and the JSON API behind it.
//
// Everything it shows comes from the store and the running configuration. It sends nothing to the
// tracker: the one action that can cause a tracker request, downloading a torrent, goes through the
// Torznab server's download proxy and so through the gate. Every API route except sign-in needs a
// session, and a session needs the API key.
package webui

import (
	"embed"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/rknightion/rss2torznab/internal/catalogue"
	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/normalise"
	"github.com/rknightion/rss2torznab/internal/poller"
	"github.com/rknightion/rss2torznab/internal/ratelimit"
	"github.com/rknightion/rss2torznab/internal/store"
	"github.com/rknightion/rss2torznab/internal/torznab"
)

// dist holds the built app. Only a placeholder is committed; "just web-build" fills it.
//
//go:embed all:dist
var dist embed.FS

// Config is the interface's settings.
type Config struct {
	App       *config.Config
	Profile   normalise.Profile
	Version   string
	Commit    string
	BuildDate string
	Now       func() time.Time
	Logger    *slog.Logger
	Assets    fs.FS // the built app; nil means the embedded one
}

// Deps are the interface's collaborators.
type Deps struct {
	Store          *store.Store
	Catalogue      *catalogue.Catalogue // nil when Sonarr is off
	Search         torznab.Searcher
	Gate           func() ratelimit.GateState
	RenameFailedAt func() time.Time // nil when qBittorrent is off
	// Torrent serves one torrent through the download proxy.
	Torrent func(w http.ResponseWriter, r *http.Request, id int64)
}

// Server is the web interface's handler set.
type Server struct {
	cfg     Config
	d       Deps
	sess    *sessions
	serving store.Filter
	started time.Time
	log     *slog.Logger
	assets  fs.FS
}

// New builds a Server.
func New(cfg Config, d Deps) *Server {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	s := &Server{cfg: cfg, d: d, sess: newSessions(cfg.App.APIKey, cfg.Now), started: cfg.Now(), log: cfg.Logger, assets: cfg.Assets}
	if s.assets == nil {
		s.assets, _ = fs.Sub(dist, "dist") // the directory is embedded, so this cannot fail
	}
	for _, t := range cfg.App.Site.Types {
		s.serving.Types = append(s.serving.Types, t.Name)
	}
	s.serving.ExcludeCategoryIDs = cfg.App.Site.ExcludeCategories
	return s
}

// Handler returns the app's routes. The app uses hash routes and relative URLs, so it works under any
// path prefix a reverse proxy strips.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	files := http.FileServerFS(s.assets)
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /assets/", func(w http.ResponseWriter, r *http.Request) {
		// Vite names every file here after its content.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		files.ServeHTTP(w, r)
	})
	mux.Handle("GET /theme.js", files)
	mux.HandleFunc("GET /ui/api/session", s.handleSession)
	mux.HandleFunc("POST /ui/api/login", s.handleLogin)
	mux.HandleFunc("POST /ui/api/logout", s.handleLogout)
	for pattern, h := range s.private() {
		mux.Handle(pattern, s.signedIn(h))
	}
	// SameSite=Strict already keeps other sites from using the session; this refuses their writes
	// outright, sign-in included.
	return headers(http.NewCrossOriginProtection().Handler(mux))
}

// private lists the routes that need a session.
func (s *Server) private() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /ui/api/status":                 s.handleStatus,
		"GET /ui/api/releases":               s.handleReleases,
		"GET /ui/api/releases/{id}":          s.handleRelease,
		"POST /ui/api/releases/{id}/torrent": s.handleTorrent,
		"GET /ui/api/search":                 s.handleSearch,
		"GET /ui/api/catalogue":              s.handleCatalogue,
		"GET /ui/api/activity":               s.handleActivity,
		"GET /ui/api/settings":               s.handleSettings,
	}
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) signedIn(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.sess.signedIn(r) {
			writeError(w, http.StatusUnauthorized, "Sign in to continue.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	b, err := fs.ReadFile(s.assets, "index.html")
	if err != nil {
		http.Error(w, "The web interface is not built into this binary. Run \"just web-build\" and build again.", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]bool{"signed_in": s.sess.signedIn(r)})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		APIKey string `json:"api_key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "The request could not be read.")
		return
	}
	if !s.sess.keyOK(body.APIKey) {
		s.log.WarnContext(r.Context(), "web sign-in refused")
		writeError(w, http.StatusUnauthorized, "That API key is not correct.")
		return
	}
	token, _ := s.sess.issue()
	http.SetCookie(w, cookie(r, token, int(sessionLife/time.Second)))
	writeJSON(w, map[string]bool{"signed_in": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, cookie(r, "", -1))
	writeJSON(w, map[string]bool{"signed_in": false})
}

func writeJSON(w http.ResponseWriter, v any) { writeJSONStatus(w, http.StatusOK, v) }

func writeJSONStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSONStatus(w, code, map[string]string{"error": msg})
}

// fail logs an internal error and answers without its text, which is not for the reader.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	if r.Context().Err() != nil {
		return // the browser left; nothing failed
	}
	s.log.ErrorContext(r.Context(), "web request failed", "what", what, "err", err)
	writeError(w, http.StatusInternalServerError, "The server could not answer. Try again.")
}

// earliestPoll is the latest moment the poller may hold a feed's first poll after a start.
func (s *Server) earliestPoll(feed int) time.Time {
	f := s.cfg.App.Feeds[feed]
	offset := time.Duration(feed) * f.Interval.D() / time.Duration(len(s.cfg.App.Feeds))
	return s.started.Add(poller.StartDelayMax + offset)
}
