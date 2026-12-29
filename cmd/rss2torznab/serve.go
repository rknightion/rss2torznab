package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/metric"

	"github.com/rknightion/rss2torznab/internal/adapter"
	"github.com/rknightion/rss2torznab/internal/adapter/unit3d"
	"github.com/rknightion/rss2torznab/internal/catalogue"
	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/health"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/normalise"
	"github.com/rknightion/rss2torznab/internal/poller"
	"github.com/rknightion/rss2torznab/internal/qbit"
	"github.com/rknightion/rss2torznab/internal/ratelimit"
	"github.com/rknightion/rss2torznab/internal/search"
	"github.com/rknightion/rss2torznab/internal/store"
	"github.com/rknightion/rss2torznab/internal/telemetry"
	"github.com/rknightion/rss2torznab/internal/telemetry/semconv"
	"github.com/rknightion/rss2torznab/internal/torznab"
	"github.com/rknightion/rss2torznab/internal/tracker"
	"github.com/rknightion/rss2torznab/internal/webui"
)

func init() { subcommands["serve"] = runServe }

func runServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "config file (default $RSS2TORZNAB_CONFIG or /config/config.yaml)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(configPath(*cfgPath), os.LookupEnv, version)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rss2torznab: %v\n", err)
		return 1
	}
	log := newLogger(cfg)
	slog.SetDefault(log)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serve(ctx, cfg, log); err != nil {
		log.Error("serve stopped", "err", err)
		return 1
	}
	return 0
}

func newLogger(cfg *config.Config) *slog.Logger {
	var lvl slog.Level
	_ = lvl.UnmarshalText([]byte(cfg.LogLevel))
	return slog.New(telemetry.NewRedactor(telemetry.NewTraceHandler(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl})), cfg.Secrets()))
}

// keyFingerprint identifies the site credentials, so an auth-failed latch clears when they change.
func keyFingerprint(c *config.Config) string {
	h := sha256.Sum256([]byte(c.Site.BaseURL + "\n" + c.Site.RSSKey))
	return hex.EncodeToString(h[:])
}

