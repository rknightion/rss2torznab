package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// BrowseState narrows Browse to releases in one serving state.
type BrowseState string

// Browse states. A release is served when it is not gone and passes the serving filter.
const (
	BrowseAll    BrowseState = ""
	BrowseServed BrowseState = "served"
	BrowseRaw    BrowseState = "raw"    // served, but the title was not recognised
	BrowseHidden BrowseState = "hidden" // kept, but the serving filter excludes it
	BrowseGone   BrowseState = "gone"   // the site no longer has it
)

// BrowseWord is one search word: as typed, and folded. Fold may be empty.
type BrowseWord struct{ Text, Fold string }

// BrowseQuery selects a page of releases for a person to read, whatever their serving state.
type BrowseQuery struct {
	Serving Filter // what the Torznab side serves
	State   BrowseState
	Words   []BrowseWord // each must appear in the raw title or the folded name
	Type    string
	Source  string
	TVDBID  *int64
	Limit   int
	Offset  int
}

func likePart(s string) string {
	return "%" + strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(s) + "%"
}

func (q BrowseQuery) where() *where {
	w := &where{}
	serving := &where{}
	f := q.Serving
	f.IncludeGone = true
	f.apply(serving)
	switch q.State {
	case BrowseServed, BrowseRaw:
		w.add("gone_at IS NULL")
		w.add("("+serving.sql()+")", serving.args...)
		if q.State == BrowseRaw {
			w.add("forms = 0")
		}
	case BrowseHidden:
		w.add("gone_at IS NULL")
		w.add("NOT ("+serving.sql()+")", serving.args...)
	case BrowseGone:
		w.add("gone_at IS NOT NULL")
	}
	for _, t := range q.Words {
		if t.Fold == "" {
			w.add(`raw_title LIKE ? ESCAPE '\'`, likePart(t.Text))
			continue
		}
		w.add(`(raw_title LIKE ? ESCAPE '\' OR name_fold LIKE ? ESCAPE '\')`, likePart(t.Text), likePart(t.Fold))
	}
	if q.Type != "" {
		w.add("type = ?", q.Type)
	}
	if q.Source != "" {
		w.add("source = ?", q.Source)
	}
	if q.TVDBID != nil {
		w.add("tvdb_id = ?", *q.TVDBID)
	}
	return w
}

// Browse returns one page of releases, newest first, and how many match in all.
func (s *Store) Browse(ctx context.Context, q BrowseQuery) ([]Hit, int, error) {
	w := q.where()
	var total int
	// #nosec G202 -- only constant clauses are joined; every value is a bound parameter
	if err := s.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM releases WHERE `+w.sql(), w.args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("browse: %w", err)
	}
	// #nosec G202 -- as above
	rows, err := s.r.QueryContext(ctx, `SELECT `+releaseCols+` FROM releases WHERE `+w.sql()+` ORDER BY published_at DESC, torrent_id DESC LIMIT ? OFFSET ?`,
		append(w.args, q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("browse: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Hit
	for rows.Next() {
		h, err := scanHit(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("browse: %w", err)
		}
		out = append(out, h)
	}
	return out, total, rows.Err()
}

// Totals summarises the store.
type Totals struct {
	Releases int // every stored release
	Served   int // not gone and passing the serving filter
	Raw      int // served with an unrecognised title
	Hidden   int // kept but never served
	Gone     int
	New      int // first seen since the given time
	Matched  int // carrying a TVDB id
}

// Totals counts the store's releases by serving state.
func (s *Store) Totals(ctx context.Context, serving Filter, newSince time.Time) (Totals, error) {
	w := &where{}
	serving.IncludeGone = false
	serving.apply(w)
	args := append([]any{newSince.Unix()}, w.args...)
	args = append(args, w.args...)
	var t Totals
	// #nosec G202 -- only constant clauses are joined; every value is a bound parameter
	err := s.r.QueryRowContext(ctx, `SELECT COUNT(*),
 COALESCE(SUM(gone_at IS NOT NULL), 0), COALESCE(SUM(first_seen_at >= ?), 0), COALESCE(SUM(tvdb_id IS NOT NULL), 0),
 COALESCE(SUM(`+w.sql()+`), 0), COALESCE(SUM(forms = 0 AND `+w.sql()+`), 0) FROM releases`, args...).
		Scan(&t.Releases, &t.Gone, &t.New, &t.Matched, &t.Served, &t.Raw)
	if err != nil {
		return t, fmt.Errorf("totals: %w", err)
	}
	t.Hidden = t.Releases - t.Gone - t.Served
	return t, nil
}

// CountUnplaced returns the number of stored releases with no parsed title forms.
func (s *Store) CountUnplaced(ctx context.Context) (int, error) {
	var n int
	err := s.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM releases WHERE forms = 0`).Scan(&n)
	return n, err
}

// SeriesReleases is what the store holds for one TVDB series.
type SeriesReleases struct {
	Releases int
	LatestAt time.Time
}

// ReleasesBySeries counts stored releases by TVDB id, gone releases excluded.
func (s *Store) ReleasesBySeries(ctx context.Context) (map[int64]SeriesReleases, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT tvdb_id, COUNT(*), MAX(published_at) FROM releases WHERE tvdb_id IS NOT NULL AND gone_at IS NULL GROUP BY tvdb_id`)
	if err != nil {
		return nil, fmt.Errorf("releases by series: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]SeriesReleases{}
	for rows.Next() {
		var id int64
		var r SeriesReleases
		var at sql.NullInt64
		if err := rows.Scan(&id, &r.Releases, &at); err != nil {
			return nil, fmt.Errorf("releases by series: %w", err)
		}
		r.LatestAt = fromUnix(at)
		out[id] = r
	}
	return out, rows.Err()
}

// Sources lists the distinct release sources, sorted.
func (s *Store) Sources(ctx context.Context) ([]string, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT DISTINCT source FROM releases ORDER BY source`)
	if err != nil {
		return nil, fmt.Errorf("sources: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("sources: %w", err)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ImportRuns lists import checkpoints, newest first.
func (s *Store) ImportRuns(ctx context.Context) ([]ImportRun, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT sha256, path, last_line, new, duplicate, rejected, started_at, finished_at FROM import_runs ORDER BY started_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("import runs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []ImportRun
	for rows.Next() {
		var r ImportRun
		var started, finished sql.NullInt64
		if err := rows.Scan(&r.SHA256, &r.Path, &r.LastLine, &r.New, &r.Duplicate, &r.Rejected, &started, &finished); err != nil {
			return nil, fmt.Errorf("import runs: %w", err)
		}
		r.StartedAt, r.FinishedAt = fromUnix(started), fromUnix(finished)
		out = append(out, r)
	}
	return out, rows.Err()
}
