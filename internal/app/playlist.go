package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/library"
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
	// NoResume ignores saved positions throughout the playlist.
	// From and StartOver apply only to the first item.
	NoResume bool
	// Manual leaves going on to the next item to the caller, as a UI that
	// announces it first does.
	Manual bool
	// SubtitleLanguages and AudioLanguages order the choices for files without
	// a saved one. Without SubtitleLanguages, Deps.PreferredLanguages apply.
	SubtitleLanguages, AudioLanguages []string
	// NoSubtitles starts files without a saved choice with subtitles off.
	NoSubtitles bool
	// Initial is applied before opening the first item. Nil uses the
	// player's defaults, distinct from an explicit volume of zero.
	Initial *PlaybackSettings
}

type PlaybackSettings struct {
	Volume, Speed float64
	Muted         bool
	// Engines without shaders ignore the preferred tier.
	Upscale playback.Upscale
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

// ResumePosition returns the playback start for this file. Finishing an
// episode, even in another version, invalidates earlier progress. Progress
// made later belongs to a new viewing and resumes.
func (a *App) ResumePosition(p *domain.PlaybackProgress, w domain.EpisodeWatch) time.Duration {
	if w.Watched && (p == nil || w.WatchedAt != nil && !p.UpdatedAt.After(*w.WatchedAt)) {
		return 0
	}
	return watch.ResumePosition(p, a.d.Policy)
}

func (a *App) item(v domain.AssetView, w domain.EpisodeWatch, noResume bool) playback.Item {
	i := playback.Item{Path: v.Path, Title: filepath.Base(v.Path)}
	if !noResume {
		i.Start = a.ResumePosition(v.Progress, w)
	}
	if v.Asset.ID != 0 {
		i.Key = strconv.FormatInt(int64(v.Asset.ID), 10)
	}
	return i
}

// PlayTarget identifies the episode and version a series request will open.
// Start is the position before any explicit request to start over.
type PlayTarget struct {
	Episode *domain.Episode
	Asset   *domain.AssetView
	Start   time.Duration
}

// SeriesTarget prefers the catalog's next episode when playable. Otherwise
// use the most recently resumed version, then the next unwatched episode
// after the missing one, then the first playable episode.
func (a *App) SeriesTarget(eps []domain.EpisodeView, next domain.EpisodeID) PlayTarget {
	var first, after, resume PlayTarget
	passed := false
	for i := range eps {
		ep := &eps[i]
		target := ep.Episode.ID == next
		if !target && ep.Episode.Kind.Extra() {
			continue
		}
		passed = passed || target
		for j := range ep.Assets {
			asset := &ep.Assets[j]
			if asset.Path == "" {
				continue
			}
			pick := PlayTarget{&ep.Episode, asset, a.ResumePosition(asset.Progress, ep.Watch)}
			if target {
				return pick
			}
			if first.Asset == nil {
				first = pick
			}
			if passed && after.Asset == nil && !ep.Watch.Watched {
				after = pick
			}
			// The resumable version can differ from the default release.
			if pick.Start > 0 && (resume.Asset == nil || asset.Progress.UpdatedAt.After(resume.Asset.Progress.UpdatedAt)) {
				resume = pick
			}
		}
	}
	if resume.Asset != nil {
		return resume
	}
	if after.Asset != nil {
		return after
	}
	return first
}

// same reports whether the file at path still is the asset the catalog knows.
func same(ctx context.Context, v domain.AssetView, path string) bool {
	st, err := os.Stat(path)
	if err != nil {
		return true // opening it will report the problem
	}
	for _, src := range v.Sources {
		if src.Size == st.Size() && src.ModTime.Equal(st.ModTime()) && strings.HasSuffix(filepath.ToSlash(path), "/"+src.RelPath) {
			return true
		}
	}
	if st.Size() != v.Asset.Fingerprint.Size {
		return false
	}
	hash, err := library.Fingerprint(ctx, path, st.Size())
	return err == nil && hash == v.Asset.Fingerprint.Hash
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
		if v.Asset.ID != 0 && !same(ctx, v, path) {
			// Another file took this place since the last scan. Playing it must
			// not touch the progress of the one that was here.
			v = domain.AssetView{}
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
		return []playback.Item{a.item(v, domain.EpisodeWatch{}, r.NoResume)}, nil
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
	if bySeries {
		target := a.SeriesTarget(eps, r.EpisodeID)
		if target.Episode == nil {
			return nil, domain.E(domain.CodeUnavailable, "playable episode", nil)
		}
		r.EpisodeID, r.AssetID = target.Episode.ID, target.Asset.Asset.ID
	}
	var list []playback.Item
	index := -1
	for _, ep := range eps {
		target := ep.Episode.ID == r.EpisodeID
		if !target && ep.Episode.Kind.Extra() {
			continue
		}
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
			if target {
				index = len(list)
			}
			list = append(list, a.item(asset, ep.Watch, r.NoResume))
			break
		}
	}
	// An explicit episode must never silently redirect to another file.
	if index < 0 {
		return nil, domain.E(domain.CodeUnavailable, "playable episode", nil)
	}
	seen := map[domain.AssetID]bool{}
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
