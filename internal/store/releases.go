package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rknightion/rss2torznab/internal/model"
)

// UpsertStats counts what an upsert did.
type UpsertStats struct{ New, Seen, Renamed, Merged, Filled, Duplicate int }

// KeysFunc derives search keys for a release.
type KeysFunc func(model.Release) model.Keys

const releaseCols = `torrent_id, raw_title, category_id, category_name, type, size_bytes, uploader,
 published_at, info_url, freeleech, double_upload, internal, source, first_seen_at, last_seen_at, seen_count,
 gone_at, tvdb_id, tvdb_source, tmdb_id, infohash, snap_seeders, snap_leechers, snap_completed, snap_observed_at,
 name_fold, ep_title_fold, country, season, episode_from, episode_to, air_date, year, is_pack, forms,
 norm_version, profile_hash`

type scanner interface{ Scan(dest ...any) error }

func scanHit(sc scanner) (Hit, error) {
	var (
		h                                              Hit
		r                                              = &h.Release
		k                                              = &h.Keys
		catID, fl, du, intl, tvdb, tmdb, snS, snL, snC sql.NullInt64
		pub, first, last, gone, snObs                  sql.NullInt64
		season, epFrom, epTo, year                     sql.NullInt64
		uploader, infohash, airDate                    sql.NullString
		isPack                                         int
		forms                                          int
	)
	err := sc.Scan(&r.TorrentID, &r.RawTitle, &catID, &r.CategoryName, &r.Type, &r.SizeBytes, &uploader,
		&pub, &r.InfoURL, &fl, &du, &intl, &r.Source, &first, &last, &r.SeenCount,
		&gone, &tvdb, &r.TVDBSource, &tmdb, &infohash, &snS, &snL, &snC, &snObs,
		&k.NameFold, &k.EpisodeTitleFold, &k.Country, &season, &epFrom, &epTo, &airDate, &year, &isPack, &forms,
		&k.Version, &k.ProfileHash)
	if err != nil {
		return h, err
	}
	r.CategoryID = nullInt(catID)
	r.Uploader = nullStr(uploader)
	r.PublishedAt, r.FirstSeenAt, r.LastSeenAt = fromUnix(pub), fromUnix(first), fromUnix(last)
	r.Freeleech, r.DoubleUpload, r.Internal = nullBool(fl), nullBool(du), nullBool(intl)
	if gone.Valid {
		t := fromUnix(gone)
		r.GoneAt = &t
	}
	if tvdb.Valid {
		v := tvdb.Int64
		r.TVDBID = &v
	}
	if tmdb.Valid {
		v := tmdb.Int64
		r.TMDBID = &v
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
		r.PublishedAt.Unix(), r.InfoURL, boolArg(r.Freeleech), boolArg(r.DoubleUpload), boolArg(r.Internal), r.Source,
		r.FirstSeenAt.Unix(), r.LastSeenAt.Unix(), max(r.SeenCount, 1),
		intArg(r.TVDBID), r.TVDBSource, intArg(r.TMDBID), r.Infohash, snS, snL, snC, snObs}
	args = append(args, keyArgs(k)...)
	_, err := tx.ExecContext(ctx, `INSERT INTO releases (torrent_id, raw_title, category_id, category_name, type,
 size_bytes, uploader, published_at, info_url, freeleech, double_upload, internal, source, first_seen_at, last_seen_at,
 seen_count, tvdb_id, tvdb_source, tmdb_id, infohash, snap_seeders, snap_leechers, snap_completed, snap_observed_at,
 name_fold, ep_title_fold, country, season, episode_from, episode_to, air_date, year, is_pack, forms,
 norm_version, profile_hash) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, args...)
	return err
}

type existing struct {
	source, rawTitle, tvdbSource          string
	tvdbID, tmdbID                        sql.NullInt64
	hasInternal, hasInfohash, hasSnapshot bool
}

func lookup(ctx context.Context, tx *sql.Tx, id int64) (*existing, error) {
	var e existing
	var infohash sql.NullString
	var intl, snapSeeders sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT source, raw_title, tvdb_id, tvdb_source, tmdb_id, internal, infohash, snap_seeders FROM releases WHERE torrent_id = ?`, id).
		Scan(&e.source, &e.rawTitle, &e.tvdbID, &e.tvdbSource, &e.tmdbID, &intl, &infohash, &snapSeeders)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	e.hasInternal = intl.Valid
	e.hasInfohash = infohash.Valid
	e.hasSnapshot = snapSeeders.Valid
	return &e, err
}

