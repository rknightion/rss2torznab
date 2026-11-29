package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/rknightion/rss2torznab/internal/ratelimit"
)

// FeedState is the persisted schedule and result of one feed.
type FeedState struct {
	Feed          string
	NextPollAt    time.Time
	LastAttemptAt time.Time
	LastSuccessAt time.Time
	MaxTorrentID  int64
	LastIDs       []int64
	LastStatus    string
	Failures      int
}

// FeedState returns the state of feed, zero if never saved.
func (s *Store) FeedState(ctx context.Context, feed string) (FeedState, error) {
	st := FeedState{Feed: feed}
	var next, att, succ sql.NullInt64
	var ids string
	err := s.r.QueryRowContext(ctx, `SELECT next_poll_at, last_attempt_at, last_success_at, max_torrent_id, last_ids, last_status, failures FROM feed_state WHERE feed = ?`, feed).
		Scan(&next, &att, &succ, &st.MaxTorrentID, &ids, &st.LastStatus, &st.Failures)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, fmt.Errorf("feed state: %w", err)
	}
	st.NextPollAt, st.LastAttemptAt, st.LastSuccessAt = fromUnixNano(next), fromUnixNano(att), fromUnixNano(succ)
	if err := json.Unmarshal([]byte(ids), &st.LastIDs); err != nil {
		return st, fmt.Errorf("feed state ids: %w", err)
	}
	return st, nil
}

// SaveFeedState writes the state of one feed.
func (s *Store) SaveFeedState(ctx context.Context, st FeedState) error {
	ids, err := json.Marshal(st.LastIDs)
	if err != nil {
		return err
	}
	if st.LastIDs == nil {
		ids = []byte("[]")
	}
	_, err = s.w.ExecContext(ctx, `INSERT INTO feed_state (feed, next_poll_at, last_attempt_at, last_success_at, max_torrent_id, last_ids, last_status, failures)
 VALUES (?,?,?,?,?,?,?,?) ON CONFLICT(feed) DO UPDATE SET next_poll_at = excluded.next_poll_at,
 last_attempt_at = excluded.last_attempt_at, last_success_at = excluded.last_success_at,
 max_torrent_id = excluded.max_torrent_id, last_ids = excluded.last_ids, last_status = excluded.last_status,
 failures = excluded.failures`,
		st.Feed, unixNano(st.NextPollAt), unixNano(st.LastAttemptAt), unixNano(st.LastSuccessAt), st.MaxTorrentID, string(ids), st.LastStatus, st.Failures)
	if err != nil {
		return fmt.Errorf("save feed state: %w", err)
	}
	return nil
}

// LoadGate implements ratelimit.StateStore.
func (s *Store) LoadGate(ctx context.Context) (ratelimit.GateState, error) {
	var g ratelimit.GateState
	var last, blocked sql.NullInt64
	var auth int
	err := s.r.QueryRowContext(ctx, `SELECT last_request_at, blocked_until, failures, reason, auth_failed, auth_key_fingerprint FROM gate_state WHERE id = 1`).
		Scan(&last, &blocked, &g.Failures, &g.Reason, &auth, &g.AuthKeyFingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		return g, nil
	}
	if err != nil {
		return g, fmt.Errorf("load gate: %w", err)
	}
	g.LastRequestAt, g.BlockedUntil, g.AuthFailed = fromUnixNano(last), fromUnixNano(blocked), auth != 0
	return g, nil
}

// SaveGate implements ratelimit.StateStore.
func (s *Store) SaveGate(ctx context.Context, g ratelimit.GateState) error {
	auth := 0
	if g.AuthFailed {
		auth = 1
	}
	_, err := s.w.ExecContext(ctx, `INSERT INTO gate_state (id, last_request_at, blocked_until, failures, reason, auth_failed, auth_key_fingerprint)
 VALUES (1,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET last_request_at = excluded.last_request_at,
 blocked_until = excluded.blocked_until, failures = excluded.failures, reason = excluded.reason,
 auth_failed = excluded.auth_failed, auth_key_fingerprint = excluded.auth_key_fingerprint`,
		unixNano(g.LastRequestAt), unixNano(g.BlockedUntil), g.Failures, g.Reason, auth, g.AuthKeyFingerprint)
	if err != nil {
		return fmt.Errorf("save gate: %w", err)
	}
	return nil
}

// Gap is a possible missed window between two polls of one feed.
type Gap struct {
	Feed       string
	FromID     int64
	ToID       int64
	DetectedAt time.Time
}

// AddGap records a gap.
func (s *Store) AddGap(ctx context.Context, g Gap) error {
	_, err := s.w.ExecContext(ctx, `INSERT INTO gaps (feed, from_id, to_id, detected_at) VALUES (?,?,?,?)`, g.Feed, g.FromID, g.ToID, g.DetectedAt.Unix())
	return err
}

