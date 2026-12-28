package app

import (
	"context"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
	"utsuri/internal/numbering"
)

// DanmakuEpisode is a comment library on the danmaku service.
type DanmakuEpisode = danmaku.Episode

var (
	// ErrDanmakuUnauthorized reports that the service rejected the app credentials.
	ErrDanmakuUnauthorized = danmaku.ErrUnauthorized
	// ErrDanmakuLimited reports that the service rate-limited the app.
	ErrDanmakuLimited = danmaku.ErrLimited
)

const dandanplayProvider = "dandanplay"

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
	Offline bool // stay local: make no request and do not let a manual link hide a sidecar
}

// DanmakuAvailable reports whether the online danmaku service is configured.
func (a *App) DanmakuAvailable() bool { return a.d.Danmaku != nil }

// Danmaku finds the comments of a video: a link made by hand, then a file next
// to the video, then an automatic link, then the service. Without
// Deps.Danmaku, or with Offline set, nothing leaves this computer.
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
	if o.Offline {
		client = nil
	}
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
		var chosen danmaku.Episode
		switch {
		case exact:
			chosen = list[0]
		case v.Asset.ID != 0:
			var ok bool
			chosen, ok, err = a.followDanmaku(ctx, v.Asset.ID, client)
			if err != nil {
				return Danmaku{}, err
			}
			if !ok {
				return Danmaku{Candidates: list}, nil
			}
		default:
			return Danmaku{Candidates: list}, nil
		}
		link = linkTo(v.Asset.ID, chosen, domain.OriginAuto)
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
	if err := a.SaveDanmakuLink(ctx, linkTo(v.Asset.ID, e, domain.OriginManual)); err != nil {
		return err
	}
	// Remember the exact work title on the episode so later episodes of the same
	// series can follow without guessing where the work title ends.
	if anime := strings.TrimSpace(e.Anime); anime != "" {
		eps, err := a.episodesOfAsset(ctx, v.Asset.ID)
		if err != nil {
			return err
		}
		for _, ep := range eps {
			if err := a.SetExternalID(ctx, domain.ExternalID{
				Entity:   domain.EntityEpisode,
				EntityID: int64(ep.ID),
				Provider: dandanplayProvider,
				Value:    anime,
			}); err != nil {
				return err
			}
		}
	}
	return nil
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

func (a *App) episodesOfAsset(ctx context.Context, id domain.AssetID) ([]domain.Episode, error) {
	if a.d.Store != nil {
		return a.d.Store.EpisodesOfAsset(ctx, id)
	}
	cards, err := a.Series(ctx, domain.SeriesQuery{})
	if err != nil {
		return nil, err
	}
	var out []domain.Episode
	for _, c := range cards {
		eps, err := a.Episodes(ctx, c.Series.ID)
		if err != nil {
			return nil, err
		}
		for _, ep := range eps {
			if slices.ContainsFunc(ep.Assets, func(av domain.AssetView) bool { return av.Asset.ID == id }) {
				out = append(out, ep.Episode)
			}
		}
	}
	return out, nil
}

// followDanmaku looks up an unlinked regular episode using the work chosen by
// hand for another episode of the same season, only when the work title matches
// exactly and exactly one episode there has the same number. The service has a
// work for each season, as Bangumi has, whatever way the files are numbered.
func (a *App) followDanmaku(ctx context.Context, assetID domain.AssetID, client *danmaku.Client) (danmaku.Episode, bool, error) {
	owned, err := a.episodesOfAsset(ctx, assetID)
	if err != nil || len(owned) != 1 {
		return danmaku.Episode{}, false, err
	}
	ep := owned[0]
	if ep.Kind != domain.EpisodeRegular {
		return danmaku.Episode{}, false, nil
	}
	eps, err := a.Episodes(ctx, ep.SeriesID)
	if err != nil {
		return danmaku.Episode{}, false, err
	}
	var target domain.EpisodeView
	foundTarget := false
	multiSeason := false
	for _, e := range eps {
		if e.Episode.ID == ep.ID {
			target = e
			foundTarget = true
		}
		if e.Season != nil && e.Season.Number != nil && *e.Season.Number > 1 {
			multiSeason = true
		}
	}
	if !foundTarget {
		return danmaku.Episode{}, false, nil
	}
	known, err := a.Metadata(ctx, ep.SeriesID)
	if err != nil {
		return danmaku.Episode{}, false, err
	}
	places := numbering.New(known, eps)
	var wanted []float64
	if p, ok := places.FindEpisode(target); ok && !p.Doubt {
		wanted = p.Numbers()
	} else if n, ok := episodeNumber(ep); ok && n > 0 {
		wanted = []float64{n}
	}
	if len(wanted) == 0 {
		return danmaku.Episode{}, false, nil
	}
	work, err := a.linkedDanmakuWork(ctx, target, eps, places, multiSeason)
	if err != nil || work == "" {
		return danmaku.Episode{}, false, err
	}
	for _, number := range wanted {
		results, err := client.Search(ctx, work, formatEpisodeNumber(number))
		if err != nil {
			if ctx.Err() != nil {
				return danmaku.Episode{}, false, err
			}
			a.d.Logger.Warn("follow danmaku search", "error", err)
			return danmaku.Episode{}, false, nil
		}
		var matched []danmaku.Episode
		for _, r := range results {
			if r.Anime != work {
				continue
			}
			n, ok := parseDanmakuEpisodeNumber(r.Title)
			if !ok || n != number {
				continue
			}
			if !slices.ContainsFunc(matched, func(e danmaku.Episode) bool { return e.ID == r.ID }) {
				matched = append(matched, r)
			}
		}
		if len(matched) > 0 {
			return matched[0], len(matched) == 1, nil
		}
	}
	return danmaku.Episode{}, false, nil
}

