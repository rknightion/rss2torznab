package webui

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/rss2torznab/internal/normalise"
	"github.com/rknightion/rss2torznab/internal/search"
	"github.com/rknightion/rss2torznab/internal/store"
	"github.com/rknightion/rss2torznab/internal/torznab"
)

const (
	pageSize = 100
	maxWords = 8
	maxQuery = 200
)

// when is a time for JSON: null when it is zero.
func when(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

type feedView struct {
	Name          string     `json:"name"`
	Interval      int        `json:"interval_seconds"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	LastAttemptAt *time.Time `json:"last_attempt_at"`
	NextPollAt    *time.Time `json:"next_poll_at"`
	Window        int        `json:"window"` // items in the last good poll
	Verdict       verdict    `json:"status"`
}

type gateView struct {
	Verdict       verdict    `json:"status"`
	LastRequestAt *time.Time `json:"last_request_at"`
	BlockedUntil  *time.Time `json:"blocked_until"`
	Failures      int        `json:"failures"`
	Reason        string     `json:"reason"`
	MinGap        string     `json:"min_gap"`
}

type catalogueView struct {
	On          bool       `json:"on"`
	Series      int        `json:"series"`
	RefreshedAt *time.Time `json:"refreshed_at"`
	FailedAt    *time.Time `json:"failed_at,omitempty"`
}

type totalsView struct {
	Releases int `json:"releases"`
	Served   int `json:"served"`
	Raw      int `json:"raw"`
	Hidden   int `json:"hidden"`
	Gone     int `json:"gone"`
	New24h   int `json:"new_24h"`
	Matched  int `json:"matched"`
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	ctx, now := r.Context(), s.cfg.Now()
	day := now.Add(-24 * time.Hour)
	t, err := s.d.Store.Totals(ctx, s.serving, day)
	if err != nil {
		s.fail(w, r, "totals", err)
		return
	}
	gaps, err := s.d.Store.Gaps(ctx)
	if err != nil {
		s.fail(w, r, "gaps", err)
		return
	}
	recent := 0
	for _, g := range gaps {
		if g.DetectedAt.After(day) {
			recent++
		}
	}
	gate := s.d.Gate()
	feeds := []feedView{}
	for i, f := range s.cfg.App.Feeds {
		st, err := s.d.Store.FeedState(ctx, f.Name)
		if err != nil {
			s.fail(w, r, "feed state", err)
			return
		}
		feeds = append(feeds, feedView{
			Name: f.Name, Interval: int(f.Interval.D().Seconds()), LastSuccessAt: when(st.LastSuccessAt), LastAttemptAt: when(st.LastAttemptAt),
			NextPollAt: when(st.NextPollAt), Window: len(st.LastIDs), Verdict: feedVerdict(st, gate, s.earliestPoll(i), now),
		})
	}
	gv := gateView{Verdict: gateVerdict(gate, now), LastRequestAt: when(gate.LastRequestAt), Failures: gate.Failures, Reason: gate.Reason, MinGap: s.cfg.App.Site.MinGap.D().String()}
	if gate.BlockedUntil.After(now) {
		gv.BlockedUntil = when(gate.BlockedUntil)
	}
	var catFailedAt time.Time
	var catHasGood bool
	cv := catalogueView{On: s.d.Catalogue != nil}
	if cv.On {
		refreshedAt := s.d.Catalogue.RefreshedAt()
		catFailedAt = s.d.Catalogue.FailedAt()
		catHasGood = !refreshedAt.IsZero()
		cv.Series, cv.RefreshedAt, cv.FailedAt = s.d.Catalogue.Matcher().Len(), when(refreshedAt), when(catFailedAt)
	}
	var qbitFailedAt time.Time
	if s.d.RenameFailedAt != nil {
		qbitFailedAt = s.d.RenameFailedAt()
	}
	writeJSON(w, map[string]any{
		"now": now.UTC(), "started_at": s.started.UTC(),
		"version": s.cfg.Version, "commit": s.cfg.Commit, "build_date": s.cfg.BuildDate,
		"totals": totalsView{t.Releases, t.Served, t.Raw, t.Hidden, t.Gone, t.New, t.Matched},
		"gaps":   len(gaps), "feeds": feeds, "gate": gv, "catalogue": cv,
		"alerts": alerts(gate, feeds, recent, catFailedAt, catHasGood, qbitFailedAt, now),
	})
}

type releaseView struct {
	ID           int64      `json:"id"`
	Title        string     `json:"title"` // the first form, or the raw title
	RawTitle     string     `json:"raw_title"`
	Type         string     `json:"type"`
	Category     string     `json:"category"`
	SizeBytes    int64      `json:"size_bytes"`
	PublishedAt  *time.Time `json:"published_at"`
	Source       string     `json:"source"`
	TVDBID       *int64     `json:"tvdb_id"`
	Series       string     `json:"series"`
	Freeleech    *bool      `json:"freeleech"`
	DoubleUpload *bool      `json:"double_upload"`
	Verdict      verdict    `json:"status"`
}

func (s *Server) releaseView(h store.Hit) releaseView {
	r := h.Release
	v := releaseView{ID: r.TorrentID, Title: r.RawTitle, RawTitle: r.RawTitle, Type: r.Type, Category: r.CategoryName, SizeBytes: r.SizeBytes,
		PublishedAt: when(r.PublishedAt), Source: r.Source, TVDBID: r.TVDBID, Freeleech: r.Freeleech, DoubleUpload: r.DoubleUpload,
		Verdict: releaseVerdict(h, s.serving)}
	if f := s.forms(h); len(f) > 0 {
		v.Title = f[0].Title
	}
	v.Series = s.seriesTitle(r.TVDBID)
	return v
}

func (s *Server) seriesTitle(id *int64) string {
	if id == nil || s.d.Catalogue == nil {
		return ""
	}
	return s.d.Catalogue.Matcher().SeriesTitle(*id)
}

type formView struct {
	Form  string `json:"form"`
	Title string `json:"title"`
}

// forms renders every title form a release has.
func (s *Server) forms(h store.Hit) []formView {
	out := []formView{}
	p := normalise.Parse(h.Release, s.cfg.Profile)
	if !p.OK {
		return out
	}
	for _, f := range normalise.Ordered(p.Forms) {
		if t, ok := normalise.Render(p, f, ""); ok {
			out = append(out, formView{normalise.FormName(f), t})
		}
	}
	return out
}

// page reads a 1-based page number.
func page(q url.Values) int {
	n, err := strconv.Atoi(q.Get("page"))
	if err != nil || n < 1 || n > 1_000_000 {
		return 1
	}
	return n
}

func words(q string) []store.BrowseWord {
	var out []store.BrowseWord
	for _, t := range strings.Fields(q) {
		out = append(out, store.BrowseWord{Text: t, Fold: normalise.Fold(t)})
		if len(out) == maxWords {
			break
		}
	}
	return out
}

func (s *Server) handleReleases(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if len(q.Get("q")) > maxQuery {
		writeError(w, http.StatusBadRequest, "That search is too long.")
		return
	}
	bq := store.BrowseQuery{Serving: s.serving, State: store.BrowseState(q.Get("state")), Words: words(q.Get("q")),
		Type: q.Get("type"), Source: q.Get("source"), Limit: pageSize, Offset: (page(q) - 1) * pageSize}
	switch bq.State {
	case store.BrowseAll, store.BrowseServed, store.BrowseRaw, store.BrowseHidden, store.BrowseGone:
	default:
		writeError(w, http.StatusBadRequest, "That filter is not known.")
		return
	}
	if v := q.Get("tvdb"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "That TVDB id is not a number.")
			return
		}
		bq.TVDBID = &id
	}
	hits, total, err := s.d.Store.Browse(r.Context(), bq)
	if err != nil {
		s.fail(w, r, "browse", err)
		return
	}
	sources, err := s.d.Store.Sources(r.Context())
	if err != nil {
		s.fail(w, r, "sources", err)
		return
	}
	items := []releaseView{}
	for _, h := range hits {
		items = append(items, s.releaseView(h))
	}
	types := slices.Clone(s.serving.Types)
	slices.Sort(types)
	writeJSON(w, map[string]any{"items": items, "total": total, "page_size": pageSize, "types": types, "sources": sources, "series": s.seriesTitle(bq.TVDBID)})
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

// webURL returns s when a browser may safely open it.
func webURL(s string) string {
	if u, err := url.Parse(s); err == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http") {
		return s
	}
	return ""
}

type umbrellaView struct {
	Series  string `json:"series"`
	TVDBID  int64  `json:"tvdb_id"`
	Season  int    `json:"season"`
	Episode int    `json:"episode"`
	Title   string `json:"title"`
}

func (s *Server) handleRelease(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "That release is not in the store.")
		return
	}
	h, err := s.d.Store.Get(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "That release is not in the store.")
		return
	}
	if err != nil {
		s.fail(w, r, "release", err)
		return
	}
	rel, p := h.Release, normalise.Parse(h.Release, s.cfg.Profile)
	var airDate string
	if p.AirDate != nil {
		airDate = p.AirDate.String()
	}
	defaulted := p.Defaulted
	if defaulted == nil {
		defaulted = []string{}
	}
	out := map[string]any{
		"release": s.releaseView(h),
		"forms":   s.forms(h),
		"parsed": map[string]any{
			"ok": p.OK, "reason": p.Reason, "name": p.Name, "episode_title": p.EpisodeTitle, "country": p.Country, "season": p.Season,
			"episode_from": p.EpisodeFrom, "episode_to": p.EpisodeTo, "air_date": airDate, "year": p.Year, "is_pack": p.IsPack,
			"resolution": p.Resolution, "source": p.Source, "codec": p.Codec, "group": p.Group, "defaulted": defaulted,
		},
		"category_id": rel.CategoryID, "uploader": rel.Uploader, "info_url": webURL(rel.InfoURL),
		"freeleech": rel.Freeleech, "double_upload": rel.DoubleUpload, "internal": rel.Internal,
		"infohash": rel.Infohash, "tvdb_source": rel.TVDBSource, "tmdb_id": rel.TMDBID,
		"first_seen_at": when(rel.FirstSeenAt), "last_seen_at": when(rel.LastSeenAt), "seen_count": rel.SeenCount,
	}
	if rel.GoneAt != nil {
		out["gone_at"] = when(*rel.GoneAt)
	}
	if n := rel.Snapshot; n != nil {
		out["snapshot"] = map[string]any{"seeders": n.Seeders, "leechers": n.Leechers, "completed": n.Completed, "observed_at": when(n.ObservedAt)}
	}
	if s.d.Catalogue != nil {
		m := s.d.Catalogue.Matcher()
		if eps := m.MatchUmbrella(h); len(eps) > 0 {
			e := eps[0]
			name, _ := m.UmbrellaName(e.TVDBID)
			out["umbrella"] = umbrellaView{name, e.TVDBID, e.Season, e.Episode, e.Title}
		}
	}
	writeJSON(w, out)
}

func (s *Server) handleTorrent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "That release is not in the store.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.d.Torrent(w, r, id)
}

type searchItem struct {
	ID           int64      `json:"id"`
	Title        string     `json:"title"`
	Form         string     `json:"form"`
	GUID         string     `json:"guid"`
	Category     int        `json:"category"`
	SizeBytes    int64      `json:"size_bytes"`
	PublishedAt  *time.Time `json:"published_at"`
	TVDBID       *int64     `json:"tvdb_id"`
	Internal     *bool      `json:"internal"`
	Freeleech    *bool      `json:"freeleech"`
	DoubleUpload *bool      `json:"double_upload"`
}

func searchParamHelp(param string) string {
	switch param {
	case "q":
		return "Enter at most " + strconv.Itoa(torznab.MaxQBytes) + " bytes in Query."
	case "offset":
		return "Offset must be a whole number of 0 or more."
	case "limit":
		return "Limit must be a whole number of 0 or more."
	case "season":
		return "Season must be a whole number of 0 or more."
	case "ep":
		return "Enter an Episode number of 0 or more, or a date in MM/DD format."
	case "tvdbid":
		return "TVDB id must be a whole number of 0 or more."
	default:
		return "Check the values in the search form."
	}
}

// handleSearch runs a Torznab query and returns the items /api would, for checking what Prowlarr and
// Sonarr are given. It takes the same parameters, validated the same way.
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	t := q.Get("t")
	if t != "search" && t != "tvsearch" {
		writeError(w, http.StatusBadRequest, "Choose tvsearch or search in Function.")
		return
	}
	p, bad := torznab.ParseParams(t, q)
	if bad != "" {
		writeError(w, http.StatusBadRequest, searchParamHelp(bad))
		return
	}
	res, err := s.d.Search.Do(r.Context(), p)
	if err != nil {
		s.fail(w, r, "search", err)
		return
	}
	items := []searchItem{}
	for _, it := range res.Items {
		items = append(items, s.searchItem(it))
	}
	writeJSON(w, map[string]any{"items": items, "total": res.Total, "offset": res.Offset, "page_size": search.MaxLimit})
}

func (s *Server) searchItem(it search.Item) searchItem {
	cat, _ := s.d.Search.CategoryOf(it.Release.Type)
	form := it.FormName()
	if it.Form == 0 && it.Umbrella == nil {
		form = "raw"
	}
	return searchItem{ID: it.Release.TorrentID, Title: it.Title, Form: form, GUID: it.GUID(), Category: cat,
		SizeBytes: it.Release.SizeBytes, PublishedAt: when(it.Release.PublishedAt), TVDBID: it.Release.TVDBID,
		Internal: it.Release.Internal, Freeleech: it.Release.Freeleech, DoubleUpload: it.Release.DoubleUpload}
}

type seriesView struct {
	TVDBID   int64      `json:"tvdb_id"`
	Title    string     `json:"title"`
	Type     string     `json:"type"`
	Titles   int        `json:"titles"`
	Umbrella bool       `json:"umbrella"`
	Releases int        `json:"releases"`
	LatestAt *time.Time `json:"latest_at"`
}

func (s *Server) handleCatalogue(w http.ResponseWriter, r *http.Request) {
	out := []seriesView{}
	if s.d.Catalogue == nil {
		writeJSON(w, map[string]any{"on": false, "series": out, "refreshed_at": nil})
		return
	}
	series, at, err := s.d.Store.Catalogue(r.Context())
	if err != nil {
		s.fail(w, r, "catalogue", err)
		return
	}
	counts, err := s.d.Store.ReleasesBySeries(r.Context())
	if err != nil {
		s.fail(w, r, "releases by series", err)
		return
	}
	for _, x := range series {
		c := counts[x.TVDBID]
		out = append(out, seriesView{x.TVDBID, x.Title, x.SeriesType, len(x.TitlesFold), slices.Contains(s.cfg.App.Sonarr.UmbrellaSeries, x.TVDBID), c.Releases, when(c.LatestAt)})
	}
	slices.SortFunc(out, func(a, b seriesView) int { return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)) })
	resp := map[string]any{"on": true, "series": out, "refreshed_at": when(at)}
	if fa := when(s.d.Catalogue.FailedAt()); fa != nil {
		resp["failed_at"] = fa
	}
	writeJSON(w, resp)
}

type gapView struct {
	Feed       string     `json:"feed"`
	FromID     int64      `json:"from_id"`
	ToID       int64      `json:"to_id"`
	DetectedAt *time.Time `json:"detected_at"`
}

type importView struct {
	File       string     `json:"file"`
	Lines      int        `json:"lines"`
	New        int        `json:"new"`
	Duplicate  int        `json:"duplicate"`
	Rejected   int        `json:"rejected"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

type backupView struct {
	File      string     `json:"file"`
	SizeBytes int64      `json:"size_bytes"`
	WrittenAt *time.Time `json:"written_at"`
}

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	gaps, err := s.d.Store.Gaps(r.Context())
	if err != nil {
		s.fail(w, r, "gaps", err)
		return
	}
	runs, err := s.d.Store.ImportRuns(r.Context())
	if err != nil {
		s.fail(w, r, "imports", err)
		return
	}
	gv, iv := []gapView{}, []importView{}
	for _, g := range gaps {
		gv = append(gv, gapView{g.Feed, g.FromID, g.ToID, when(g.DetectedAt)})
	}
	for _, x := range runs {
		iv = append(iv, importView{filepath.Base(x.Path), x.LastLine, x.New, x.Duplicate, x.Rejected, when(x.StartedAt), when(x.FinishedAt)})
	}
	writeJSON(w, map[string]any{"gaps": gv, "imports": iv, "backups": s.backups(), "backup_keep": s.cfg.App.Backup.Keep})
}

// backups lists the daily snapshots, newest first. A directory that does not exist yet has none.
func (s *Server) backups() []backupView {
	out := []backupView{}
	ents, _ := os.ReadDir(filepath.Join(s.cfg.App.DataDir, "backups"))
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), "rss2torznab-") || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		if fi, err := e.Info(); err == nil {
			out = append(out, backupView{e.Name(), fi.Size(), when(fi.ModTime())})
		}
	}
	slices.Reverse(out) // names sort by date
	return out
}

func (s *Server) handleSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"groups":  settingsView(s.cfg.App),
		"indexer": map[string]any{"url": safeURL(s.cfg.App.PublicURL), "api_path": "/api", "categories": []int{search.CatTV, search.CatSD, search.CatHD, search.CatUHD}},
		"version": s.cfg.Version, "commit": s.cfg.Commit, "build_date": s.cfg.BuildDate,
	})
}
