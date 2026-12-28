package app

import (
	"cmp"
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
	Unlisted   bool // the only service there is, Bilibili, is not known to have the show
}

type DanmakuOptions struct {
	Filter  danmaku.Filter
	Refresh bool // ask the service again instead of reusing recent answers
	Offline bool // stay local: make no request and do not let a manual link hide a sidecar
}

// DanmakuServices lists the online services there are, the preferred first.
func (a *App) DanmakuServices() []domain.DanmakuService {
	var out []domain.DanmakuService
	if a.d.Danmaku != nil {
		out = append(out, domain.Dandanplay)
	}
	if a.d.Bilibili != nil {
		out = append(out, domain.Bilibili)
	}
	return out
}

// DanmakuAvailable reports whether there is an online danmaku service.
func (a *App) DanmakuAvailable() bool { return len(a.DanmakuServices()) > 0 }

// Danmaku finds the comments of a video: a link made by hand, then a file next
// to the video, then an automatic link, then the services. Without a service,
// or with Offline set, nothing leaves this computer.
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
	online := !o.Offline && a.DanmakuAvailable()
	// A link to a service this build does without is kept but cannot be read.
	linked := online && link.EpisodeID != 0 && slices.Contains(a.DanmakuServices(), cmp.Or(link.Service, domain.Dandanplay))
	if !linked || link.Origin != domain.OriginManual {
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
	if !online {
		return Danmaku{}, nil
	}
	if !linked {
		m, err := a.matchDanmaku(ctx, v, o.Refresh)
		if err != nil {
			return Danmaku{}, err
		}
		if !m.sure {
			return Danmaku{Candidates: m.guesses, Unlisted: m.unlisted && a.d.Danmaku == nil}, nil
		}
		link = linkTo(v.Asset.ID, m.chosen, domain.OriginAuto)
		if v.Asset.ID != 0 {
			if err := a.SaveDanmakuLink(ctx, link); err != nil {
				return Danmaku{}, err
			}
		}
	}
	var list []danmaku.Comment
	var at time.Time
	if link.Service == domain.Bilibili {
		list, at, err = a.d.Bilibili.Comments(ctx, link.EpisodeID, o.Refresh)
	} else {
		list, at, err = a.d.Danmaku.Comments(ctx, link.EpisodeID, o.Refresh)
	}
	if err != nil {
		return Danmaku{}, err
	}
	list = danmaku.Shift(list, link.Shift)
	return Danmaku{Source: DanmakuOnline, Link: link, FetchedAt: at, Total: len(list), Comments: o.Filter.Apply(list)}, nil
}

// danmakuMatch is what a service makes of a video.
type danmakuMatch struct {
	chosen   danmaku.Episode
	sure     bool
	guesses  []danmaku.Episode // for the user to choose from
	unlisted bool
}

// matchDanmaku asks the services in turn until one is sure. One that fails
// matters only when no other has anything to offer.
func (a *App) matchDanmaku(ctx context.Context, v domain.AssetView, refresh bool) (danmakuMatch, error) {
	var out danmakuMatch
	var failed error
	try := func(m danmakuMatch, err error) bool {
		if err != nil {
			a.d.Logger.Warn("match danmaku", "error", err)
			failed = cmp.Or(failed, err)
			return false
		}
		m.guesses = append(out.guesses, m.guesses...)
		out = m
		return m.sure
	}
	if a.d.Danmaku != nil && try(a.matchDandanplay(ctx, v, refresh)) || ctx.Err() != nil {
		return out, ctx.Err()
	}
	if a.d.Bilibili != nil && try(a.matchBilibili(ctx, v, refresh)) {
		return out, nil
	}
	if len(out.guesses) == 0 && failed != nil {
		return danmakuMatch{}, failed
	}
	return out, nil
}

func (a *App) matchDandanplay(ctx context.Context, v domain.AssetView, refresh bool) (danmakuMatch, error) {
	list, exact, err := a.d.Danmaku.Match(ctx, danmaku.File{Path: v.Path, Duration: v.Asset.Info.Duration}, refresh)
	if err != nil {
		return danmakuMatch{}, err
	}
	if exact {
		return danmakuMatch{chosen: list[0], sure: true}, nil
	}
	if v.Asset.ID != 0 {
		chosen, ok, err := a.followDanmaku(ctx, v.Asset.ID, a.d.Danmaku)
		if err != nil {
			return danmakuMatch{}, err
		}
		if ok {
			return danmakuMatch{chosen: chosen, sure: true}, nil
		}
	}
	return danmakuMatch{guesses: list}, nil
}