func (a *App) linkedDanmakuWork(ctx context.Context, target domain.EpisodeView, eps []domain.EpisodeView, places numbering.Map, multiSeason bool) (string, error) {
	var work string
	for _, e := range eps {
		if !sameDanmakuWork(places, target, e, multiSeason) {
			continue
		}
		var hasManual bool
		var linkTitle string
		for _, av := range e.Assets {
			l, err := a.DanmakuLink(ctx, av.Asset.ID)
			if err != nil {
				return "", err
			}
			if l.Origin == domain.OriginManual && l.EpisodeID != 0 {
				hasManual = true
				linkTitle = l.Title
				break
			}
		}
		if !hasManual {
			continue
		}
		name, err := a.danmakuWorkTitle(ctx, e.Episode.ID, linkTitle)
		if err != nil {
			return "", err
		}
		if name == "" {
			continue
		}
		if work != "" && work != name {
			// Conflicting manual works in the same season: do not guess.
			return "", nil
		}
		work = name
	}
	return work, nil
}

func (a *App) danmakuWorkTitle(ctx context.Context, id domain.EpisodeID, fallbackLinkTitle string) (string, error) {
	ids, err := a.ExternalIDs(ctx, domain.EntityEpisode, int64(id))
	if err != nil {
		return "", err
	}
	for _, x := range ids {
		if x.Provider == dandanplayProvider && strings.TrimSpace(x.Value) != "" {
			return strings.TrimSpace(x.Value), nil
		}
	}
	return animeFromLinkTitle(fallbackLinkTitle), nil
}

// Where both episodes have a subject, that decides; a season may have several.
func sameDanmakuWork(places numbering.Map, a, b domain.EpisodeView, multiSeason bool) bool {
	p, known := places.FindEpisode(a)
	q, also := places.FindEpisode(b)
	if known && also && !p.Doubt && !q.Doubt {
		return p.Subject == q.Subject
	}
	return sameDanmakuSeason(a, b, multiSeason)
}

func sameDanmakuSeason(a, b domain.EpisodeView, multiSeason bool) bool {
	if a.Episode.SeasonID == nil && b.Episode.SeasonID == nil {
		return true
	}
	if a.Episode.SeasonID != nil && b.Episode.SeasonID != nil {
		return *a.Episode.SeasonID == *b.Episode.SeasonID
	}
	// When there are no seasons above 1, unseasoned and season 1 share numbering.
	if !multiSeason {
		isOne := func(s *domain.Season) bool { return s == nil || s.Number == nil || *s.Number == 1 }
		return isOne(a.Season) && isOne(b.Season)
	}
	return false
}

func episodeNumber(e domain.Episode) (float64, bool) {
	if e.Number != nil {
		return *e.Number, true
	}
	if e.Absolute != nil {
		return *e.Absolute, true
	}
	return 0, false
}

func formatEpisodeNumber(n float64) string {
	if n == math.Trunc(n) {
		return strconv.Itoa(int(n))
	}
	return strconv.FormatFloat(n, 'f', -1, 64)
}

var (
	reEpCJK   = regexp.MustCompile(`^第\s*(\d+(?:\.\d+)?)\s*[话話集回]`)
	reEpEN    = regexp.MustCompile(`(?i)^(?:episode|ep|e)\s*\.?\s*(\d+(?:\.\d+)?)(?:$|\s|[:：\-—.])`)
	reEpPlain = regexp.MustCompile(`^#?(\d+(?:\.\d+)?)(?:$|\s|[.、:：\-—])`)
	reTailEp  = regexp.MustCompile(`(?i)\s+(?:第\s*\d+(?:\.\d+)?\s*[话話集回]|(?:episode|ep)\s*\.?\s*\d+(?:\.\d+)?|\d+(?:\.\d+)?(?:\s|$)).*$`)
)

func parseDanmakuEpisodeNumber(title string) (float64, bool) {
	s := strings.TrimSpace(title)
	if s == "" {
		return 0, false
	}
	for _, re := range []*regexp.Regexp{reEpCJK, reEpEN, reEpPlain} {
		if m := re.FindStringSubmatch(s); len(m) == 2 {
			v, err := strconv.ParseFloat(m[1], 64)
			if err == nil && v >= 0 {
				return v, true
			}
		}
	}
	return 0, false
}

func animeFromLinkTitle(title string) string {
	s := strings.TrimSpace(title)
	if s == "" {
		return ""
	}
	if trimmed := strings.TrimSpace(reTailEp.ReplaceAllString(s, "")); trimmed != "" && trimmed != s {
		return trimmed
	}
	return ""
}
