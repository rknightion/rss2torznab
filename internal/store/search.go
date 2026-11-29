package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rknightion/rss2torznab/internal/model"
)

// Hit is one stored release with its keys.
type Hit struct {
	Release model.Release
	Keys    model.Keys
}

// Filter limits which releases are served.
type Filter struct {
	Types              []string // allowed site types; empty means all
	ExcludeTypes       []string
	ExcludeCategoryIDs []int
	IncludeGone        bool
}

// SearchQuery is a search with every filter applied in SQL. Tokens and NameIn are folded words.
type SearchQuery struct {
	Filter
	Tokens              []string // each must appear as a whole word in the folded name (and episode title, if IncludeEpisodeTitle)
	IncludeEpisodeTitle bool
	NameIn              []string // exact folded names; ORed with TVDBID
	TVDBID              *int64
	QualYear            *int   // must equal the release's year when it has one
	QualCountry         string // must equal the release's country when it has one
	Season              *int
	Episode             *int
	AirDate             *model.Date
	SeasonOrYear        *int // season equal, or air-date year equal
}

type where struct {
	clauses []string
	args    []any
}

func (w *where) add(c string, a ...any) {
	w.clauses = append(w.clauses, c)
	w.args = append(w.args, a...)
}

func (w *where) sql() string {
	if len(w.clauses) == 0 {
		return "1"
	}
	return strings.Join(w.clauses, " AND ")
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func (f Filter) apply(w *where) {
	if !f.IncludeGone {
		w.add("gone_at IS NULL")
	}
	if len(f.Types) > 0 {
		a := make([]any, len(f.Types))
		for i, t := range f.Types {
			a[i] = t
		}
		w.add("type IN ("+placeholders(len(a))+")", a...)
	}
	if len(f.ExcludeTypes) > 0 {
		a := make([]any, len(f.ExcludeTypes))
		for i, t := range f.ExcludeTypes {
			a[i] = t
		}
		w.add("type NOT IN ("+placeholders(len(a))+")", a...)
	}
	if len(f.ExcludeCategoryIDs) > 0 {
		a := make([]any, len(f.ExcludeCategoryIDs))
		for i, t := range f.ExcludeCategoryIDs {
			a[i] = t
		}
		w.add("(category_id IS NULL OR category_id NOT IN ("+placeholders(len(a))+"))", a...)
	}
}

// likeWord matches a folded token as a whole word in a space-padded column. Folded tokens hold only
// [a-z0-9], so they carry no LIKE metacharacters; escaping is still applied.
func likeWord(tok string) string {
	r := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_")
	return "% " + r.Replace(tok) + " %"
}

func (q SearchQuery) where() *where {
	w := &where{}
	q.apply(w)
	col := "name_fold"
	if q.IncludeEpisodeTitle {
		col = "(name_fold || ep_title_fold)"
	}
	for _, t := range q.Tokens {
		w.add(col+` LIKE ? ESCAPE '\'`, likeWord(t))
	}
	var or []string
	var orArgs []any
	if len(q.NameIn) > 0 {
		for _, n := range q.NameIn {
			orArgs = append(orArgs, n)
		}
		or = append(or, "name_fold IN ("+placeholders(len(q.NameIn))+")")
	}
	if q.TVDBID != nil {
		or = append(or, "tvdb_id = ?")
		orArgs = append(orArgs, *q.TVDBID)
	}
	if len(or) > 0 {
		w.add("("+strings.Join(or, " OR ")+")", orArgs...)
	}
	if q.QualYear != nil {
		w.add("(year IS NULL OR year = ?)", *q.QualYear)
	}
	if q.QualCountry != "" {
		w.add("(country = '' OR country = ?)", q.QualCountry)
	}
	if q.Season != nil {
		w.add("season = ?", *q.Season)
	}
	if q.Episode != nil {
		w.add("episode_from <= ? AND episode_to >= ?", *q.Episode, *q.Episode)
	}
	if q.AirDate != nil {
		w.add("air_date = ?", q.AirDate.String())
	}
	if q.SeasonOrYear != nil {
		w.add("(season = ? OR substr(air_date, 1, 4) = ?)", *q.SeasonOrYear, fmt.Sprintf("%04d", *q.SeasonOrYear))
	}
	return w
}

func (s *Store) hits(ctx context.Context, w *where, limit int) ([]Hit, error) {
	// #nosec G202 -- only constant clauses are joined; every value is a bound parameter
	q := `SELECT ` + releaseCols + ` FROM releases WHERE ` + w.sql() + ` ORDER BY published_at DESC, torrent_id DESC`
	args := w.args
	if limit > 0 {
		q += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Hit
	for rows.Next() {
		h, err := scanHit(rows)
		if err != nil {
			return nil, fmt.Errorf("search: %w", err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// Search returns every release matching q, newest first. Paging is the caller's.
func (s *Store) Search(ctx context.Context, q SearchQuery) ([]Hit, error) {
	return s.hits(ctx, q.where(), 0)
}

// Latest returns the newest n releases passing f.
func (s *Store) Latest(ctx context.Context, f Filter, n int) ([]Hit, error) {
	w := &where{}
	f.apply(w)
	return s.hits(ctx, w, n)
}

// EachFirstSeenSince calls fn for every release first seen at or after since, newest first seen
// first and then by descending torrent id, gone releases included. Rows are streamed, so a large
// store is never held in memory. An error from fn stops the iteration and is returned.
func (s *Store) EachFirstSeenSince(ctx context.Context, since time.Time, fn func(Hit) error) error {
	rows, err := s.r.QueryContext(ctx, `SELECT `+releaseCols+` FROM releases WHERE first_seen_at >= ? ORDER BY first_seen_at DESC, torrent_id DESC`, since.Unix())
	if err != nil {
		return fmt.Errorf("first seen since: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		h, err := scanHit(rows)
		if err != nil {
			return fmt.Errorf("first seen since: %w", err)
		}
		if err := fn(h); err != nil {
			return err
		}
	}
	return rows.Err()
}

// CountItems counts releases passing f, and those among them with two forms (twins in RSS).
func (s *Store) CountItems(ctx context.Context, f Filter, twinMask int) (releases, twins int, err error) {
	w := &where{}
	f.apply(w)
	args := append([]any{twinMask, twinMask}, w.args...)
	err = s.r.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN forms & ? = ? THEN 1 ELSE 0 END), 0) FROM releases WHERE `+w.sql(), args...).Scan(&releases, &twins)
	return releases, twins, err
}

// Count returns the number of stored releases.
func (s *Store) Count(ctx context.Context) (int, error) {
	var n int
	err := s.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM releases`).Scan(&n)
	return n, err
}
