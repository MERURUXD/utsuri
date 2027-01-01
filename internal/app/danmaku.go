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
	"utsuri/internal/watch"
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
		if err == nil {
			if err := a.checkDanmakuLink(ctx, v.Asset.ID, link); err != nil {
				return Danmaku{}, err
			}
		}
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
	number   int64 // dandanplay episode-list match
	sure     bool
	guesses  []danmaku.Episode // for the user to choose from
	unlisted bool
}

// Keep the work metadata from the ID lookup when the file matcher also
// suggests that feed. Episode IDs are unique only within a service.
func uniqueDanmakuEpisodes(list []danmaku.Episode) []danmaku.Episode {
	if len(list) < 2 {
		return list
	}
	type key struct {
		service domain.DanmakuService
		id      int64
	}
	seen := map[key]int{}
	out := list[:0]
	for _, e := range list {
		k := key{e.Service, e.ID}
		if i, ok := seen[k]; ok {
			// Only a file match knows the offset of this cut.
			out[i].Shift = cmp.Or(out[i].Shift, e.Shift)
			out[i].Work = cmp.Or(out[i].Work, e.Work)
			continue
		}
		seen[k] = len(out)
		out = append(out, e)
	}
	return out
}

// autoDanmaku tries each service through download. An empty feed can still
// describe the episode when neither service has comments, but is never saved.
func (a *App) autoDanmaku(ctx context.Context, v domain.AssetView, previous domain.DanmakuLink, refresh bool) (Danmaku, error) {
	plan, err := a.planDanmaku(ctx, v.Asset.ID, previous)
	if err != nil {
		return Danmaku{}, err
	}
	saved := previous
	if !plan.reusable(saved) {
		saved = domain.DanmakuLink{}
	}
	var empty, candidates Danmaku
	var failed error
	// An ID lookup carries no file details. Give it the first play even
	// when an earlier build saved Bilibili as the only available service.
	primary, primaryErr := a.dandanplayByID(ctx, &plan, saved, refresh)
	matchFile := a.d.Danmaku != nil && primaryErr == nil && primary.Source == DanmakuNone && plan.season.WorkID == 0
	services := a.DanmakuServices()
	preferBilibili := matchFile && saved.Service == domain.Bilibili && saved.Origin == domain.OriginAuto &&
		a.d.Bilibili != nil && !(refresh && plan.season.Subject != 0)
	if preferBilibili {
		if plan.season.Subject != 0 {
			if err := a.checkDanmakuPlan(ctx, plan); err != nil {
				return Danmaku{}, err
			}
		}
		slices.Reverse(services)
	}
	for _, service := range services {
		result, err := primary, primaryErr
		if service == domain.Bilibili {
			result, err = a.tryBilibili(ctx, v, plan, saved, refresh)
		} else if matchFile {
			result, err = a.tryDanmakuFile(ctx, v, plan, primary.Candidates, refresh, true)
		}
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
		if result.Source != DanmakuNone || len(result.Candidates) > 0 {
			if err := a.checkDanmakuPlan(ctx, plan); err != nil {
				return Danmaku{}, err
			}
		}
		if result.Source == DanmakuNone {
			// The list may be unchanged but a previous file match or a
			// numbering assumption no longer holds. Wait for a successful
			// answer before retiring just this asset's link.
			if service == domain.Dandanplay && plan.previous.Origin == domain.OriginAuto && plan.previous.Service == service {
				if err := a.saveAutoDanmaku(ctx, plan.previous, plan.automatic(danmaku.Episode{})); err != nil {
					return Danmaku{}, err
				}
				plan.previous = domain.DanmakuLink{}
			}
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
		if preferBilibili && service == domain.Bilibili {
			// Even a legacy link must carry the assignment across the gap
			// between returning these comments and starting the file lookup.
			result.Link = plan.scope(result.Link)
			result.CanUpgrade = true
		}
		// A temporary backup on a failed refresh must not replace the
		// last usable dandanplay link for the next playback.
		if refresh && failed != nil && service == domain.Bilibili && plan.previous.Service == domain.Dandanplay {
			return result, nil
		}
		if result.Link != plan.previous && result.Link.AssetID != 0 && plan.previous.Origin != domain.OriginManual {
			if err := a.saveAutoDanmaku(ctx, plan.previous, result.Link); err != nil {
				return Danmaku{}, err
			}
		}
		return result, nil
	}
	if empty.Source != DanmakuNone {
		return empty, nil
	}
	if len(candidates.Candidates) > 0 {
		candidates.Candidates = uniqueDanmakuEpisodes(candidates.Candidates)
		return candidates, nil
	}
	return candidates, failed
}

func (a *App) tryBilibili(ctx context.Context, v domain.AssetView, p danmakuPlan, saved domain.DanmakuLink, refresh bool) (Danmaku, error) {
	if saved.Service == domain.Bilibili && saved.EpisodeID > 0 {
		return a.downloadDanmaku(ctx, saved, refresh)
	}
	m, err := a.matchBilibili(ctx, v, p.target, refresh)
	if err != nil || !m.sure {
		return Danmaku{Candidates: m.guesses, Unlisted: m.unlisted && a.d.Danmaku == nil}, err
	}
	return a.downloadDanmaku(ctx, p.automatic(m.chosen), refresh)
}

func (a *App) tryDanmakuFile(ctx context.Context, v domain.AssetView, p danmakuPlan, guesses []danmaku.Episode, refresh, follow bool) (Danmaku, error) {
	if err := a.checkDanmakuPlan(ctx, p); err != nil {
		return Danmaku{}, err
	}
	list, exact, err := a.d.Danmaku.Match(ctx, danmaku.File{Path: v.Path, Duration: v.Asset.Info.Duration}, refresh)
	if exact && !p.target.claimed[list[0].ID] {
		for _, e := range guesses {
			if e.Service == list[0].Service && e.ID == list[0].ID {
				list[0].Work = cmp.Or(list[0].Work, e.Work)
			}
		}
		return a.downloadDanmaku(ctx, p.automatic(list[0]), refresh)
	}
	// A title cannot resolve ambiguous numbering. Only an exact file
	// match can do so, including when the lookup was deferred.
	if len(guesses) > 0 && ctx.Err() == nil && !errors.Is(err, context.Canceled) {
		return Danmaku{Candidates: append(guesses, list...)}, nil
	}
	if exact || err != nil || !follow || p.asset == 0 {
		return Danmaku{Candidates: list}, err
	}
	chosen, ok, err := a.followDanmaku(ctx, p.asset, a.d.Danmaku)
	if !ok {
		return Danmaku{Candidates: list}, err
	}
	return a.downloadDanmaku(ctx, p.automatic(chosen), refresh)
}

func (a *App) checkDanmakuLink(ctx context.Context, id domain.AssetID, expected domain.DanmakuLink) error {
	current, err := a.DanmakuLink(ctx, id)
	if err == nil && current != expected {
		return domain.E(domain.CodeCanceled, "danmaku link changed", context.Canceled)
	}
	return err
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

// UpgradeDanmaku runs only for CanUpgrade. The foreground already tried
// the subject, so this job owns just the deferred file lookup. Only the
// next load sees the new link.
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
	plan, err := a.planDanmaku(ctx, v.Asset.ID, previous)
	if err != nil || plan.scope(previous) != previous || plan.season.WorkID != 0 {
		return err
	}
	// A deferred job has no record of which subject candidates conflicted.
	result, err := a.tryDanmakuFile(ctx, v, plan, nil, false, plan.season.Subject == 0)
	if err != nil || len(result.Comments) == 0 {
		return err
	}
	if err := a.checkDanmakuPlan(ctx, plan); err != nil {
		return err
	}
	return a.saveAutoDanmaku(ctx, previous, result.Link)
}

func linkTo(id domain.AssetID, e danmaku.Episode, origin domain.Origin) domain.DanmakuLink {
	return domain.DanmakuLink{
		AssetID: id, Service: cmp.Or(e.Service, domain.Dandanplay), EpisodeID: e.ID, WorkID: max(0, e.Work),
		Title: strings.TrimSpace(e.Anime + " " + e.Title), Shift: e.Shift, Origin: origin,
	}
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
			list, err := a.searchBilibili(ctx, []danmaku.Work{w}, number)
			return uniqueDanmakuEpisodes(list), err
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
	return uniqueDanmakuEpisodes(out), nil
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
	link := linkTo(v.Asset.ID, e, domain.OriginManual)
	if err := a.SaveDanmakuLink(ctx, link); err != nil {
		return err
	}
	// Search supplies a work ID. Only old-style matches without one
	// still need the title for following other episodes.
	if e.Work > 0 || e.Service == domain.Bilibili {
		return nil
	}
	work := strings.TrimSpace(e.Anime)
	if work != "" {
		eps, err := a.episodesOfAsset(ctx, v.Asset.ID)
		if err != nil {
			return err
		}
		for _, ep := range eps {
			if err := a.SetExternalID(ctx, domain.ExternalID{
				Entity:   domain.EntityEpisode,
				EntityID: int64(ep.ID),
				Provider: string(domain.Dandanplay),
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
	// A catalog-only client may still have the indexed asset lookup.
	if store, ok := a.Catalog.(watch.Store); ok {
		return store.EpisodesOfAsset(ctx, id)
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
	works       map[int]int64  // known dandanplay works of the other parts
	claimed     map[int64]bool // feeds already attributed to other parts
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
	if t.placed && len(t.known.More) > 0 && a.d.Danmaku != nil {
		t.works, t.claimed, err = a.DanmakuParts(ctx, owned[0], t.place.Subject)
		if err != nil {
			return t, false, err
		}
	}
	return t, true, nil
}

func (t danmakuTarget) span(work int64) numbering.DanmakuSpan {
	return t.places.DanmakuSpan(t.known, t.eps, t.place, work, t.works)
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

func (t danmakuTarget) uniqueNumber(n float64) bool {
	return !t.place.Doubt && (!t.placed || t.places.UniqueNumber(t.place, n))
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
	id, work, err := a.linkedDanmakuWork(ctx, domain.Dandanplay, t)
	if err != nil || id == 0 && work == "" {
		return danmaku.Episode{}, false, err
	}
	if id > 0 {
		show, err := client.BangumiByID(ctx, id, false)
		if domain.CodeOf(err) == domain.CodeNotFound {
			return danmaku.Episode{}, false, nil
		}
		if err != nil {
			return danmaku.Episode{}, false, err
		}
		match := (danmakuPlan{target: t}).among(show)
		return match.chosen, match.sure, nil
	}
	names := t.workTitles(work)
	var match danmaku.Episode
	for _, number := range wanted {
		results, err := client.Search(ctx, work, formatEpisodeNumber(number))
		if err != nil {
			if ctx.Err() != nil {
				return danmaku.Episode{}, false, err
			}
			a.d.Logger.Warn("follow danmaku search", "error", err)
			return danmaku.Episode{}, false, nil
		}
		for _, r := range results {
			if r.Anime == "" || !slices.Contains(names, r.Anime) {
				continue
			}
			n, ok := parseDanmakuEpisodeNumber(r.Title)
			if !ok || !slices.Contains(wanted, n) {
				continue
			}
			if !t.uniqueNumber(n) || t.claimed[r.ID] || !t.span(r.Work).Safe(n) {
				return danmaku.Episode{}, false, nil
			}
			if match.ID == 0 {
				match = r
			} else if match.ID != r.ID {
				return danmaku.Episode{}, false, nil
			}
		}
	}
	return match, match.ID != 0, nil
}

// Only manual links for this season count. An old title cannot identify
// a work by ID, so don't combine it with a different kind of evidence.
func (a *App) linkedDanmakuWork(ctx context.Context, service domain.DanmakuService, t danmakuTarget) (id int64, title string, err error) {
	for _, e := range t.eps {
		if !sameDanmakuWork(t.places, t.view, e, t.multiSeason) {
			continue
		}
		for _, av := range e.Assets {
			l, err := a.DanmakuLink(ctx, av.Asset.ID)
			if err != nil {
				return 0, "", err
			}
			if l.Origin != domain.OriginManual || l.EpisodeID == 0 || l.Service != service {
				continue
			}
			work, name := l.WorkID, ""
			if work == 0 {
				name, err = a.danmakuWork(ctx, service, e.Episode.ID, l.Title)
				if err != nil {
					return 0, "", err
				}
				if service == domain.Bilibili {
					work, _ = strconv.ParseInt(name, 10, 64)
					name = ""
				}
			}
			if work <= 0 && name == "" {
				continue
			}
			if (id > 0 || title != "") && (id != work || title != name) {
				return 0, "", nil
			}
			id, title = work, name
		}
	}
	return id, title, nil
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
