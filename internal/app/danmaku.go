package app

import (
	"cmp"
	"context"
	"errors"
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
	CanUpgrade bool // call UpgradeDanmaku in a caller-owned job for the next playback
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
	var result Danmaku
	if linked && link.Origin == domain.OriginManual {
		result, err = a.downloadDanmaku(ctx, link, o.Refresh)
	} else {
		result, err = a.autoDanmaku(ctx, v, link, o.Refresh)
	}
	if err != nil || result.Source != DanmakuOnline {
		return result, err
	}
	// The source was chosen on raw comments. Even a shift can hide all of them.
	list := danmaku.Shift(result.Comments, result.Link.Shift)
	result.Total, result.Comments = len(list), o.Filter.Apply(list)
	return result, nil
}

func (a *App) downloadDanmaku(ctx context.Context, link domain.DanmakuLink, refresh bool) (Danmaku, error) {
	var list []danmaku.Comment
	var at time.Time
	var err error
	if link.Service == domain.Bilibili {
		list, at, err = a.d.Bilibili.Comments(ctx, link.EpisodeID, refresh)
	} else {
		list, at, err = a.d.Danmaku.Comments(ctx, link.EpisodeID, refresh)
	}
	if err != nil {
		return Danmaku{Link: link}, err
	}
	return Danmaku{Source: DanmakuOnline, Link: link, FetchedAt: at, Comments: list}, nil
}

// danmakuMatch is what a service makes of a video.
type danmakuMatch struct {
	chosen   danmaku.Episode
	sure     bool
	guesses  []danmaku.Episode // for the user to choose from
	unlisted bool
}

// autoDanmaku tries each service through download. An empty feed can still
// describe the episode when neither service has comments, but is never saved.
func (a *App) autoDanmaku(ctx context.Context, v domain.AssetView, previous domain.DanmakuLink, refresh bool) (Danmaku, error) {
	var empty, candidates Danmaku
	var failed error
	// Try a saved Bilibili link first, but visit each service only once.
	// Only a usable saved link leaves dandanplay for a background job.
	services := a.DanmakuServices()
	preferBilibili := previous.Service == domain.Bilibili && previous.Origin == domain.OriginAuto
	if preferBilibili {
		slices.Reverse(services)
	}
	for _, service := range services {
		result, err := a.tryDanmaku(ctx, v, previous, service, refresh)
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || domain.CodeOf(err) == domain.CodeCanceled {
			code := domain.CodeCanceled
			if ctx.Err() == context.DeadlineExceeded {
				code = domain.CodeTimeout
			}
			return Danmaku{}, domain.E(code, "danmaku", cmp.Or(ctx.Err(), err))
		}
		if err != nil {
			failed = cmp.Or(failed, err)
			continue
		}
		if result.Source == DanmakuNone {
			candidates.Candidates = append(candidates.Candidates, result.Candidates...)
			candidates.Unlisted = result.Unlisted
			continue
		}
		if len(result.Comments) == 0 {
			if empty.Source == DanmakuNone && failed == nil {
				empty = result
			}
			continue
		}
		link := result.Link
		if link == previous {
			result.CanUpgrade = preferBilibili && a.d.Danmaku != nil
		} else if link.AssetID != 0 && previous.Origin != domain.OriginManual {
			if err := a.saveAutoDanmaku(ctx, previous, link); err != nil {
				return Danmaku{}, err
			}
		}
		return result, nil
	}
	if empty.Source != DanmakuNone {
		return empty, nil
	}
	if len(candidates.Candidates) > 0 {
		return candidates, nil
	}
	return candidates, failed
}

