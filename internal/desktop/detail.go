package desktop

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/schedule"
)

type detail struct {
	meta    domain.Metadata
	titles  map[domain.EpisodeID]domain.SubjectEpisode
	card    domain.SeriesCard
	target  app.PlayTarget
	eps     []domain.EpisodeView
	seasons []app.Season
	art     domain.Artwork

	// Only of a series that is not in the library.
	entry   *schedule.Entry
	waiting bool // for the episodes
	failed  bool
	retry   func()
}

// artworkSync holds the consent-bound context for TMDB artwork fetches.
type artworkSync struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// detailCalls is what the series page asks of the core. Tests put their own
// data in place of single calls.
type detailCalls struct {
	artworkAvailable func() bool
	artwork          func(context.Context, domain.SeriesID) (domain.Artwork, error)
	fetchArtwork     func(context.Context, domain.SeriesID) (bool, error)
	fetchStill       func(context.Context, domain.SeriesID, domain.EpisodeID) (domain.Still, error)
	seasons          func([]domain.EpisodeView, domain.Metadata) []app.Season
	rating           func(context.Context, int) (domain.Rating, error)
	rate             func(context.Context, int, int) error
	syncRatings      func(context.Context) error
	pullRating       func(context.Context, int) (bool, error)
	fetchListedStill func(context.Context, domain.Metadata, int) (domain.Still, error)
	subjectArtwork   func(context.Context, domain.Metadata) (domain.Artwork, error)
	fetchSubjectArt  func(context.Context, domain.Metadata) (bool, error)

	// UI-owned, shared across rebuilds of the detail page.
	ratingWrites map[ratingKey]chan struct{}
}

func callsOf(a *app.App) detailCalls {
	return detailCalls{
		artworkAvailable: a.ArtworkAvailable, artwork: a.Artwork, fetchArtwork: a.FetchArtwork,
		fetchStill: a.FetchStill, seasons: a.Seasons, rating: a.Rating, rate: a.Rate,
		syncRatings: a.SyncRatings, pullRating: a.PullRating, fetchListedStill: a.FetchListedStill,
		subjectArtwork: a.SubjectArtwork, fetchSubjectArt: a.FetchSubjectArtwork,
		ratingWrites: make(map[ratingKey]chan struct{}),
	}
}

const folded = 24 // episodes of a long season shown at first

func (d *desk) artworkConsent(on bool) {
	if d.artwork.cancel != nil {
		d.artwork.cancel()
		d.artwork.cancel = nil
		d.artwork.ctx = nil
	}
	if on {
		ctx, cancel := context.WithCancel(d.ctx)
		d.artwork.ctx, d.artwork.cancel = ctx, cancel
		d.run(func(context.Context) func() {
			if err := d.App.PrepareArtwork(ctx); err != nil && ctx.Err() == nil {
				d.Logger.Warn("prepare artwork", "code", domain.CodeOf(err))
			}
			return nil
		})
	}
}

func (d *desk) backdropFor(id domain.SeriesID) string {
	d.backdrops.Get()
	if det := d.details[id]; det != nil {
		return det.art.Backdrop
	}
	// Match the hero shown while the first detail read is in flight.
	if id > 0 {
		return d.artOf(id).Backdrop
	}
	return ""
}

func (d *desk) noteBackdrop(id domain.SeriesID, path string) {
	if det := d.details[id]; det != nil && det.art.Backdrop != path {
		det.art.Backdrop = path
	}
	d.backdrops.Set(d.backdrops.Peek() + 1)
}

func initialSeasonIndex(seasons []app.Season, next *domain.Episode) int {
	if next != nil {
		for i, sn := range seasons {
			for _, ep := range sn.Episodes {
				if ep.Local != nil && ep.Local.Episode.ID == next.ID {
					return i
				}
			}
		}
	}
	return 0
}