// Gaps lists recorded gaps, newest first.
func (s *Store) Gaps(ctx context.Context) ([]Gap, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT feed, from_id, to_id, detected_at FROM gaps ORDER BY detected_at DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Gap
	for rows.Next() {
		var g Gap
		var at int64
		if err := rows.Scan(&g.Feed, &g.FromID, &g.ToID, &at); err != nil {
			return nil, err
		}
		g.DetectedAt = time.Unix(at, 0).UTC()
		out = append(out, g)
	}
	return out, rows.Err()
}

// ImportRun is the checkpoint of one import file.
type ImportRun struct {
	SHA256     string
	Path       string
	LastLine   int
	New        int
	Duplicate  int
	Rejected   int
	StartedAt  time.Time
	FinishedAt time.Time
}

// ImportRun returns the checkpoint for a file hash, zero if none.
func (s *Store) ImportRun(ctx context.Context, sha string) (ImportRun, error) {
	r := ImportRun{SHA256: sha}
	var started, finished sql.NullInt64
	err := s.r.QueryRowContext(ctx, `SELECT path, last_line, new, duplicate, rejected, started_at, finished_at FROM import_runs WHERE sha256 = ?`, sha).
		Scan(&r.Path, &r.LastLine, &r.New, &r.Duplicate, &r.Rejected, &started, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	r.StartedAt, r.FinishedAt = fromUnix(started), fromUnix(finished)
	return r, err
}

// SaveImportRun writes an import checkpoint.
func (s *Store) SaveImportRun(ctx context.Context, r ImportRun) error {
	return saveImportRun(ctx, s.w, r)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func saveImportRun(ctx context.Context, db execer, r ImportRun) error {
	_, err := db.ExecContext(ctx, `INSERT INTO import_runs (sha256, path, last_line, new, duplicate, rejected, started_at, finished_at)
 VALUES (?,?,?,?,?,?,?,?) ON CONFLICT(sha256) DO UPDATE SET path = excluded.path, last_line = excluded.last_line,
 new = excluded.new, duplicate = excluded.duplicate, rejected = excluded.rejected,
 started_at = excluded.started_at, finished_at = excluded.finished_at`,
		r.SHA256, r.Path, r.LastLine, r.New, r.Duplicate, r.Rejected, unix(r.StartedAt), unix(r.FinishedAt))
	return err
}

// Series is one Sonarr series in the catalogue.
type Series struct {
	TVDBID     int64
	Title      string
	SeriesType string   // "standard", "daily" or "anime"
	TitlesFold []string // every folded title and alternate title, space-padded
}

// Catalogue returns the stored catalogue and when it was refreshed.
func (s *Store) Catalogue(ctx context.Context) ([]Series, time.Time, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT tvdb_id, title, series_type, titles_fold, refreshed_at FROM catalogue ORDER BY tvdb_id`)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer func() { _ = rows.Close() }()
	var out []Series
	var at int64
	for rows.Next() {
		var se Series
		var titles string
		if err := rows.Scan(&se.TVDBID, &se.Title, &se.SeriesType, &titles, &at); err != nil {
			return nil, time.Time{}, err
		}
		if err := json.Unmarshal([]byte(titles), &se.TitlesFold); err != nil {
			return nil, time.Time{}, err
		}
		out = append(out, se)
	}
	if at == 0 {
		return out, time.Time{}, rows.Err()
	}
	return out, time.Unix(at, 0).UTC(), rows.Err()
}

// ReplaceCatalogueAndTVDB swaps the whole catalogue and recomputes the catalogue-sourced TVDB id of
// every release in one transaction, so a failure leaves both the old catalogue and the old ids.
func (s *Store) ReplaceCatalogueAndTVDB(ctx context.Context, series []Series, at time.Time, matches map[int64]int64) error {
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := replaceCatalogueTx(ctx, tx, series, at); err != nil {
		return err
	}
	if err := setCatalogueTVDBTx(ctx, tx, matches); err != nil {
		return err
	}
	return tx.Commit()
}

// ReplaceCatalogue swaps the whole catalogue in one transaction.
func (s *Store) ReplaceCatalogue(ctx context.Context, series []Series, at time.Time) error {
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := replaceCatalogueTx(ctx, tx, series, at); err != nil {
		return err
	}
	return tx.Commit()
}

func replaceCatalogueTx(ctx context.Context, tx *sql.Tx, series []Series, at time.Time) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM catalogue`); err != nil {
		return err
	}
	for _, se := range series {
		t, err := json.Marshal(se.TitlesFold)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO catalogue (tvdb_id, title, series_type, titles_fold, refreshed_at) VALUES (?,?,?,?,?)`,
			se.TVDBID, se.Title, se.SeriesType, string(t), at.Unix()); err != nil {
			return err
		}
	}
	return nil
}

// Gate and feed schedule times are stored in nanoseconds: the request gap and completion-based
// deadlines are enforced across restarts, so whole seconds would shorten them by up to a second.
func unixNano(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UnixNano()
}

func fromUnixNano(n sql.NullInt64) time.Time {
	if !n.Valid {
		return time.Time{}
	}
	return time.Unix(0, n.Int64).UTC()
}
