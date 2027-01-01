package sqlite

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"utsuri/internal/domain"
)

const assetCols = `a.id,a.size,a.hash,a.original_name,a.release_json,a.info_json,a.match,a.confidence,a.created_at,
p.position,p.duration,p.coverage_json,p.completed,p.updated_at,
(SELECT json_group_array(json_object('ID',x.id,'RootID',x.root_id,'RelPath',x.rel_path,'Size',x.size,
 'Mod',x.mod_time,'Online',x.available AND r.online,'Seen',x.last_seen,'Root',r.path) ORDER BY x.id)
 FROM sources x JOIN library_roots r ON r.id=x.root_id WHERE x.asset_id=a.id)`
const assetFrom = " FROM assets a LEFT JOIN progress p ON p.asset_id=a.id "

func readAsset(r row) (domain.AssetView, error) { return scanAsset(r) }

func scanAsset(r row, prefix ...any) (domain.AssetView, error) {
	var v domain.AssetView
	a := &v.Asset
	var release, info, sources string
	var created int64
	var pos, dur, updated *int64
	var coverage *string
	var completed *bool
	err := r.Scan(append(prefix, &a.ID, &a.Fingerprint.Size, &a.Fingerprint.Hash, &a.OriginalName, &release, &info, &a.Match, &a.Confidence, &created, &pos, &dur, &coverage, &completed, &updated, &sources)...)
	if err != nil {
		return v, err
	}
	a.CreatedAt = instant(created)
	if err = json.Unmarshal([]byte(release), &a.Release); err != nil {
		return v, err
	}
	if err = json.Unmarshal([]byte(info), &a.Info); err != nil {
		return v, err
	}
	if updated != nil {
		v.Progress, err = readProgress(a.ID, *pos, *dur, *coverage, *completed, *updated)
		if err != nil {
			return v, err
		}
	}
	var locations []struct {
		domain.MediaSource
		Mod, Seen int64
		Online    int
		Root      string
	}
	if err = json.Unmarshal([]byte(sources), &locations); err != nil {
		return v, err
	}
	for _, loc := range locations {
		src := loc.MediaSource
		src.AssetID = a.ID
		src.ModTime = time.Unix(0, loc.Mod).UTC()
		src.LastSeen = instant(loc.Seen)
		src.Available = loc.Online != 0
		v.Sources = append(v.Sources, src)
		if src.Available && v.Path == "" {
			v.Path = filepath.Join(loc.Root, filepath.FromSlash(src.RelPath))
		}
	}
	return v, nil
}

func (s *Store) AssetByID(ctx context.Context, id domain.AssetID) (domain.AssetView, error) {
	v, err := readAsset(s.db.QueryRowContext(ctx, "SELECT "+assetCols+assetFrom+"WHERE a.id=?", id))
	return v, fail(err)
}

func (s *Store) AssetByPath(ctx context.Context, path string) (domain.AssetView, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return domain.AssetView{}, fail(err)
	}
	v, err := readAsset(s.db.QueryRowContext(ctx, "SELECT "+assetCols+assetFrom+`JOIN sources x ON x.asset_id=a.id JOIN library_roots r ON r.id=x.root_id WHERE rtrim(replace(r.path,?,'/'),'/')||'/'||x.rel_path=? ORDER BY x.available DESC,x.id LIMIT 1`, string(filepath.Separator), filepath.ToSlash(abs)))
	return v, fail(err)
}

func (s *Store) Pending(ctx context.Context) ([]domain.AssetView, error) {
	return collect(ctx, s.db, readAsset, "SELECT "+assetCols+assetFrom+"WHERE a.match='pending' ORDER BY a.id")
}

func resolution(a domain.MediaAsset) int {
	if a.Info.Height > 0 {
		return a.Info.Height
	}
	res := strings.ToLower(a.Release.Resolution)
	if _, height, ok := strings.Cut(res, "x"); ok {
		res = height
	}
	h, _ := strconv.Atoi(strings.TrimRight(res, "pi"))
	return h
}

func recent(a domain.AssetView) time.Time {
	if a.Progress != nil {
		return a.Progress.UpdatedAt
	}
	return time.Time{}
}