func (d *desk) seriesPage(r route) {
	c := ui.Current()
	t := toneOf(r.series)
	dlg := d.newEditDialog()
	known := d.details[r.series]
	if known == nil {
		// The poster the page grew from already knows this much.
		if v := d.shelf.Peek(); v != nil {
			if i := slices.IndexFunc(v.cards, func(card domain.SeriesCard) bool { return card.Series.ID == r.series }); i >= 0 {
				known = &detail{card: v.cards[i]}
			}
		}
	}
	if known == nil && r.series < 0 {
		known = d.listedDetail(r.entry)
	}
	view := ui.NewSignal(known)
	choose := d.subjectPicker(view)
	gridMode := ui.NewSignal(false)
	expandedGrid := ui.NewSignal(false)
	tab := ui.NewSignal(0)
	tabInitialized := false
	tabSeasonNum := -1
	var tabDir float32

	initArt := domain.Artwork{}
	if known != nil {
		initArt = known.art
	}
	scene := d.front.looks[r.series]
	if scene != nil && scene.backdrop.Peek().hue == unread {
		scene = nil
	}
	if scene != nil && initArt.Backdrop == "" { // the home page has it
		initArt = *d.picturesOf(r.series).Peek()
	}
	art := ui.NewSignal(&initArt)
	hadBackdropAtOpen := initArt.Backdrop != ""
	lateBackdrop := ui.NewSignal(false)

	lightW, darkW := washColors(0, 0, false, t)
	bpLook := ui.NewSignal(backdropLook{hue: unread, light: lightW, dark: darkW})
	initialCover := defaultCoverLook(t)
	if known != nil {
		if cached, ok := d.artCache.covers[known.card.Series.CoverPath]; ok {
			initialCover = cached
		}
	}
	cvLook := ui.NewSignal(initialCover)
	logoSig := ui.NewSignal[*chosenLogo](nil)
	if scene != nil && hadBackdropAtOpen {
		bpLook, logoSig = ui.NewSignal(scene.backdrop.Peek()), ui.NewSignal(scene.logo.Peek())
	}

	aliveFlag := true
	turn := 0
	ui.OnCleanup(func() {
		aliveFlag = false
		turn++
	})
	alive := func() bool {
		if !aliveFlag {
			return false
		}
		now := d.at.Peek()
		return now.page == pageSeries && now.series == r.series
	}

	fetcher := newStillFetcher(d, r.series, art, alive)
	fetcher.view = view

	// The bar stands on the hero and takes its ink from it.
	ui.Watch(func() bool { return art.Get().Backdrop != "" && bpLook.Get().darkLeft }, func(dark, _ bool) {
		if dark {
			d.darkHero.Set(r.series)
		} else if d.darkHero.Peek() == r.series {
			d.darkHero.Set(0)
		}
	})

	// Keep backdrop analysis synced with the backdrop file.
	ui.Watch(func() string { return art.Get().Backdrop }, func(file, _ string) {
		d.resolveBackdropLook(file, t, bpLook, d.heroRequest())
	})

	// Keep cover analysis synced with the cover file.
	coverFile := func() string {
		if v := view.Get(); v != nil {
			return v.card.Series.CoverPath
		}
		return ""
	}
	ui.Watch(coverFile, func(file, _ string) {
		d.resolveCoverLook(file, t, cvLook, d.heroRequest())
	})

	// Keep chosen logo synced with logos, hero darkness, wash color, and scale.
	type logoWatchKey struct {
		backdrop string
		logos    string
		darkHero bool
		wash     s.Color
		hue      float64
		hasHue   bool
		scale    float32
	}
	ui.Watch(func() logoWatchKey {
		a := art.Get()
		if a.Backdrop == "" || len(a.Logos) == 0 {
			return logoWatchKey{}
		}
		lk := bpLook.Get()
		if lk.hue == unread {
			return logoWatchKey{}
		}
		darkHero := c.Theme().Dark || lk.darkLeft
		w := lk.light
		if darkHero {
			w = lk.dark
		}
		return logoWatchKey{
			backdrop: a.Backdrop,
			logos:    fmt.Sprintf("%q", a.Logos),
			darkHero: darkHero,
			wash:     w,
			hue:      lk.hue,
			hasHue:   lk.hasHue,
			scale:    c.Scale().Get(),
		}
	}, func(k, _ logoWatchKey) {
		if k.backdrop == "" {
			logoSig.Set(nil)
			return
		}
		d.resolveLogo(art.Peek().Logos, k.darkHero, k.wash, k.hue, k.hasHue, k.scale, logoSig, d.heroRequest())
	})

	// Load series, episodes, metadata, seasons and local artwork on library changes.
	loadSeries := func(_, _ *shelf) {
		turn++
		mine := turn
		d.run(func(ctx context.Context) func() {
			card, err := d.App.SeriesByID(ctx, r.series)
			var eps []domain.EpisodeView
			if err == nil {
				eps, err = d.App.Episodes(ctx, r.series)
			}
			var meta domain.Metadata
			var titles map[domain.EpisodeID]domain.SubjectEpisode
			if err == nil {
				var readErr error
				meta, readErr = d.App.Metadata(ctx, r.series)
				if readErr != nil {
					d.Logger.Warn("read metadata", "code", domain.CodeOf(readErr))
				} else {
					titles = d.App.EpisodeTitles(eps, meta)
				}
			}
			var seasons []app.Season
			if err == nil {
				seasons = d.calls.seasons(eps, meta)
			}
			var localArt domain.Artwork
			if err == nil {
				var artErr error
				localArt, artErr = d.calls.artwork(ctx, r.series)
				if artErr != nil && ctx.Err() == nil {
					d.Logger.Warn("read artwork", "code", domain.CodeOf(artErr))
				}
			}
			return func() {
				if mine != turn || !alive() {
					return
				}
				if err != nil {
					if domain.CodeOf(err) == domain.CodeNotFound {
						d.leaveMissingSeries(r.series)
						return
					}
					d.Logger.Error("read series", "error", err)
					return
				}
				// Merge in-memory fetched stills for the same backdrop with what Artwork returned.
				prevArt := art.Peek()
				if localArt.Backdrop != "" && localArt.Backdrop == prevArt.Backdrop && len(prevArt.Stills) > 0 {
					merged := make(map[domain.EpisodeID]domain.Still, len(prevArt.Stills)+len(localArt.Stills))
					for k, st := range prevArt.Stills {
						merged[k] = st
					}
					for k, st := range localArt.Stills {
						if st.File != "" {
							merged[k] = st
						}
					}
					localArt.Stills = merged
				}
				if localArt.Backdrop != "" && localArt.Backdrop == prevArt.Backdrop && len(prevArt.Listed) > 0 {
					merged := maps.Clone(prevArt.Listed)
					maps.Copy(merged, localArt.Listed)
					localArt.Listed = merged
				}

				det := &detail{card: card, eps: eps, meta: meta, titles: titles, seasons: seasons, art: localArt}
				if card.Next != nil {
					det.target = d.App.SeriesTarget(eps, card.Next.ID)
				}
				previous := d.details[r.series]
				d.details[r.series] = det
				if localArt.Backdrop != "" && !hadBackdropAtOpen && prevArt.Backdrop == "" && known != nil && known.eps != nil {
					lateBackdrop.Set(true)
				}
				if previous == nil || previous.art.Backdrop != localArt.Backdrop ||
					previous.card.Series.CoverPath != card.Series.CoverPath || previous.card.Series.Title != card.Series.Title {
					d.noteBackdrop(r.series, localArt.Backdrop)
				}
				art.Set(&localArt)

				if !tabInitialized {
					tabInitialized = true
					idx := initialSeasonIndex(seasons, det.playEpisode())
					tab.Set(idx)
					if idx >= 0 && idx < len(seasons) {
						tabSeasonNum = seasons[idx].Number
					}
				} else if tabSeasonNum >= 0 {
					if i := slices.IndexFunc(seasons, func(sn app.Season) bool { return sn.Number == tabSeasonNum }); i >= 0 {
						tab.Set(i)
					} else if len(seasons) > 0 {
						tab.Set(0)
						tabSeasonNum = seasons[0].Number
					}
				}
				view.Set(det)
			}
		})
	}
	if r.series < 0 {
		d.loadListed(r, view, art, alive)
	} else {
		ui.Watch(d.shelf.Get, loadSeries)
	}

	// Track active season number across reloads.
	ui.Watch(tab.Get, func(i, _ int) {
		if v := view.Peek(); v != nil && i >= 0 && i < len(v.seasons) {
			tabSeasonNum = v.seasons[i].Number
		}
	})

	// Pictures are fetched while the user agrees and the page is open. The
	// subject may be found only after the page has opened.
	type fetchKey struct {
		on      bool
		subject int
		lists   int // stills can be told apart once their episodes are known
	}
	leave := func() {}
	ui.OnCleanup(func() { leave() })
	ui.Watch(func() fetchKey {
		p := d.prefs.Get()
		k := fetchKey{on: d.calls.artworkAvailable() && p.Metadata && p.Artwork}
		if v := view.Get(); v != nil {
			k.subject = v.meta.Subject.ID
			if !v.meta.CheckedAt.IsZero() {
				k.lists++
			}
			for _, l := range v.meta.More {
				if !l.CheckedAt.IsZero() {
					k.lists++
				}
			}
		}
		return k
	}, func(k, _ fetchKey) {
		leave()
		leave, fetcher.ctx = func() {}, nil
		if !k.on || k.subject == 0 || d.artwork.ctx == nil {
			return
		}
		ctx, cancel := context.WithCancel(d.artwork.ctx)
		leave, fetcher.ctx = cancel, ctx
		fetcher.again()
		meta := view.Peek().meta
		missingBackdrop := art.Peek().Backdrop == ""
		d.run(func(context.Context) func() {
			fetch := func() (bool, error) { return d.calls.fetchArtwork(ctx, r.series) }
			read := func() (domain.Artwork, error) { return d.calls.artwork(ctx, r.series) }
			if r.series < 0 {
				fetch = func() (bool, error) { return d.calls.fetchSubjectArt(ctx, meta) }
				read = func() (domain.Artwork, error) { return d.calls.subjectArtwork(ctx, meta) }
			}
			changed, fetchErr := fetch()
			if fetchErr != nil && ctx.Err() == nil {
				d.Logger.Warn("fetch artwork", "series", r.series, "code", domain.CodeOf(fetchErr))
			}
			// An earlier request may have saved the backdrop before the episode
			// list canceled its callback. A failed logo can leave it on disk too.
			if ctx.Err() != nil || !changed && !missingBackdrop {
				return nil
			}
			fresh, err := read()
			if err != nil {
				if ctx.Err() == nil {
					d.Logger.Warn("read artwork", "series", r.series, "code", domain.CodeOf(err))
				}
				return nil
			}
			return func() {
				if !alive() || ctx.Err() != nil {
					return
				}
				prev := art.Peek()
				if !changed || fetchErr != nil {
					if fresh.Backdrop == "" || !changed && prev.Backdrop != "" {
						return
					}
					// Keep stills that arrived while recovering the backdrop.
					fresh.Stills, fresh.Listed = prev.Stills, prev.Listed
				}
				if prev.Backdrop == "" && fresh.Backdrop != "" {
					lateBackdrop.Set(true)
				}
				if det := d.details[r.series]; det != nil {
					det.art = fresh
				}
				if fresh.Backdrop != prev.Backdrop {
					d.noteBackdrop(r.series, fresh.Backdrop)
				}
				art.Set(&fresh)
				fetcher.again()
			}
		})
	})

	ui.ScrollView().TrackScroll(d.scroll(seriesScroll(r.series))).Style(cover).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.MinHeight(func() s.Length { return s.Px(d.c.Size().Get().Height) })).Children(func() {
			enter := s.Of()
			if hadBackdropAtOpen {
				enter = arriving(16, 0, 0)
			}
			// The backdrop follows the height of the introduction, including
			// the full synopsis. Only the content moves on entry.
			ui.Box().Style(s.Width(s.Fill)).Children(func() {
				d.seriesHeroBackdrop(r, art, lateBackdrop, bpLook, cvLook, coverFile)
				ui.Box().Style(s.Width(s.Fill), enter).Children(func() {
					d.seriesHeroText(view, art, bpLook, logoSig, tab, dlg, choose)
				})
			})
			ui.Column().Style(s.Width(s.Fill), s.PaddingBottom(60), enter).Children(func() {
				// Episodes and Ratings+Facts sections.
				ui.DynamicOn(view.Get, func(v *detail) {
					if v == nil {
						return
					}
					d.seriesEpisodesSection(v, art, tab, &tabDir, gridMode, expandedGrid, fetcher, dlg)
					d.seriesLowerSection(v, tab, alive)
				})
			})
		})
	})
}