func (a *App) tryDanmaku(ctx context.Context, v domain.AssetView, previous domain.DanmakuLink, service domain.DanmakuService, refresh bool) (Danmaku, error) {
	if previous.EpisodeID != 0 && cmp.Or(previous.Service, domain.Dandanplay) == service {
		return a.downloadDanmaku(ctx, previous, refresh)
	}
	var m danmakuMatch
	var err error
	if service == domain.Dandanplay {
		m, err = a.matchDandanplay(ctx, v, refresh)
	} else {
		m, err = a.matchBilibili(ctx, v, refresh)
	}
	if err != nil || !m.sure {
		return Danmaku{Candidates: m.guesses, Unlisted: m.unlisted && a.d.Danmaku == nil}, err
	}
	return a.downloadDanmaku(ctx, linkTo(v.Asset.ID, m.chosen, domain.OriginAuto), refresh)
}

// Matching and downloading can take long enough for a choice to be changed
// or removed. Only the store can compare and write without an intervening edit.
func (a *App) saveAutoDanmaku(ctx context.Context, previous, link domain.DanmakuLink) error {
	saved, err := a.SaveAutoDanmakuLink(ctx, link, previous)
	if err == nil && !saved {
		return domain.E(domain.CodeCanceled, "danmaku link changed", context.Canceled)
	}
	return err
}

// UpgradeDanmaku checks an existing automatic Bilibili link for a better
// dandanplay source. Run it after delivering the current comments, with the
// playback's cancellation context. Only the next load sees the new link.
func (a *App) UpgradeDanmaku(ctx context.Context, path string, previous domain.DanmakuLink) error {
	if a.d.Danmaku == nil || previous.Origin != domain.OriginAuto || previous.Service != domain.Bilibili || previous.EpisodeID <= 0 || previous.AssetID == 0 {
		return nil
	}
	v, err := a.video(ctx, path)
	if err != nil || v.Asset.ID != previous.AssetID {
		return err
	}
	current, err := a.DanmakuLink(ctx, v.Asset.ID)
	if err != nil || current != previous {
		return err
	}
	result, err := a.tryDanmaku(ctx, v, previous, domain.Dandanplay, false)
	if err != nil || len(result.Comments) == 0 {
		return err
	}
	return a.saveAutoDanmaku(ctx, previous, result.Link)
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

// numbers uses only the readings that cannot name a different episode of
// this subject. Without a placement we have just the number on the file.
func (t danmakuTarget) numbers() []float64 {
	if t.placed {
		return t.place.Numbers()
	}
	if n, ok := episodeNumber(t.view.Episode); ok && n > 0 {
		return []float64{n}
	}
	return nil
}

// workTitles admits other exact names only if both the user's choice and
// the alternative belong to this subject alone.
func (t danmakuTarget) workTitles(work string) []string {
	if t.placed {
		names := subjectTitles(t.known, t.place.Subject)
		exclude := func(s domain.Subject) {
			if s.ID != t.place.Subject {
				others := subjectNames(s)
				names = slices.DeleteFunc(names, func(name string) bool { return slices.Contains(others, name) })
			}
		}
		exclude(t.known.Subject)
		for _, part := range t.known.More {
			exclude(part.Subject)
		}
		if slices.Contains(names, work) {
			return names
		}
	}
	return []string{work}
}

// followDanmaku needs a work chosen by hand for the same season and exactly
// one matching episode across its known names and numbers.
func (a *App) followDanmaku(ctx context.Context, assetID domain.AssetID, client *danmaku.Client) (danmaku.Episode, bool, error) {
	t, ok, err := a.danmakuTarget(ctx, assetID)
	if err != nil || !ok || t.view.Episode.Kind != domain.EpisodeRegular {
		return danmaku.Episode{}, false, err
	}
	wanted := t.numbers()
	if len(wanted) == 0 {
		return danmaku.Episode{}, false, nil
	}
	work, err := a.linkedDanmakuWork(ctx, domain.Dandanplay, t)
	if err != nil || work == "" {
		return danmaku.Episode{}, false, err
	}
	names := t.workTitles(work)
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
			if r.Anime == "" || !slices.Contains(names, r.Anime) {
				continue
			}
			n, ok := parseDanmakuEpisodeNumber(r.Title)
			if !ok || !slices.Contains(wanted, n) {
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
	if p.Doubt || q.Doubt {
		return false
	}
	if known && also {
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
