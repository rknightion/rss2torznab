package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/rknightion/rss2torznab/internal/model"
)

// UpsertStats counts what an upsert did.
type UpsertStats struct{ New, Seen, Renamed, Merged, Filled, Duplicate int }

// KeysFunc derives search keys for a release.
type KeysFunc func(model.Release) model.Keys

const releaseCols = `torrent_id, raw_title, category_id, category_name, type, size_bytes, uploader,
 published_at, info_url, freeleech, double_upload, source, first_seen_at, last_seen_at, seen_count,
 gone_at, tvdb_id, tvdb_source, infohash, snap_seeders, snap_leechers, snap_completed, snap_observed_at,
 name_fold, ep_title_fold, country, season, episode_from, episode_to, air_date, year, is_pack, forms,
 norm_version, profile_hash`

type scanner interface{ Scan(dest ...any) error }

func scanHit(sc scanner) (Hit, error) {
	var (
		h                                  Hit
		r                                  = &h.Release
		k                                  = &h.Keys
		catID, fl, du, tvdb, snS, snL, snC sql.NullInt64
		pub, first, last, gone, snObs      sql.NullInt64
		season, epFrom, epTo, year         sql.NullInt64
		uploader, infohash, airDate        sql.NullString
		isPack                             int
		forms                              int
	)
	err := sc.Scan(&r.TorrentID, &r.RawTitle, &catID, &r.CategoryName, &r.Type, &r.SizeBytes, &uploader,
		&pub, &r.InfoURL, &fl, &du, &r.Source, &first, &last, &r.SeenCount,
		&gone, &tvdb, &r.TVDBSource, &infohash, &snS, &snL, &snC, &snObs,
		&k.NameFold, &k.EpisodeTitleFold, &k.Country, &season, &epFrom, &epTo, &airDate, &year, &isPack, &forms,
		&k.Version, &k.ProfileHash)
	if err != nil {
		return h, err
	}
	r.CategoryID = nullInt(catID)
	r.Uploader = nullStr(uploader)
	r.PublishedAt, r.FirstSeenAt, r.LastSeenAt = fromUnix(pub), fromUnix(first), fromUnix(last)
	r.Freeleech, r.DoubleUpload = nullBool(fl), nullBool(du)
	if gone.Valid {
		t := fromUnix(gone)
		r.GoneAt = &t
	}
	if tvdb.Valid {
		v := tvdb.Int64
		r.TVDBID = &v
	}
	r.Infohash = nullStr(infohash)
	if snS.Valid {
		r.Snapshot = &model.Snapshot{Seeders: int(snS.Int64), Leechers: int(snL.Int64), Completed: int(snC.Int64), ObservedAt: fromUnix(snObs)}
	}
	k.Season, k.EpisodeFrom, k.EpisodeTo, k.Year = nullInt(season), nullInt(epFrom), nullInt(epTo), nullInt(year)
	if airDate.Valid {
		if d, err := model.ParseDate(airDate.String); err == nil {
			k.AirDate = &d
		}
	}
	k.IsPack = isPack != 0
	if forms < 0 || forms > 0xff {
		forms = 0
	}
	k.Forms = model.FormSet(forms) // #nosec G115 -- bounded to a byte above
	return h, nil
}

func nullInt(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}

func nullStr(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	v := n.String
	return &v
}

func nullBool(n sql.NullInt64) *bool {
	if !n.Valid {
		return nil
	}
	v := n.Int64 != 0
	return &v
}

func boolArg(b *bool) any {
	if b == nil {
		return nil
	}
	if *b {
		return 1
	}
	return 0
}