func serve(ctx context.Context, cfg *config.Config, log *slog.Logger) error {
	shutdownOTel, err := telemetry.Setup(ctx, cfg.OTLP, version)
	if err != nil {
		return err
	}

	st, err := store.Open(ctx, filepath.Join(cfg.DataDir, "rss2torznab.db"))
	if err != nil {
		_ = shutdownOTel(context.Background())
		return err
	}
	defer func() { _ = st.Close() }()
	// Deferred after the store, so it runs before the store closes: the final metric push can still
	// read the store, and the workers (waited for below) have ended their spans.
	defer func() {
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		if err := shutdownOTel(sctx); err != nil {
			log.Warn("telemetry flush failed", "err", err)
		}
	}()

	prof, err := normalise.ProfileFromConfig(cfg.Site)
	if err != nil {
		return err
	}
	ad, err := unit3d.New(cfg.Site)
	if err != nil {
		return err
	}
	clk := ratelimit.SystemClock{}
	gate, err := ratelimit.New(ctx, cfg.Site.MinGap.D(), clk, st, keyFingerprint(cfg))
	if err != nil {
		return err
	}
	client := tracker.NewClient(gate, tracker.Options{UserAgent: cfg.Site.UserAgent, FetchTimeout: cfg.Download.FetchTimeout.D(), Clock: clk})

	var cat *catalogue.Catalogue
	if cfg.Sonarr.URL != "" {
		cat = catalogue.New(st, cfg.Sonarr.URL, cfg.Sonarr.APIKey).WithUmbrella(cfg.Sonarr.UmbrellaSeries)
		if err := cat.Load(ctx); err != nil {
			log.Warn("catalogue load failed; starting empty", "err", err)
		}
	}
	m := newMetrics(st, gate, cat)

	keys := func(r model.Release) model.Keys { return normalise.Parse(r, prof).Keys() }
	enrich := func(r model.Release) model.Release {
		if cat != nil {
			cat.Matcher().Annotate(&r, keys(r))
		}
		return r
	}
	cats := map[string]int{}
	for _, c := range cfg.Site.Categories {
		cats[c.Name] = c.ID
	}

	var wg sync.WaitGroup
	defer wg.Wait()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	goRun := func(name string, f func(context.Context) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f(runCtx); err != nil && !errors.Is(err, context.Canceled) {
				log.Error(name+" stopped", "err", err)
			}
		}()
	}

	// Stored keys from an older normaliser or profile are rewritten in the background while serving.
	goRun("rederive", func(ctx context.Context) error {
		n, err := st.RederiveKeys(ctx, normalise.Version, prof.Hash, keys, 1000)
		if n > 0 {
			log.Info("search keys re-derived", "rows", n)
		}
		return err
	})
	if cat != nil {
		goRun("catalogue", func(ctx context.Context) error { cat.Run(ctx, time.Minute, cfg.Sonarr.Refresh.D()); return nil })
	}
	goRun("backup", func(ctx context.Context) error { return runBackups(ctx, st, cfg, log) })

	n := len(cfg.Feeds)
	for i, f := range cfg.Feeds {
		p := poller.New(poller.Config{
			Feed:         adapter.FeedConfig{Name: f.Name, ID: f.ID, Interval: f.Interval.D(), Jitter: f.Jitter.D()},
			Adapter:      ad,
			Client:       client,
			Store:        st,
			Clock:        clk,
			Keys:         keys,
			Enrich:       enrich,
			Categories:   cats,
			BlockedUntil: func() time.Time { return gate.State().BlockedUntil },
			Offset:       time.Duration(i) * f.Interval.D() / time.Duration(n),
		})
		goRun("poller "+f.Name, p.Run)
	}

	var catIface search.Catalogue
	if cat != nil {
		catIface = catalogueAdapter{cat}
	}
	typeCats := make(map[string]int, len(cfg.Site.Types))
	for _, t := range cfg.Site.Types {
		typeCats[t.Name] = t.Category
	}
	srch := search.New(st, normalise.Fold, renderer{prof}, catIface, search.Options{
		TypeCategories:     typeCats,
		CountryTags:        cfg.Site.CountryTags,
		ExcludeCategoryIDs: cfg.Site.ExcludeCategories,
	})
	names := make([]string, 0, n)
	for _, f := range cfg.Feeds {
		names = append(names, f.Name)
	}
	hc := &health.Checker{Store: st, Feeds: st, FeedNames: names, Gate: st, Now: time.Now}
	if cat != nil {
		hc.CatalogueRefreshedAt = func(context.Context) (time.Time, error) { return cat.RefreshedAt(), nil }
	}
	var renamer torznab.Renamer // stays nil when off: a nil *qbit.Renamer would not compare equal to nil
	var renameFailedAt func() time.Time
	if q := cfg.QBittorrent; q.URL != "" {
		rn := qbit.NewRenamer(qbit.NewClient(qbit.Options{URL: q.URL, Username: q.Username, Password: q.Password}), q.Category, q.KeepSeeding, log, m.Rename)
		defer rn.Close()
		renamer = rn
		renameFailedAt = rn.FailedAt
	}
	srv := torznab.New(torznab.Config{
		APIKey:       cfg.APIKey,
		PublicURL:    cfg.PublicURL,
		SiteBaseURL:  cfg.Site.BaseURL,
		Seeders:      *cfg.Torznab.Seeders,
		Peers:        *cfg.Torznab.Peers,
		WaitMax:      cfg.Download.WaitMax.D(),
		HasCatalogue: cat != nil,
		Now:          time.Now,
		Metrics:      m,
		Logger:       log,
	}, torznab.Deps{Search: srch, Releases: st, Fetch: client, Source: ad, Health: hc, Renamer: renamer})

	ui := webui.New(webui.Config{App: cfg, Profile: prof, Version: version, Commit: commit, BuildDate: buildDate, Logger: log},
		webui.Deps{Store: st, Catalogue: cat, Search: srch, Gate: gate.State, RenameFailedAt: renameFailedAt, Torrent: srv.ServeTorrent})

	httpSrv := newHTTPServer(cfg.Listen, routes(srv.Handler(), ui.Handler()))
	errc := make(chan error, 1)
	go func() { errc <- httpSrv.ListenAndServe() }()
	log.Info("rss2torznab started", "version", version, "listen", cfg.Listen, "feeds", names, "catalogue", cat != nil)

	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			cancel()
			return err
		}
	}
	log.Info("shutting down")
	cancel()
	sctx, scancel := context.WithTimeout(context.Background(), torznab.ShutdownGrace)
	defer scancel()
	dlDone := make(chan struct{})
	go func() {
		defer close(dlDone)
		_ = srv.Shutdown(sctx)
	}()
	_ = httpSrv.Shutdown(sctx)
	<-dlDone
	return nil
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           traceRequests(handler),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		IdleTimeout:       2 * time.Minute,
		WriteTimeout:      120 * time.Second,
	}
}