func linkTo(id domain.AssetID, e danmaku.Episode, origin domain.Origin) domain.DanmakuLink {
	return domain.DanmakuLink{AssetID: id, Service: cmp.Or(e.Service, domain.Dandanplay), EpisodeID: e.ID, Title: strings.TrimSpace(e.Anime + " " + e.Title), Shift: e.Shift, Origin: origin}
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

// SearchDanmaku looks for episodes by title, or by the address of a show on
// Bilibili. number is optional.
func (a *App) SearchDanmaku(ctx context.Context, title, number string) ([]danmaku.Episode, error) {
	if !a.DanmakuAvailable() {
		return nil, domain.E(domain.CodeUnsupported, "danmaku service not configured", nil)
	}
	if a.d.Bilibili != nil {
		if w, ok := danmaku.ParseWork(title); ok {
			return a.searchBilibili(ctx, []danmaku.Work{w}, number)
		}
	}
	if len([]rune(strings.TrimSpace(title))) < 2 {
		return nil, domain.E(domain.CodeInvalidArgument, "danmaku: title too short", nil)
	}
	var out []danmaku.Episode
	var failed error
	if a.d.Danmaku != nil {
		out, failed = a.d.Danmaku.Search(ctx, title, number)
	}
	if a.d.Bilibili != nil && ctx.Err() == nil {
		more, err := a.searchBilibili(ctx, a.d.Bilibili.Search(title, searchedWorks), number)
		out, failed = append(out, more...), cmp.Or(failed, err)
	}
	if len(out) == 0 && failed != nil {
		return nil, failed
	}
	return out, nil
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
	// Remember the work on the episode so later episodes of the same series can
	// follow. dandanplay knows it by its exact title.
	service, work := cmp.Or(e.Service, domain.Dandanplay), strings.TrimSpace(e.Anime)
	if service == domain.Bilibili {
		if work = ""; e.Work > 0 {
			work = strconv.FormatInt(e.Work, 10)
		}
	}
	if work != "" {
		eps, err := a.episodesOfAsset(ctx, v.Asset.ID)
		if err != nil {
			return err
		}
		for _, ep := range eps {
			if err := a.SetExternalID(ctx, domain.ExternalID{
				Entity:   domain.EntityEpisode,
				EntityID: int64(ep.ID),
				Provider: string(service),
				Value:    work,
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

// danmakuTarget is the only episode of a file, among those of its series.
type danmakuTarget struct {
	view        domain.EpisodeView
	eps         []domain.EpisodeView
	known       domain.Metadata
	places      numbering.Map
	place       numbering.Place
	placed      bool // without doubt
	multiSeason bool
}

func (a *App) danmakuTarget(ctx context.Context, id domain.AssetID) (t danmakuTarget, ok bool, err error) {
	owned, err := a.episodesOfAsset(ctx, id)
	if err != nil || len(owned) != 1 {
		return t, false, err
	}
	if t.eps, err = a.Episodes(ctx, owned[0].SeriesID); err != nil {
		return t, false, err
	}
	for _, e := range t.eps {
		if e.Episode.ID == owned[0].ID {
			t.view, ok = e, true
		}
		if e.Season != nil && e.Season.Number != nil && *e.Season.Number > 1 {
			t.multiSeason = true
		}
	}
	if !ok {
		return t, false, nil
	}
	if t.known, err = a.Metadata(ctx, owned[0].SeriesID); err != nil {
		return t, false, err
	}
	t.places = numbering.New(t.known, t.eps)
	t.place, t.placed = t.places.FindEpisode(t.view)
	t.placed = t.placed && !t.place.Doubt
	return t, true, nil
}

// followDanmaku looks up an unlinked regular episode using the work chosen by
// hand for another episode of the same season, only when the work title matches
// exactly and exactly one episode there has the same number. The service has a
// work for each season, as Bangumi has, whatever way the files are numbered.
func (a *App) followDanmaku(ctx context.Context, assetID domain.AssetID, client *danmaku.Client) (danmaku.Episode, bool, error) {
	t, ok, err := a.danmakuTarget(ctx, assetID)
	if err != nil || !ok || t.view.Episode.Kind != domain.EpisodeRegular {
		return danmaku.Episode{}, false, err
	}
	var wanted []float64
	if t.placed {
		wanted = t.place.Numbers()
	} else if n, ok := episodeNumber(t.view.Episode); ok && n > 0 {
		wanted = []float64{n}
	}
	if len(wanted) == 0 {
		return danmaku.Episode{}, false, nil
	}
	work, err := a.linkedDanmakuWork(ctx, domain.Dandanplay, t)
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

// linkedDanmakuWork is the work of a service that the user chose for another
// episode of the same season, "" when there is none or they differ.
func (a *App) linkedDanmakuWork(ctx context.Context, service domain.DanmakuService, t danmakuTarget) (string, error) {
	var work string
	for _, e := range t.eps {
		if !sameDanmakuWork(t.places, t.view, e, t.multiSeason) {
			continue
		}
		var hasManual bool
		var linkTitle string
		for _, av := range e.Assets {
			l, err := a.DanmakuLink(ctx, av.Asset.ID)
			if err != nil {
				return "", err
			}
			if l.Origin == domain.OriginManual && l.EpisodeID != 0 && l.Service == service {
				hasManual = true
				linkTitle = l.Title
				break
			}
		}
		if !hasManual {
			continue
		}
		name, err := a.danmakuWork(ctx, service, e.Episode.ID, linkTitle)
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

func (a *App) danmakuWork(ctx context.Context, service domain.DanmakuService, id domain.EpisodeID, fallbackLinkTitle string) (string, error) {
	ids, err := a.ExternalIDs(ctx, domain.EntityEpisode, int64(id))
	if err != nil {
		return "", err
	}
	for _, x := range ids {
		if x.Provider == string(service) && strings.TrimSpace(x.Value) != "" {
			return strings.TrimSpace(x.Value), nil
		}
	}
	if service != domain.Dandanplay {
		return "", nil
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
