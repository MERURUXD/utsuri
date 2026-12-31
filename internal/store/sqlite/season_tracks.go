package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"utsuri/internal/domain"
)

// A combined file must belong entirely to one known season. COUNT(season_id)
// deliberately excludes NULL, unlike COUNT(*).
const assetSeason = `SELECT min(e.season_id) AS season_id FROM episode_assets l
 JOIN episodes e ON e.id=l.episode_id WHERE l.asset_id=?
 HAVING count(*)=count(e.season_id) AND min(e.season_id)=max(e.season_id)`

func (s *Store) SeasonTracks(ctx context.Context, id domain.AssetID) (domain.SeasonTracks, error) {
	var v domain.SeasonTracks
	err := s.db.QueryRowContext(ctx, `SELECT audio_lang,subtitle_lang,subtitle_off,subtitle_external
 FROM season_tracks WHERE season_id=(`+assetSeason+")", id).Scan(&v.AudioLang, &v.SubtitleLang, &v.SubtitleOff, &v.SubtitleExternal)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	return v, fail(err)
}

// Update only the chosen kind, even if a different player has just selected
// another track. Automatic restoration never calls either write method.
func (s *Store) SaveAudioChoice(ctx context.Context, id domain.AssetID, lang string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO asset_prefs(asset_id,audio_lang) VALUES(?,?)
 ON CONFLICT(asset_id) DO UPDATE SET audio_lang=excluded.audio_lang`, id, lang); err != nil {
			return err
		}
		if lang == "" {
			return nil
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO season_tracks(season_id,audio_lang)
 SELECT season_id,? FROM (`+assetSeason+`) WHERE true
 ON CONFLICT(season_id) DO UPDATE SET audio_lang=excluded.audio_lang`, lang, id)
		return err
	})
}

func (s *Store) SaveSubtitleChoice(ctx context.Context, p domain.AssetPrefs) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO asset_prefs(asset_id,subtitle_lang,subtitle_path,subtitle_off,subtitle_index) VALUES(?,?,?,?,?)
 ON CONFLICT(asset_id) DO UPDATE SET subtitle_lang=excluded.subtitle_lang,
 subtitle_path=excluded.subtitle_path,subtitle_off=excluded.subtitle_off,subtitle_index=excluded.subtitle_index`,
			p.AssetID, p.SubtitleLang, p.SubtitlePath, p.SubtitleOff, p.SubtitleIndex); err != nil {
			return err
		}
		if p.SubtitleLang == "" && !p.SubtitleOff {
			// Enabling subtitles supersedes a season mute, but the track
			// position and sidecar path are meaningful only for this file.
			_, err := tx.ExecContext(ctx, `UPDATE season_tracks SET subtitle_off=0
 WHERE subtitle_off=1 AND season_id=(`+assetSeason+")", p.AssetID)
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO season_tracks(season_id,subtitle_lang,subtitle_off,subtitle_external)
 SELECT season_id,?,?,? FROM (`+assetSeason+`) WHERE true
 ON CONFLICT(season_id) DO UPDATE SET subtitle_lang=excluded.subtitle_lang,
 subtitle_off=excluded.subtitle_off,subtitle_external=excluded.subtitle_external`,
			p.SubtitleLang, p.SubtitleOff, p.SubtitlePath != "", p.AssetID)
		return err
	})
}
