package app

import (
	"context"
	"path/filepath"
	"strconv"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/playback"
	"utsuri/internal/watch"
)

type PlayRequest struct {
	Path              string
	EpisodeID         domain.EpisodeID
	AssetID           domain.AssetID // optional version of EpisodeID
	SeriesID          domain.SeriesID
	Continue          bool
	From              time.Duration
	StartOver, NoNext bool
	Subtitle          string
}

func (r PlayRequest) Validate() error {
	n := 0
	for _, ok := range []bool{r.Path != "", r.EpisodeID != 0, r.SeriesID != 0, r.Continue} {
		if ok {
			n++
		}
	}
	if n != 1 || r.EpisodeID < 0 || r.SeriesID < 0 || r.AssetID < 0 || r.AssetID != 0 && r.EpisodeID == 0 || r.From < 0 || r.From != 0 && r.StartOver {
		return domain.E(domain.CodeInvalidArgument, "play request", nil)
	}
	return nil
}

func assetID(i playback.Item) (domain.AssetID, bool) {
	id, err := strconv.ParseInt(i.Key, 10, 64)
	return domain.AssetID(id), err == nil && id > 0
}

// item starts at the saved position unless the episode was finished after that
// position was saved, possibly in another version. Progress made later belongs
// to a new viewing and resumes.
func (a *App) item(v domain.AssetView, w domain.EpisodeWatch) playback.Item {
	i := playback.Item{Path: v.Path, Title: filepath.Base(v.Path)}
	if v.Asset.ID != 0 {
		i.Key = strconv.FormatInt(int64(v.Asset.ID), 10)
	}
	stale := w.Watched && (v.Progress == nil || w.WatchedAt != nil && !v.Progress.UpdatedAt.After(*w.WatchedAt))
	if !stale {
		i.Start = watch.ResumePosition(v.Progress, a.d.Policy)
	}
	return i
}

func (a *App) playlist(ctx context.Context, r PlayRequest) ([]playback.Item, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	bySeries := r.SeriesID != 0
	var v domain.AssetView
	var err error
	switch {
	case r.Path != "":
		path, e := filepath.Abs(r.Path)
		if e != nil {
			return nil, domain.E(domain.CodeInvalidArgument, "path", e)
		}
		v, err = a.AssetByPath(ctx, path)
		if domain.CodeOf(err) == domain.CodeNotFound {
			v = domain.AssetView{}
			err = nil
		}
		if err != nil {
			return nil, err
		}
		v.Path = path
		if v.Asset.ID != 0 {
			eps, e := a.d.Store.EpisodesOfAsset(ctx, v.Asset.ID)
			if e != nil {
				return nil, e
			}
			if len(eps) > 0 {
				r.EpisodeID = eps[0].ID
			}
		}
	case r.Continue:
		items, e := a.Continue(ctx, 1)
		if e != nil {
			return nil, e
		}
		if len(items) == 0 {
			return nil, domain.E(domain.CodeNotFound, "continue", nil)
		}
		v = items[0].Asset
		if items[0].Episode != nil {
			r.EpisodeID = items[0].Episode.ID
		}
	}
	if r.SeriesID == 0 && r.EpisodeID == 0 {
		if v.Path == "" {
			return nil, domain.E(domain.CodeUnavailable, "source", nil)
		}
		return []playback.Item{a.item(v, domain.EpisodeWatch{})}, nil
	}
	if r.EpisodeID != 0 {
		ep, e := a.EpisodeByID(ctx, r.EpisodeID)
		if e != nil {
			return nil, e
		}
		r.SeriesID = ep.Episode.SeriesID
	} else {
		card, e := a.SeriesByID(ctx, r.SeriesID)
		if e != nil {
			return nil, e
		}
		if card.Next != nil {
			r.EpisodeID = card.Next.ID
		}
	}
	eps, err := a.Episodes(ctx, r.SeriesID)
	if err != nil {
		return nil, err
	}
	if v.Asset.ID != 0 {
		r.AssetID = v.Asset.ID
	}
	var list []playback.Item
	resume, index := -1, -1
	var latest time.Time
	var resumable playback.Item
	seen := map[domain.AssetID]bool{}
	for _, ep := range eps {
		target := ep.Episode.ID == r.EpisodeID
		if !target && ep.Episode.Kind.Extra() {
			continue
		}
		chosen := false
		for _, asset := range ep.Assets {
			if target && r.AssetID != 0 && r.AssetID != asset.Asset.ID {
				continue
			}
			if target && v.Path != "" {
				asset.Path = v.Path
			}
			if asset.Path == "" {
				continue
			}
			item := a.item(asset, ep.Watch)
			if !chosen {
				if target {
					index = len(list)
				}
				list = append(list, item)
				chosen = true
			}
			// The resumable version can differ from the default release.
			if bySeries && item.Start > 0 && (resume < 0 || asset.Progress.UpdatedAt.After(latest)) {
				resume, latest, resumable = len(list)-1, asset.Progress.UpdatedAt, item
			}
		}
	}
	if index < 0 {
		// An explicit episode must never silently redirect to another file.
		if !bySeries || len(list) == 0 {
			return nil, domain.E(domain.CodeUnavailable, "playable episode", nil)
		}
		index = 0
		if resume >= 0 {
			index = resume
			list[index] = resumable
		}
	}
	out := list[:0]
	for _, item := range list[index:] {
		id, _ := assetID(item)
		if !seen[id] {
			seen[id] = true
			out = append(out, item)
		}
		if r.NoNext {
			break
		}
	}
	return out, nil
}