// traceRequests gives instrumentation the path and the application the full URL.
func traceRequests(next http.Handler) http.Handler {
	instrument := otelhttp.NewMiddleware("rss2torznab")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := *r.URL
		path.RawQuery, path.ForceQuery = "", false
		view := r.WithContext(r.Context())
		view.URL, view.RequestURI = &path, path.RequestURI()
		instrument(http.HandlerFunc(func(w http.ResponseWriter, traced *http.Request) {
			traced.URL, traced.RequestURI = r.URL, r.RequestURI
			next.ServeHTTP(w, traced)
		})).ServeHTTP(w, view)
	})
}

// routes sends the Torznab side's paths to it and everything else to the web interface.
func routes(api, ui http.Handler) http.Handler {
	mux := http.NewServeMux()
	for _, p := range []string{"/api", "/download/", "/health"} {
		mux.Handle(p, api)
	}
	mux.Handle("/", ui)
	return mux
}

// runBackups writes a VACUUM INTO snapshot once a day and keeps cfg.Backup.Keep of them.
func runBackups(ctx context.Context, st *store.Store, cfg *config.Config, log *slog.Logger) error {
	dir := filepath.Join(cfg.DataDir, "backups")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	for {
		if err := backupOnce(ctx, st, dir, cfg.Backup.Keep, time.Now(), log); err != nil {
			log.Error("backup failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Hour):
		}
	}
}

func pruneBackups(dir string, keep int, log *slog.Logger) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "rss2torznab-") && strings.HasSuffix(e.Name(), ".db") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for len(names) > keep {
		if err := os.Remove(filepath.Join(dir, names[0])); err != nil {
			log.Warn("backup prune failed", "err", err)
		}
		names = names[1:]
	}
}

// renderer adapts the normaliser to search.Renderer.
type renderer struct {
	prof normalise.Profile
}

func (r renderer) Render(rel model.Release, _ model.Keys, form model.FormSet, name string) (string, bool) {
	p := normalise.Parse(rel, r.prof)
	if !p.OK {
		return "", false
	}
	return normalise.Render(p, form, name)
}

// RenderEpisode implements search.EpisodeRenderer for umbrella series.
func (r renderer) RenderEpisode(rel model.Release, _ model.Keys, name string, season, episode int) (string, bool) {
	p := normalise.Parse(rel, r.prof)
	if !p.OK {
		return "", false
	}
	return normalise.RenderEpisode(p, name, season, episode)
}

// catalogueAdapter reads the catalogue's current matcher on every call, so a refresh takes effect.
type catalogueAdapter struct{ c *catalogue.Catalogue }

func (a catalogueAdapter) TitlesFor(id int64) []string { return a.c.Matcher().TitlesFor(id) }
func (a catalogueAdapter) SeriesType(id int64) string  { return a.c.Matcher().SeriesType(id) }
func (a catalogueAdapter) MatchSeriesType(r model.Release, k model.Keys) (string, string, bool) {
	s, ok := a.c.Matcher().SeriesFor(r, k)
	if !ok {
		return "", "", false
	}
	return s.SeriesType, s.Title, true
}

// The umbrella lookups implement search.Umbrella.
func (a catalogueAdapter) UmbrellaName(id int64) (string, bool) {
	return a.c.Matcher().UmbrellaName(id)
}
func (a catalogueAdapter) UmbrellaByTitle(q string) (int64, bool) {
	return a.c.Matcher().UmbrellaByTitle(q)
}
func (a catalogueAdapter) UmbrellaEpisodes(id int64, season int) []store.UmbrellaEpisode {
	return a.c.Matcher().UmbrellaEpisodes(id, season)
}
func (a catalogueAdapter) UmbrellaSpan() (model.Date, model.Date, bool) {
	return a.c.Matcher().UmbrellaSpan()
}
func (a catalogueAdapter) MatchUmbrella(h store.Hit) []store.UmbrellaEpisode {
	return a.c.Matcher().MatchUmbrella(h)
}
func (a catalogueAdapter) IsStrand(h store.Hit) bool { return a.c.Matcher().IsStrand(h) }

