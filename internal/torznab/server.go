// Package torznab serves the Torznab API, the download proxy and /health.
package torznab

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/rknightion/rss2torznab/internal/health"
	"github.com/rknightion/rss2torznab/internal/qbit"
	"github.com/rknightion/rss2torznab/internal/search"
	"github.com/rknightion/rss2torznab/internal/store"
	"github.com/rknightion/rss2torznab/internal/telemetry/semconv"
	"github.com/rknightion/rss2torznab/internal/tracker"
)

// Searcher answers a validated query.
type Searcher interface {
	Do(ctx context.Context, p search.Params) (search.Result, error)
	// CategoryOf maps a site type to its Torznab category, from the deployment's site.types.
	CategoryOf(siteType string) (int, bool)
}

// Releases is the part of the store the download proxy uses.
type Releases interface {
	Get(ctx context.Context, id int64) (store.Hit, error)
	MarkGone(ctx context.Context, id int64, at time.Time) error
	SetInfohash(ctx context.Context, id int64, h string) error
}

// Fetcher is the tracker client.
type Fetcher interface {
	Do(ctx context.Context, p tracker.Purpose, url string, maxWait time.Duration, accept func([]byte) error) (tracker.Response, error)
}

// TorrentSource is the site adapter's download side.
type TorrentSource interface {
	DownloadURL(id int64) string
	ValidateTorrent(body []byte) (infohash string, err error)
}

// Metrics receives counts. A nil Metrics drops them.
type Metrics interface {
	Query(t, result string)
	Download(result string)
}

// Renamer renames a served torrent in the download client.
type Renamer interface {
	Watch(j qbit.Job)
}

// Config is the server's settings.
type Config struct {
	APIKey        string
	PublicURL     string
	SiteBaseURL   string
	Seeders       int // default seeders and peers for feed items
	Peers         int
	WaitMax       time.Duration // download.wait_max; default 70s
	HasCatalogue  bool          // advertise tvdbid
	CacheTTL      time.Duration // validated torrent cache; default 10 minutes
	ShutdownGrace time.Duration // in-flight download grace on shutdown; default ShutdownGrace
	Now           func() time.Time
	Metrics       Metrics
	Logger        *slog.Logger
}

// Deps are the server's collaborators.
type Deps struct {
	Search   Searcher
	Releases Releases
	Fetch    Fetcher
	Source   TorrentSource
	Health   *health.Checker
	Renamer  Renamer // nil: no renaming
}

// Server is the HTTP handler set.
type Server struct {
	cfg     Config
	d       Deps
	hashKey [sha256.Size]byte
	keyMAC  []byte
	log     *slog.Logger
	metrics Metrics
	dl      *downloader
}

// New builds a Server.
func New(cfg Config, d Deps) *Server {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = 10 * time.Minute
	}
	if cfg.WaitMax <= 0 {
		cfg.WaitMax = 70 * time.Second
	}
	if cfg.ShutdownGrace <= 0 {
		cfg.ShutdownGrace = ShutdownGrace
	}
	cfg.PublicURL = strings.TrimRight(cfg.PublicURL, "/")
	var hashKey [sha256.Size]byte
	if _, err := rand.Read(hashKey[:]); err != nil {
		panic(err)
	}
	s := &Server{
		cfg:     cfg,
		d:       d,
		hashKey: hashKey,
		keyMAC:  keyDigest(hashKey[:], cfg.APIKey),
		log:     cfg.Logger,
		metrics: cfg.Metrics,
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	s.dl = newDownloader(s)
	return s
}

// Handler returns the routes /api, /download/{id} and /health.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api", s.handleAPI)
	mux.HandleFunc("GET /download/{id}", s.handleDownload)
	mux.HandleFunc("GET /health", s.handleHealth)
	return mux
}

func keyDigest(hashKey []byte, value string) []byte {
	m := hmac.New(sha256.New, hashKey)
	m.Write([]byte(value))
	return m.Sum(nil)
}

// keyOK compares the key in constant time. Keyed HMAC-SHA256 hides the key's length too.
func (s *Server) keyOK(got string) bool {
	return hmac.Equal(keyDigest(s.hashKey[:], got), s.keyMAC)
}

// queryMetric counts one /api request and records its function and result on the server span.
func (s *Server) queryMetric(ctx context.Context, t, result string) {
	trace.SpanFromContext(ctx).SetAttributes(semconv.TorznabFunctionKey.String(t), semconv.TorznabResultKey.String(result))
	if s.metrics != nil {
		s.metrics.Query(t, result)
	}
}