func seriesScroll(id domain.SeriesID) string { return "series/" + strconv.FormatInt(int64(id), 10) }

// heart answers a press by swelling for a moment.
func (d *desk) heart(v domain.Series) {
	tip := "喜欢"
	if v.Favorite {
		tip = "取消喜欢"
	}
	iconButton(tip, func() *mark {
		if v.Favorite {
			return iconHeartFull
		}
		return iconHeart
	}, 44, func() { d.favorite(v) }).Style(s.When(v.Favorite, s.TextColor(accent)), ui.Animate(&ui.Transition{Pose: true, Colors: true, Animation: ui.Animation{Duration: 420e6, Ease: ui.CubicBezier(0.34, 1.56, 0.64, 1)}}), s.Pressed(s.Scale(1.25)))
}

func (d *desk) playFirst(v *detail) {
	for _, e := range v.eps {
		if a := local(e); a != nil && !e.Episode.Kind.Extra() {
			d.play(app.PlayRequest{EpisodeID: e.Episode.ID, StartOver: true}, heroKey{v.card.Series.ID})
			return
		}
	}
}

// local is the version of an episode that plays, preferring the one seen last.
func local(e domain.EpisodeView) *domain.AssetView {
	var best *domain.AssetView
	for i := range e.Assets {
		a := &e.Assets[i]
		if a.Path != "" && (best == nil || a.Progress != nil && (best.Progress == nil || a.Progress.UpdatedAt.After(best.Progress.UpdatedAt))) {
			best = a
		}
	}
	return best
}