func hasCatalogueTx(ctx context.Context, tx *sql.Tx) (bool, error) {
	var one int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM catalogue LIMIT 1`).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// lookupCatalogueTMDB returns the single TVDB id mapped to tmdbID in the stored catalogue.
// mapped is true only when exactly one series carries tmdbID. hasCatalogue reports whether
// the stored catalogue holds any series at all.
func lookupCatalogueTMDB(ctx context.Context, tx *sql.Tx, tmdbID int64) (tvdbID int64, mapped, hasCatalogue bool, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT tvdb_id FROM catalogue WHERE tmdb_id = ? LIMIT 2`, tmdbID)
	if err != nil {
		return 0, false, false, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, false, false, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, false, false, err
	}
	if err := rows.Close(); err != nil {
		return 0, false, false, err
	}
	if len(ids) == 1 {
		return ids[0], true, true, nil
	}
	if len(ids) > 1 {
		return 0, false, true, nil
	}
	hasCatalogue, err = hasCatalogueTx(ctx, tx)
	if err != nil {
		return 0, false, false, err
	}
	return 0, false, hasCatalogue, nil
}

// UpsertFeedItems stores feed items in one transaction. Feed data wins over imported data, but a
// TVDB id from import (or a unique TMDB match in the stored catalogue), infohash and snapshot already
// held are kept. On an unmatched rename when a catalogue is stored, a stale catalogue-sourced
// TVDB id is cleared. Seeing a release again clears gone_at.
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
		if e.tvdbSource != model.TVDBSourceImport {
			switch {
			case e.tmdbID.Valid && e.tmdbID.Int64 > 0:
				tvdbID, mapped, hasCatalogue, err := lookupCatalogueTMDB(ctx, tx, e.tmdbID.Int64)
				if err != nil {
					return st, fmt.Errorf("upsert feed %d: %w", r.TorrentID, err)
				}
				switch {
				case mapped:
					if !e.tvdbID.Valid || e.tvdbID.Int64 != tvdbID || e.tvdbSource != model.TVDBSourceCatalogue {
						tvdbClause, tvdbArgs = ", tvdb_id = ?, tvdb_source = ?", []any{tvdbID, model.TVDBSourceCatalogue}
					}
				case !hasCatalogue && e.tvdbID.Valid:
					// No stored catalogue yet; preserve the existing TMDB-resolved id over a name match.
				case r.TVDBID != nil:
					tvdbClause, tvdbArgs = ", tvdb_id = ?, tvdb_source = ?", []any{*r.TVDBID, r.TVDBSource}
				case e.rawTitle != r.RawTitle && e.tvdbSource == model.TVDBSourceCatalogue:
					tvdbClause = ", tvdb_id = NULL, tvdb_source = ''"
				}
			case r.TVDBID != nil:
				tvdbClause, tvdbArgs = ", tvdb_id = ?, tvdb_source = ?", []any{*r.TVDBID, r.TVDBSource}
			case e.rawTitle != r.RawTitle && e.tvdbSource == model.TVDBSourceCatalogue:
				hasCatalogue, err := hasCatalogueTx(ctx, tx)
				if err != nil {
					return st, fmt.Errorf("upsert feed %d: %w", r.TorrentID, err)
				}
				if hasCatalogue {
					tvdbClause = ", tvdb_id = NULL, tvdb_source = ''"
				}
			}
		}
		sourceClause := ""
		args := []any{r.RawTitle, intArg(r.CategoryID), r.CategoryName, r.Type, r.SizeBytes, r.Uploader, r.PublishedAt.Unix(),
			r.InfoURL, boolArg(r.Freeleech), boolArg(r.DoubleUpload)}
		switch {
		case e.source == "import":
			sourceClause = ", source = ?"
			args = append(args, r.Source)
			st.Merged++
		case e.rawTitle != r.RawTitle:
			st.Renamed++
		default:
			st.Seen++
		}
		args = append(args, r.LastSeenAt.Unix())
		args = append(args, tvdbArgs...)
		args = append(args, keyArgs(k)...)
		args = append(args, r.TorrentID)
		// #nosec G202 -- only constant clauses are joined; every value is a bound parameter
		_, err = tx.ExecContext(ctx, `UPDATE releases SET raw_title = ?, category_id = ?, category_name = ?, type = ?,
 size_bytes = ?, uploader = ?, published_at = ?, info_url = ?, freeleech = ?, double_upload = ?`+sourceClause+`,
 last_seen_at = ?, seen_count = seen_count + 1, gone_at = NULL`+tvdbClause+`, `+keySet+` WHERE torrent_id = ?`, args...)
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
// TVDB id, TMDB id, internal flag, infohash or snapshot.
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
		if r.TVDBID != nil && r.TVDBSource == "" {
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
		var sets []string
		var args []any
		fillTMDB := !e.tmdbID.Valid && r.TMDBID != nil
		if fillTMDB {
			sets = append(sets, "tmdb_id = ?")
			args = append(args, *r.TMDBID)
		}
		if e.tvdbSource != model.TVDBSourceImport {
			switch {
			case r.TVDBID != nil && r.TVDBSource == model.TVDBSourceImport:
				if !e.tvdbID.Valid || e.tvdbID.Int64 != *r.TVDBID || e.tvdbSource != model.TVDBSourceImport {
					sets = append(sets, "tvdb_id = ?, tvdb_source = ?")
					args = append(args, *r.TVDBID, model.TVDBSourceImport)
				}
			case fillTMDB:
				tvdbID, mapped, _, err := lookupCatalogueTMDB(ctx, tx, *r.TMDBID)
				if err != nil {
					return st, fmt.Errorf("upsert import %d: %w", r.TorrentID, err)
				}
				switch {
				case mapped:
					if !e.tvdbID.Valid || e.tvdbID.Int64 != tvdbID || e.tvdbSource != model.TVDBSourceCatalogue {
						sets = append(sets, "tvdb_id = ?, tvdb_source = ?")
						args = append(args, tvdbID, model.TVDBSourceCatalogue)
					}
				case !e.tvdbID.Valid && r.TVDBID != nil:
					sets = append(sets, "tvdb_id = ?, tvdb_source = ?")
					args = append(args, *r.TVDBID, r.TVDBSource)
				}
			}
		}
		if !e.hasInternal && r.Internal != nil {
			sets = append(sets, "internal = ?")
			args = append(args, boolArg(r.Internal))
		}
		if !e.hasInfohash && r.Infohash != nil {
			sets = append(sets, "infohash = ?")
			args = append(args, *r.Infohash)
		}
		if !e.hasSnapshot && r.Snapshot != nil {
			sets = append(sets, "snap_seeders = ?, snap_leechers = ?, snap_completed = ?, snap_observed_at = ?")
			args = append(args, r.Snapshot.Seeders, r.Snapshot.Leechers, r.Snapshot.Completed, unix(r.Snapshot.ObservedAt))
		}
		if len(sets) == 0 {
			st.Duplicate++
			continue
		}
		args = append(args, r.TorrentID)
		// #nosec G202 -- only constant clauses are joined; every value is a bound parameter
		if _, err := tx.ExecContext(ctx, `UPDATE releases SET `+strings.Join(sets, ", ")+` WHERE torrent_id = ?`, args...); err != nil {
			return st, fmt.Errorf("upsert import %d: %w", r.TorrentID, err)
		}
		st.Filled++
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

func setCatalogueTVDBTx(ctx context.Context, tx *sql.Tx, match func(tmdbID *int64, nameFold, country string) (int64, bool)) (int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT torrent_id, tvdb_id, tvdb_source, tmdb_id, name_fold, country FROM releases WHERE tvdb_source != ?`, model.TVDBSourceImport)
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
			curTMDB   sql.NullInt64
			nameFold  string
			country   string
		)
		if err := rows.Scan(&id, &curTVDB, &curSource, &curTMDB, &nameFold, &country); err != nil {
			_ = rows.Close()
			return 0, err
		}
		var tmdbPtr *int64
		if curTMDB.Valid {
			v := curTMDB.Int64
			tmdbPtr = &v
		}
		var wantID int64
		var ok bool
		if match != nil {
			wantID, ok = match(tmdbPtr, nameFold, country)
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
		type derived struct {
			release model.Release
			keys    model.Keys
		}
		batchKeys := make([]derived, len(hits))
		for i, h := range hits {
			batchKeys[i] = derived{release: h.Release, keys: keys(h.Release)}
		}
		tx, err := s.w.BeginTx(ctx, nil)
		if err != nil {
			return total, err
		}
		rewritten := 0
		for _, item := range batchKeys {
			args := append(keyArgs(item.keys), item.release.TorrentID, item.release.RawTitle, item.release.Type, item.release.CategoryName)
			res, err := tx.ExecContext(ctx, `UPDATE releases SET `+keySet+` WHERE torrent_id = ? AND raw_title = ? AND type = ? AND category_name = ?`, args...)
			if err != nil {
				_ = tx.Rollback()
				return total, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				_ = tx.Rollback()
				return total, err
			}
			rewritten += int(n)
			after = item.release.TorrentID
		}
		if err := tx.Commit(); err != nil {
			return total, err
		}
		total += rewritten
	}
}
