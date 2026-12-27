package app

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
)

// DanmakuSource tells where comments came from.
type DanmakuSource string

const (
	DanmakuNone   DanmakuSource = ""
	DanmakuFile   DanmakuSource = "file"
	DanmakuOnline DanmakuSource = "online"
)

// Danmaku is what one video has to show. Without a source, Candidates lists
// what the service guessed; the user picks one with LinkDanmaku.
type Danmaku struct {
	Source     DanmakuSource
	Path       string             // DanmakuFile only
	Link       domain.DanmakuLink // DanmakuOnline only
	FetchedAt  time.Time          // DanmakuOnline only; old when the service was unreachable
	Total      int                // before filtering
	Comments   []danmaku.Comment  // sorted by time
	Candidates []danmaku.Episode
}

type DanmakuOptions struct {
	Filter  danmaku.Filter
	Refresh bool // ask the service again instead of reusing recent answers
}

// Danmaku finds the comments of a video: a link made by hand, then a file next
// to the video, then an automatic link, then the service. Without
// Deps.Danmaku nothing leaves this computer.
func (a *App) Danmaku(ctx context.Context, path string, o DanmakuOptions) (Danmaku, error) {
	v, err := a.video(ctx, path)
	if err != nil {
		return Danmaku{}, err
	}
	var link domain.DanmakuLink
	if v.Asset.ID != 0 {
		if link, err = a.DanmakuLink(ctx, v.Asset.ID); err != nil {
			return Danmaku{}, err
		}
	}
	client := a.d.Danmaku
	if link.Origin != domain.OriginManual || client == nil {
		file, err := danmaku.Sidecar(v.Path)
		if err != nil {
			return Danmaku{}, err
		}
		if file != "" {
			list, err := danmaku.Load(file)
			if err == nil {
				return Danmaku{Source: DanmakuFile, Path: file, Total: len(list), Comments: o.Filter.Apply(list)}, nil
			}
			// Other tools store other XML under the same name.
			a.d.Logger.Warn("danmaku file", "error", err)
		}
	}
	if client == nil {
		return Danmaku{}, nil
	}
	if link.EpisodeID == 0 {
		list, exact, err := client.Match(ctx, danmaku.File{Path: v.Path, Duration: v.Asset.Info.Duration}, o.Refresh)
		if err != nil {
			return Danmaku{}, err
		}
		if !exact {
			return Danmaku{Candidates: list}, nil
		}
		link = linkTo(v.Asset.ID, list[0], domain.OriginAuto)
		if v.Asset.ID != 0 {
			if err := a.SaveDanmakuLink(ctx, link); err != nil {
				return Danmaku{}, err
			}
		}
	}
	list, at, err := client.Comments(ctx, link.EpisodeID, o.Refresh)
	if err != nil {
		return Danmaku{}, err
	}
	list = danmaku.Shift(list, link.Shift)
	return Danmaku{Source: DanmakuOnline, Link: link, FetchedAt: at, Total: len(list), Comments: o.Filter.Apply(list)}, nil
}

func linkTo(id domain.AssetID, e danmaku.Episode, origin domain.Origin) domain.DanmakuLink {
	return domain.DanmakuLink{AssetID: id, EpisodeID: e.ID, Title: strings.TrimSpace(e.Anime + " " + e.Title), Shift: e.Shift, Origin: origin}
}

// video resolves a path to its asset, or to a bare path outside the library.
func (a *App) video(ctx context.Context, path string) (domain.AssetView, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return domain.AssetView{}, domain.E(domain.CodeInvalidArgument, "path", err)
	}
	v, err := a.AssetByPath(ctx, path)
	if domain.CodeOf(err) == domain.CodeNotFound || err == nil && !same(ctx, v, path) {
		v, err = domain.AssetView{}, nil
	}
	v.Path = path
	return v, err
}

// SearchDanmaku looks for episodes by title. number is optional.
func (a *App) SearchDanmaku(ctx context.Context, title, number string) ([]danmaku.Episode, error) {
	if a.d.Danmaku == nil {
		return nil, domain.E(domain.CodeUnsupported, "danmaku service not configured", nil)
	}
	return a.d.Danmaku.Search(ctx, title, number)
}

// LinkDanmaku records the user's choice for a video of the library.
func (a *App) LinkDanmaku(ctx context.Context, path string, e danmaku.Episode) error {
	v, err := a.video(ctx, path)
	if err != nil {
		return err
	}
	if e.ID <= 0 {
		return domain.E(domain.CodeInvalidArgument, "danmaku episode", nil)
	}
	if v.Asset.ID == 0 {
		return domain.E(domain.CodeNotFound, "library video", nil)
	}
	return a.SaveDanmakuLink(ctx, linkTo(v.Asset.ID, e, domain.OriginManual))
}

// UnlinkDanmaku forgets the choice, so that the video is matched again.
func (a *App) UnlinkDanmaku(ctx context.Context, path string) error {
	v, err := a.video(ctx, path)
	if err != nil {
		return err
	}
	if v.Asset.ID == 0 {
		return domain.E(domain.CodeNotFound, "library video", nil)
	}
	return a.DeleteDanmakuLink(ctx, v.Asset.ID)
}