type episodeResume struct {
	at, total time.Duration
}

func (r episodeResume) ratio() float64 {
	if r.total > r.at {
		return float64(r.at) / float64(r.total)
	}
	return 0
}

func (d *desk) resumeFor(a *domain.AssetView, w domain.EpisodeWatch) episodeResume {
	if a == nil || a.Progress == nil || !d.prefs.Peek().Resume {
		return episodeResume{}
	}
	return episodeResume{d.App.ResumePosition(a.Progress, w), duration(*a)}
}

func (v *detail) playEpisode() *domain.Episode {
	// A poster with only some files online cannot tell which episode will play.
	if v.eps == nil && v.card.Playable > 0 && v.card.Playable < v.card.Episodes {
		return nil
	}
	return cmp.Or(v.target.Episode, v.card.Next)
}

func (d *desk) nextResume(v *detail) episodeResume {
	if target := v.target; target.Asset != nil && d.prefs.Peek().Resume {
		return episodeResume{target.Start, duration(*target.Asset)}
	}
	return episodeResume{}
}

func seen(watched, all int) string {
	switch {
	case watched == 0:
		return "未看"
	case watched >= all:
		return "看完"
	}
	return fmt.Sprintf("看过 %d 集", watched)
}

func shortAirDate(raw string) string {
	t, err := time.Parse(time.DateOnly, raw)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d月%d日", t.Month(), t.Day())
}