func compareAssets(a, b domain.AssetView) int {
	if (a.Path == "") != (b.Path == "") {
		if a.Path != "" {
			return -1
		}
		return 1
	}
	return cmp.Or(recent(b).Compare(recent(a)), cmp.Compare(resolution(b.Asset), resolution(a.Asset)), cmp.Compare(b.Asset.Release.Version, a.Asset.Release.Version), cmp.Compare(a.Asset.ID, b.Asset.ID))
}

const episodeOrder = ` ORDER BY t.number NULLS LAST,e.kind IN ('ncop','nced','other'),e.kind!='regular',e.number NULLS LAST,e.id`
const episodeFrom = ` FROM episodes e LEFT JOIN seasons t ON e.season_id=t.id LEFT JOIN episode_watch w ON w.episode_id=e.id
 LEFT JOIN sync_projection b ON b.episode_id=e.id AND b.owner=? `
const watchTimeSQL = "CASE WHEN b.watched IS NULL THEN w.watched_at WHEN b.watched THEN b.at END"

func readView(r row) (domain.EpisodeView, error) {
	var v domain.EpisodeView
	e, w := &v.Episode, &v.Watch
	var number *int
	var title *string
	var watched, updated *int64
	err := r.Scan(append(episodeFields(e), &number, &title, &w.Watched, &w.Count, &w.Origin, &watched, &updated)...)
	if err != nil {
		return v, err
	}
	if e.SeasonID != nil {
		v.Season = &domain.Season{ID: *e.SeasonID, SeriesID: e.SeriesID, Number: number, Title: *title}
	}
	w.EpisodeID = e.ID
	w.WatchedAt = optional(watched)
	if updated != nil {
		w.UpdatedAt = instant(*updated)
	}
	return v, nil
}

func episodeRows(ctx context.Context, tx *sql.Tx, owner int64, where string, args ...any) ([]domain.EpisodeView, error) {
	return collect(ctx, tx, readView, "SELECT "+episodeCols+`,t.number,t.title,coalesce(b.watched,w.watched,0),coalesce(w.count,0),coalesce(w.origin,''),`+watchTimeSQL+`,coalesce(b.at,w.updated_at)`+episodeFrom+where+episodeOrder, append([]any{owner}, args...)...)
}

func views(ctx context.Context, tx *sql.Tx, owner int64, where string, args ...any) ([]domain.EpisodeView, error) {
	eps, err := episodeRows(ctx, tx, owner, where, args...)
	if err != nil || len(eps) == 0 {
		return eps, err
	}
	index := map[domain.EpisodeID]*domain.EpisodeView{}
	for i := range eps {
		index[eps[i].Episode.ID] = &eps[i]
	}
	rows, err := tx.QueryContext(ctx, "SELECT l.episode_id,"+assetCols+assetFrom+"JOIN episode_assets l ON l.asset_id=a.id JOIN episodes e ON e.id=l.episode_id "+where, args...)
	if err != nil {
		return nil, fail(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id domain.EpisodeID
		a, err := scanAsset(rows, &id)
		if err != nil {
			return nil, fail(err)
		}
		v := index[id]
		v.Assets = append(v.Assets, a)
	}
	for i := range eps {
		slices.SortFunc(eps[i].Assets, compareAssets)
	}
	return eps, fail(rows.Err())
}

func (s *Store) Episodes(ctx context.Context, id domain.SeriesID) ([]domain.EpisodeView, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fail(err)
	}
	defer tx.Rollback()
	return views(ctx, tx, s.owner.Load(), "WHERE e.series_id=?", id)
}

func (s *Store) EpisodeByID(ctx context.Context, id domain.EpisodeID) (domain.EpisodeView, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.EpisodeView{}, fail(err)
	}
	defer tx.Rollback()
	list, err := views(ctx, tx, s.owner.Load(), "WHERE e.id=?", id)
	if err != nil {
		return domain.EpisodeView{}, err
	}
	if len(list) == 0 {
		return domain.EpisodeView{}, fail(sql.ErrNoRows)
	}
	return list[0], nil
}