// downloadMetric counts one download request and records its result on the server span.
func (s *Server) downloadMetric(ctx context.Context, result string) {
	trace.SpanFromContext(ctx).SetAttributes(semconv.DownloadResultKey.String(result))
	if s.metrics != nil {
		s.metrics.Download(result)
	}
}

// Torznab error codes.
const (
	errCredentials = 100
	errMissingT    = 200
	errBadParam    = 201
	errNoFunction  = 202
)

func (s *Server) handleAPI(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	t := q.Get("t")
	label := t
	if t != "caps" && t != "search" && t != "tvsearch" {
		label = "other"
	}
	if !s.keyOK(q.Get("apikey")) {
		s.queryMetric(r.Context(), label, "auth")
		writeError(w, errCredentials, "Incorrect user credentials")
		return
	}
	switch t {
	case "":
		s.queryMetric(r.Context(), label, "error")
		writeError(w, errMissingT, "Missing parameter (t)")
	case "caps":
		s.queryMetric(r.Context(), label, "ok")
		writeCaps(w, s.cfg.HasCatalogue)
	case "search":
		s.handleSearch(w, r, "search")
	case "tvsearch":
		s.handleSearch(w, r, "tvsearch")
	default:
		s.queryMetric(r.Context(), label, "error")
		writeError(w, errNoFunction, "No such function")
	}
}

// nonNeg parses a non-negative decimal integer made only of digits.
func nonNeg(s string) (int, bool) {
	if s == "" || len(s) > 9 {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// MaxQBytes is the longest q the server accepts. A real search is a title and a few qualifiers; a
// longer one is refused at the edge with error 201 before any work is done.
const MaxQBytes = 512

// ParseParams validates Torznab query parameters for function t ("search" or "tvsearch"), by the same
// rules as /api. The returned string is the bad parameter's name, or "".
func ParseParams(t string, q map[string][]string) (search.Params, string) { return parseParams(t, q) }

// parseParams validates the query. The returned string is the bad parameter's name.
func parseParams(t string, q map[string][]string) (search.Params, string) {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	if len(get("q")) > MaxQBytes {
		return search.Params{}, "q"
	}
	p := search.Params{T: t, Q: get("q"), Limit: search.MaxLimit, Cats: search.ParseCats(get("cat"))}
	if v := get("offset"); v != "" {
		n, ok := nonNeg(v)
		if !ok {
			return p, "offset"
		}
		p.Offset = n
	}
	if v := get("limit"); v != "" {
		n, ok := nonNeg(v)
		if !ok {
			return p, "limit"
		}
		p.Limit = n
	}
	if v := get("season"); v != "" {
		n, ok := nonNeg(v)
		if !ok {
			return p, "season"
		}
		p.Season = &n
	}
	if v := get("ep"); v != "" {
		e, err := search.ParseEp(v)
		if err != nil {
			return p, "ep"
		}
		p.Ep = &e
	}
	if v := get("tvdbid"); v != "" {
		n, ok := nonNeg(v)
		if !ok {
			return p, "tvdbid"
		}
		id := int64(n)
		p.TVDBID = &id
	}
	return p, ""
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request, t string) {
	p, bad := parseParams(t, r.URL.Query())
	if bad != "" {
		s.queryMetric(r.Context(), t, "error")
		writeError(w, errBadParam, "Incorrect parameter ("+bad+")")
		return
	}
	span := trace.SpanFromContext(r.Context())
	if p.Q != "" {
		span.SetAttributes(semconv.SearchQueryKey.String(p.Q))
	}
	if p.TVDBID != nil {
		span.SetAttributes(semconv.SearchTvdbIDKey.Int64(*p.TVDBID))
	}
	if p.Season != nil {
		span.SetAttributes(semconv.SearchSeasonKey.Int(*p.Season))
	}
	res, err := s.d.Search.Do(r.Context(), p)
	if err != nil {
		s.log.ErrorContext(r.Context(), "search failed", "t", t, "err", err)
		s.queryMetric(r.Context(), t, "error")
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	span.SetAttributes(semconv.SearchItemsKey.Int(len(res.Items)), semconv.SearchTotalKey.Int(res.Total))
	s.queryMetric(r.Context(), t, "ok")
	s.writeResults(w, res)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if s.d.Health == nil {
		http.NotFound(w, r)
		return
	}
	rep := s.d.Health.Check(r.Context())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(rep.Status())
	_ = json.NewEncoder(w).Encode(rep)
}