func (d *desk) versions(e domain.EpisodeView, key any, compact func() bool) {
	label := fmt.Sprintf("%d 个版本", len(e.Assets))
	b := button(func() string {
		if compact != nil && compact() {
			return fmt.Sprintf("%d 版", len(e.Assets))
		}
		return label
	}, dressing{dress: secondary, size: small32, trail: iconChevronDown}, nil).
		Label(label).Description(episodeName(e.Episode)).Style(s.Padding(0, 8, 0, 12), s.Gap(4), s.FontSize(12))
	d.popupButton(b, func(show presentMenu) {
		now := local(e)
		var items []*mygo.MenuItem
		for _, a := range e.Assets {
			who, info, status := d.versionInfo(a)
			item := d.radioItem(who, now != nil && now.Asset.ID == a.Asset.ID, func() {
				d.play(app.PlayRequest{EpisodeID: e.Episode.ID, AssetID: a.Asset.ID}, key)
			})
			item.Disabled = a.Path == ""
			item.Subtitle = strings.Trim(info+" · "+status, " ·")
			items = append(items, item)
		}
		show(items)
	})
}

func (d *desk) versionInfo(a domain.AssetView) (who, info, status string) {
	who = cmp.Or(a.Asset.Release.Group, a.Asset.OriginalName)
	info = release(a.Asset.Release, a.Asset.Info)
	status = languages(a.Asset.Release.SubtitleLangs)
	if a.Path == "" {
		status = d.shelf.Peek().assetProblem(a.Asset.ID)
	}
	return
}

func (d *desk) version(a domain.AssetView, on func() bool, do func()) {
	who, info, text := d.versionInfo(a)
	option(who, on, do, func() {
		ui.Text(info).Style(small, s.NoShrink(true))
		ui.Text(text).Style(s.FontSize(12), s.FontWeight(s.Medium), s.NoShrink(true), s.TextColor(ink))
	}).Disabled(a.Path == "")
}