func intArg[T int | int64](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

func keyArgs(k model.Keys) []any {
	var air any
	if k.AirDate != nil {
		air = k.AirDate.String()
	}
	pack := 0
	if k.IsPack {
		pack = 1
	}
	return []any{k.NameFold, k.EpisodeTitleFold, k.Country, intArg(k.Season), intArg(k.EpisodeFrom), intArg(k.EpisodeTo),
		air, intArg(k.Year), pack, int(k.Forms), k.Version, k.ProfileHash}
}

const keySet = `name_fold = ?, ep_title_fold = ?, country = ?, season = ?, episode_from = ?, episode_to = ?,
 air_date = ?, year = ?, is_pack = ?, forms = ?, norm_version = ?, profile_hash = ?`

func insertRelease(ctx context.Context, tx *sql.Tx, r model.Release, k model.Keys) error {
	var snS, snL, snC, snObs any
	if r.Snapshot != nil {
		snS, snL, snC, snObs = r.Snapshot.Seeders, r.Snapshot.Leechers, r.Snapshot.Completed, unix(r.Snapshot.ObservedAt)
	}
	args := []any{r.TorrentID, r.RawTitle, intArg(r.CategoryID), r.CategoryName, r.Type, r.SizeBytes, r.Uploader,
		r.PublishedAt.Unix(), r.InfoURL, boolArg(r.Freeleech), boolArg(r.DoubleUpload), r.Source,
		r.FirstSeenAt.Unix(), r.LastSeenAt.Unix(), max(r.SeenCount, 1),
		intArg(r.TVDBID), r.TVDBSource, r.Infohash, snS, snL, snC, snObs}
	args = append(args, keyArgs(k)...)
	_, err := tx.ExecContext(ctx, `INSERT INTO releases (torrent_id, raw_title, category_id, category_name, type,
 size_bytes, uploader, published_at, info_url, freeleech, double_upload, source, first_seen_at, last_seen_at,
 seen_count, tvdb_id, tvdb_source, infohash, snap_seeders, snap_leechers, snap_completed, snap_observed_at,
 name_fold, ep_title_fold, country, season, episode_from, episode_to, air_date, year, is_pack, forms,
 norm_version, profile_hash) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, args...)
	return err
}

type existing struct {
	source, rawTitle, tvdbSource string
}

func lookup(ctx context.Context, tx *sql.Tx, id int64) (*existing, error) {
	var e existing
	err := tx.QueryRowContext(ctx, `SELECT source, raw_title, tvdb_source FROM releases WHERE torrent_id = ?`, id).Scan(&e.source, &e.rawTitle, &e.tvdbSource)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &e, err
}

// UpsertFeedItems stores feed items in one transaction. Feed data wins over imported data, but a
// TVDB id, infohash and snapshot already held are kept. Seeing a release again clears gone_at.
func (s *Store) UpsertFeedItems(ctx context.Context, rs []model.Release, keys KeysFunc) (UpsertStats, error) {
	var st UpsertStats
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return st, fmt.Errorf("upsert feed: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range rs {
		e, err := lookup(ctx, tx, r.TorrentID)
		if err != nil {
			return st, fmt.Errorf("upsert feed %d: %w", r.TorrentID, err)
		}
		k := keys(r)
		if e == nil {
			if err := insertRelease(ctx, tx, r, k); err != nil {
				return st, fmt.Errorf("upsert feed %d: %w", r.TorrentID, err)
			}
			st.New++
			continue
		}
		tvdbClause, tvdbArgs := "", []any{}
		if e.tvdbSource != model.TVDBSourceImport && r.TVDBID != nil {
			tvdbClause, tvdbArgs = ", tvdb_id = ?, tvdb_source = ?", []any{*r.TVDBID, r.TVDBSource}
		}
		switch {
		case e.source == "import":
			args := []any{r.RawTitle, intArg(r.CategoryID), r.CategoryName, r.Type, r.SizeBytes, r.Uploader, r.PublishedAt.Unix(),
				r.InfoURL, boolArg(r.Freeleech), boolArg(r.DoubleUpload), r.Source, r.LastSeenAt.Unix()}
			args = append(args, tvdbArgs...)
			args = append(args, keyArgs(k)...)
			args = append(args, r.TorrentID)
			// #nosec G202 -- only constant clauses are joined; every value is a bound parameter
			_, err = tx.ExecContext(ctx, `UPDATE releases SET raw_title = ?, category_id = ?, category_name = ?, type = ?,
 size_bytes = ?, uploader = ?, published_at = ?, info_url = ?, freeleech = ?, double_upload = ?, source = ?,
 last_seen_at = ?, seen_count = seen_count + 1, gone_at = NULL`+tvdbClause+`, `+keySet+` WHERE torrent_id = ?`, args...)
			st.Merged++
		case e.rawTitle != r.RawTitle:
			args := []any{r.RawTitle, r.LastSeenAt.Unix()}
			args = append(args, tvdbArgs...)
			args = append(args, keyArgs(k)...)
			args = append(args, r.TorrentID)
			// #nosec G202 -- only constant clauses are joined; every value is a bound parameter
			_, err = tx.ExecContext(ctx, `UPDATE releases SET raw_title = ?, last_seen_at = ?, seen_count = seen_count + 1, gone_at = NULL`+tvdbClause+`, `+keySet+` WHERE torrent_id = ?`, args...)
			st.Renamed++
		default:
			args := append([]any{r.LastSeenAt.Unix()}, tvdbArgs...)
			args = append(args, r.TorrentID)
			// #nosec G202 -- only constant clauses are joined; every value is a bound parameter
			_, err = tx.ExecContext(ctx, `UPDATE releases SET last_seen_at = ?, seen_count = seen_count + 1, gone_at = NULL`+tvdbClause+` WHERE torrent_id = ?`, args...)
			st.Seen++
		}
		if err != nil {
			return st, fmt.Errorf("upsert feed %d: %w", r.TorrentID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return st, fmt.Errorf("upsert feed: %w", err)
	}
	return st, nil
}

// UpsertImported inserts imported rows that are absent. For a row that exists, it fills only a null
// TVDB id, infohash or snapshot.
func (s *Store) UpsertImported(ctx context.Context, rs []model.Release, keys KeysFunc) (UpsertStats, error) {
	return s.UpsertImportedWithRun(ctx, rs, keys, nil)
}

// UpsertImportedWithRun is UpsertImported that also saves an import checkpoint in the same
// transaction, so the rows and the checkpoint commit together or not at all. run builds the
// checkpoint from the batch's stats; nil saves none.
func (s *Store) UpsertImportedWithRun(ctx context.Context, rs []model.Release, keys KeysFunc, run func(UpsertStats) ImportRun) (UpsertStats, error) {
	var st UpsertStats
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return st, fmt.Errorf("upsert import: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range rs {
		r.Source = "import"
		if r.TVDBID != nil {
			r.TVDBSource = model.TVDBSourceImport
		}
		e, err := lookup(ctx, tx, r.TorrentID)
		if err != nil {
			return st, fmt.Errorf("upsert import %d: %w", r.TorrentID, err)
		}
		if e == nil {
			if err := insertRelease(ctx, tx, r, keys(r)); err != nil {
				return st, fmt.Errorf("upsert import %d: %w", r.TorrentID, err)
			}
			st.New++
			continue
		}
		var snS, snL, snC, snObs any
		if r.Snapshot != nil {
			snS, snL, snC, snObs = r.Snapshot.Seeders, r.Snapshot.Leechers, r.Snapshot.Completed, unix(r.Snapshot.ObservedAt)
		}
		res, err := tx.ExecContext(ctx, `UPDATE releases SET
 tvdb_id = CASE WHEN tvdb_id IS NULL THEN ? ELSE tvdb_id END,
 tvdb_source = CASE WHEN tvdb_id IS NULL AND ? IS NOT NULL THEN 'import' ELSE tvdb_source END,
 infohash = COALESCE(infohash, ?),
 snap_seeders = COALESCE(snap_seeders, ?), snap_leechers = COALESCE(snap_leechers, ?),
 snap_completed = COALESCE(snap_completed, ?), snap_observed_at = COALESCE(snap_observed_at, ?)
 WHERE torrent_id = ? AND ((tvdb_id IS NULL AND ? IS NOT NULL) OR (infohash IS NULL AND ? IS NOT NULL) OR (snap_seeders IS NULL AND ? IS NOT NULL))`,
			intArg(r.TVDBID), intArg(r.TVDBID), r.Infohash, snS, snL, snC, snObs, r.TorrentID, intArg(r.TVDBID), r.Infohash, snS)
		if err != nil {
			return st, fmt.Errorf("upsert import %d: %w", r.TorrentID, err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			st.Filled++
		} else {
			st.Duplicate++
		}
	}
	if run != nil {
		if err := saveImportRun(ctx, tx, run(st)); err != nil {
			return st, fmt.Errorf("upsert import: save checkpoint: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return st, fmt.Errorf("upsert import: %w", err)
	}
	return st, nil
}

// Get returns one release, or ErrNotFound.
func (s *Store) Get(ctx context.Context, id int64) (Hit, error) {
	h, err := scanHit(s.r.QueryRowContext(ctx, `SELECT `+releaseCols+` FROM releases WHERE torrent_id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return h, ErrNotFound
	}
	return h, err
}

// MarkGone records that the site no longer serves a release.
func (s *Store) MarkGone(ctx context.Context, id int64, at time.Time) error {
	_, err := s.w.ExecContext(ctx, `UPDATE releases SET gone_at = ? WHERE torrent_id = ?`, at.Unix(), id)
	return err
}

// SetInfohash records an infohash read from a fetched torrent.
func (s *Store) SetInfohash(ctx context.Context, id int64, h string) error {
	_, err := s.w.ExecContext(ctx, `UPDATE releases SET infohash = ? WHERE torrent_id = ?`, h, id)
	return err
}

type tvdbUpdate struct {
	id   int64
	tvdb int64
}

func setCatalogueTVDBTx(ctx context.Context, tx *sql.Tx, match func(nameFold, country string) (int64, bool)) (int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT torrent_id, tvdb_id, tvdb_source, name_fold, country FROM releases WHERE tvdb_source != ?`, model.TVDBSourceImport)
	if err != nil {
		return 0, err
	}
	var (
		matched int
		toSet   []tvdbUpdate
		toClear []int64
	)
	for rows.Next() {
		var (
			id        int64
			curTVDB   sql.NullInt64
			curSource string
			nameFold  string
			country   string
		)
		if err := rows.Scan(&id, &curTVDB, &curSource, &nameFold, &country); err != nil {
			_ = rows.Close()
			return 0, err
		}
		var wantID int64
		var ok bool
		if match != nil {
			wantID, ok = match(nameFold, country)
		}
		if ok {
			matched++
			if !curTVDB.Valid || curTVDB.Int64 != wantID || curSource != model.TVDBSourceCatalogue {
				toSet = append(toSet, tvdbUpdate{id: id, tvdb: wantID})
			}
			continue
		}
		if curSource == model.TVDBSourceCatalogue || curTVDB.Valid {
			toClear = append(toClear, id)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if len(toClear) > 0 {
		if err := clearTVDBTx(ctx, tx, toClear); err != nil {
			return 0, err
		}
	}
	if len(toSet) > 0 {
		if err := applyTVDBTx(ctx, tx, toSet); err != nil {
			return 0, err
		}
	}
	return matched, nil
}

func clearTVDBTx(ctx context.Context, tx *sql.Tx, ids []int64) error {
	stmt, err := tx.PrepareContext(ctx, `UPDATE releases SET tvdb_id = NULL, tvdb_source = '' WHERE torrent_id = ? AND tvdb_source != ?`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, id := range ids {
		if _, err := stmt.ExecContext(ctx, id, model.TVDBSourceImport); err != nil {
			return err
		}
	}
	return nil
}

func applyTVDBTx(ctx context.Context, tx *sql.Tx, updates []tvdbUpdate) error {
	stmt, err := tx.PrepareContext(ctx, `UPDATE releases SET tvdb_id = ?, tvdb_source = ? WHERE torrent_id = ? AND tvdb_source != ?`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, u := range updates {
		if _, err := stmt.ExecContext(ctx, u.tvdb, model.TVDBSourceCatalogue, u.id, model.TVDBSourceImport); err != nil {
			return err
		}
	}
	return nil
}

// RederiveKeys rewrites the keys of every row whose version or profile hash differs, in batches.
func (s *Store) RederiveKeys(ctx context.Context, version int, profileHash string, keys KeysFunc, batch int) (int, error) {
	total := 0
	var after int64 = -1
	for {
		rows, err := s.r.QueryContext(ctx, `SELECT `+releaseCols+` FROM releases WHERE torrent_id > ? AND (norm_version != ? OR profile_hash != ?) ORDER BY torrent_id LIMIT ?`, after, version, profileHash, batch)
		if err != nil {
			return total, err
		}
		var hits []Hit
		for rows.Next() {
			h, err := scanHit(rows)
			if err != nil {
				_ = rows.Close()
				return total, err
			}
			hits = append(hits, h)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return total, err
		}
		if len(hits) == 0 {
			return total, nil
		}
		tx, err := s.w.BeginTx(ctx, nil)
		if err != nil {
			return total, err
		}
		for _, h := range hits {
			args := append(keyArgs(keys(h.Release)), h.Release.TorrentID)
			if _, err := tx.ExecContext(ctx, `UPDATE releases SET `+keySet+` WHERE torrent_id = ?`, args...); err != nil {
				_ = tx.Rollback()
				return total, err
			}
			after = h.Release.TorrentID
		}
		if err := tx.Commit(); err != nil {
			return total, err
		}
		total += len(hits)
	}
}
