package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/rknightion/rss2torznab/internal/model"
)

// UmbrellaEpisode is one episode of an umbrella series: a TVDB series whose episodes are separate
// programmes, numbered by year (season) and running number.
type UmbrellaEpisode struct {
	TVDBID  int64
	Season  int
	Episode int
	// SceneSeason and SceneEpisode are Sonarr's scene numbers. SceneEpisode is 0 when it has none.
	SceneSeason  int
	SceneEpisode int
	AirDate      model.Date
	Title        string
}

// Numbers returns the season and episode Sonarr knows the episode by in a release title: the scene
// numbers when it has them, because Sonarr searches by those and reads a title by them first.
func (e UmbrellaEpisode) Numbers() (season, episode int) {
	if e.SceneEpisode > 0 {
		return e.SceneSeason, e.SceneEpisode
	}
	return e.Season, e.Episode
}

// UmbrellaEpisodes returns the stored umbrella episodes, by series, season and episode.
func (s *Store) UmbrellaEpisodes(ctx context.Context) ([]UmbrellaEpisode, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT tvdb_id, season, episode, scene_season, scene_episode, air_date, title FROM umbrella_episodes ORDER BY tvdb_id, season, episode`)
	if err != nil {
		return nil, fmt.Errorf("umbrella episodes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []UmbrellaEpisode
	for rows.Next() {
		var e UmbrellaEpisode
		var air string
		if err := rows.Scan(&e.TVDBID, &e.Season, &e.Episode, &e.SceneSeason, &e.SceneEpisode, &air, &e.Title); err != nil {
			return nil, fmt.Errorf("umbrella episodes: %w", err)
		}
		if e.AirDate, err = model.ParseDate(air); err != nil {
			return nil, fmt.Errorf("umbrella episodes: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ReplaceCatalogueUmbrellaAndTVDB swaps the whole catalogue, all umbrella episodes, and the
// changed catalogue-sourced TVDB ids of stored releases in one transaction: a failure leaves the
// old catalogue, episodes and ids. Matching runs inside the write transaction over only the
// release columns it needs, returning the count of matched releases.
func (s *Store) ReplaceCatalogueUmbrellaAndTVDB(ctx context.Context, series []Series, episodes []UmbrellaEpisode, at time.Time, match func(tmdbID *int64, nameFold, country string) (int64, bool)) (int, error) {
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := replaceCatalogueTx(ctx, tx, series, at); err != nil {
		return 0, err
	}
	if err := replaceUmbrellaTx(ctx, tx, episodes); err != nil {
		return 0, err
	}
	matched, err := setCatalogueTVDBTx(ctx, tx, match)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return matched, nil
}

func replaceUmbrellaTx(ctx context.Context, tx *sql.Tx, episodes []UmbrellaEpisode) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM umbrella_episodes`); err != nil {
		return err
	}
	for _, e := range episodes {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO umbrella_episodes (tvdb_id, season, episode, scene_season, scene_episode, air_date, title) VALUES (?,?,?,?,?,?,?)`,
			e.TVDBID, e.Season, e.Episode, e.SceneSeason, e.SceneEpisode, e.AirDate.String(), e.Title); err != nil {
			return err
		}
	}
	return nil
}

// DatedBetween returns the releases passing f whose date falls in [from, to], newest first. A
// release's date is its parsed air date, or, when it has none, the UTC date it was published.
func (s *Store) DatedBetween(ctx context.Context, f Filter, from, to model.Date) ([]Hit, error) {
	w := &where{}
	f.apply(w)
	start := time.Date(from.Year, time.Month(from.Month), from.Day, 0, 0, 0, 0, time.UTC)
	end := time.Date(to.Year, time.Month(to.Month), to.Day, 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
	w.add("((air_date IS NOT NULL AND air_date BETWEEN ? AND ?) OR (air_date IS NULL AND published_at >= ? AND published_at < ?))",
		from.String(), to.String(), start.Unix(), end.Unix())
	return s.hits(ctx, w, 0)
}