// Compile-time checks that the service serves umbrella series.
var (
	_ search.Catalogue       = catalogueAdapter{}
	_ search.Umbrella        = catalogueAdapter{}
	_ search.EpisodeRenderer = renderer{}
)

type metrics struct {
	queries, downloads, renames metric.Int64Counter
}

func newMetrics(st *store.Store, gate *ratelimit.Gate, cat *catalogue.Catalogue) *metrics {
	mt := telemetry.Meter("cmd")
	m := &metrics{}
	// Instrument creation only fails on an invalid name, which these are not.
	m.queries, _ = mt.Int64Counter(semconv.TorznabQueriesName, metric.WithUnit(semconv.TorznabQueriesUnit), metric.WithDescription(semconv.TorznabQueriesDescription))
	m.downloads, _ = mt.Int64Counter(semconv.DownloadsName, metric.WithUnit(semconv.DownloadsUnit), metric.WithDescription(semconv.DownloadsDescription))
	m.renames, _ = mt.Int64Counter(semconv.RenamesName, metric.WithUnit(semconv.RenamesUnit), metric.WithDescription(semconv.RenamesDescription))
	releases, _ := mt.Int64ObservableGauge(semconv.ReleasesName, metric.WithUnit(semconv.ReleasesUnit), metric.WithDescription(semconv.ReleasesDescription))
	unplaced, _ := mt.Int64ObservableGauge(semconv.ReleasesUnplacedName, metric.WithUnit(semconv.ReleasesUnplacedUnit), metric.WithDescription(semconv.ReleasesUnplacedDescription))
	blocked, _ := mt.Float64ObservableGauge(semconv.GateBlockedName, metric.WithUnit(semconv.GateBlockedUnit), metric.WithDescription(semconv.GateBlockedDescription))
	series, _ := mt.Int64ObservableGauge(semconv.CatalogueSeriesName, metric.WithUnit(semconv.CatalogueSeriesUnit), metric.WithDescription(semconv.CatalogueSeriesDescription))
	_, _ = mt.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		if n, err := st.Count(ctx); err == nil {
			o.ObserveInt64(releases, int64(n))
		}
		if n, err := st.CountUnplaced(ctx); err == nil {
			o.ObserveInt64(unplaced, int64(n))
		}
		o.ObserveFloat64(blocked, max(0, time.Until(gate.State().BlockedUntil).Seconds()))
		if cat != nil {
			o.ObserveInt64(series, int64(cat.Matcher().Len()))
		}
		return nil
	}, releases, unplaced, blocked, series)
	return m
}

func (m *metrics) Query(t, result string) {
	m.queries.Add(context.Background(), 1, metric.WithAttributes(semconv.TorznabFunctionKey.String(t), semconv.TorznabResultKey.String(result)))
}

func (m *metrics) Download(result string) {
	m.downloads.Add(context.Background(), 1, metric.WithAttributes(semconv.DownloadResultKey.String(result)))
}

func (m *metrics) Rename(result string) {
	m.renames.Add(context.Background(), 1, metric.WithAttributes(semconv.RenameResultKey.String(result)))
}

type backuper interface {
	Backup(ctx context.Context, dest string) error
}

// backupOnce writes today's snapshot if it does not exist yet, then prunes.
func backupOnce(ctx context.Context, st backuper, dir string, keep int, now time.Time, log *slog.Logger) error {
	name := filepath.Join(dir, "rss2torznab-"+now.UTC().Format("20060102")+".db")
	if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	// Write under a temporary name and publish only a complete snapshot: a failed VACUUM INTO can
	// leave a partial file, which must neither count toward retention nor block a retry.
	tmp := name + ".tmp"
	_ = os.Remove(tmp)
	if err := st.Backup(ctx, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, name); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	log.Info("backup written", "file", filepath.Base(name))
	pruneBackups(dir, keep, log)
	return nil
}
