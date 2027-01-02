package desktop

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

type stillFetcher struct {
	d        *desk
	seriesID domain.SeriesID
	art      *ui.Signal[*domain.Artwork]
	alive    func() bool
	slots    chan struct{}
	view     *ui.Signal[*detail]
	asked    map[stillID]bool
	ctx      context.Context // nil while nothing may be fetched

	eps    []app.SeasonEpisode // on show last
	lo, hi int
}

func newStillFetcher(d *desk, seriesID domain.SeriesID, art *ui.Signal[*domain.Artwork], alive func() bool) *stillFetcher {
	return &stillFetcher{
		d:        d,
		seriesID: seriesID,
		art:      art,
		alive:    alive,
		slots:    make(chan struct{}, 3),
		asked:    map[stillID]bool{},
	}
}

// again asks anew for what is on show.
func (f *stillFetcher) again() {
	clear(f.asked)
	f.fetchRange(f.eps, f.lo, f.hi)
}

func (f *stillFetcher) fetchRange(eps []app.SeasonEpisode, lo, hi int) {
	f.eps, f.lo, f.hi = eps, lo, hi
	ctx := f.ctx
	if ctx == nil || ctx.Err() != nil {
		return
	}
	lo = max(0, lo)
	hi = min(len(eps), hi)
	curArt := f.art.Peek()
	for i := lo; i < hi; i++ {
		ep := eps[i]
		id := stillIDOf(ep)
		if id == (stillID{}) || f.asked[id] {
			continue
		}
		if id.of(curArt).File != "" {
			f.asked[id] = true
			continue
		}
		f.asked[id] = true
		meta := f.view.Peek().meta
		f.d.run(func(context.Context) func() {
			select {
			case f.slots <- struct{}{}:
				defer func() { <-f.slots }()
			case <-ctx.Done():
				return nil
			}
			if ctx.Err() != nil {
				return nil
			}
			var st domain.Still
			var err error
			if id.local != 0 {
				st, err = f.d.calls.fetchStill(ctx, f.seriesID, id.local)
			} else {
				st, err = f.d.calls.fetchListedStill(ctx, meta, id.listed)
			}
			if err != nil {
				if ctx.Err() == nil {
					f.d.Logger.Warn("fetch still", "series", f.seriesID, "episode", id.local, "listed", id.listed, "code", domain.CodeOf(err))
				}
				return nil
			}
			if st.File == "" {
				return nil
			}
			return func() {
				if !f.alive() || ctx.Err() != nil {
					return
				}
				next := *f.art.Peek()
				if id.local != 0 {
					next.Stills = with(next.Stills, id.local, st)
				} else {
					next.Listed = with(next.Listed, id.listed, st)
				}
				f.art.Set(&next)
				if det := f.d.details[f.seriesID]; det != nil {
					det.art = next
				}
			}
		})
	}
}

// with leaves m alone, as others may be reading it.
func with[K comparable, V any](m map[K]V, k K, v V) map[K]V {
	out := make(map[K]V, len(m)+1)
	maps.Copy(out, m)
	out[k] = v
	return out
}

// stillID names an episode of the library, or else one that Bangumi lists.
type stillID struct {
	local  domain.EpisodeID
	listed int
}

func stillIDOf(ep app.SeasonEpisode) stillID {
	if ep.Local != nil {
		return stillID{local: ep.Local.Episode.ID}
	}
	return stillID{listed: ep.Online.ID}
}

func (id stillID) of(art *domain.Artwork) domain.Still {
	if id.local != 0 {
		return art.Stills[id.local]
	}
	return art.Listed[id.listed]
}

func seasonHasStills(sn app.Season, art *domain.Artwork) bool {
	return art != nil && slices.ContainsFunc(sn.Episodes, func(ep app.SeasonEpisode) bool { return stillIDOf(ep).of(art).File != "" })
}

func seasonTabName(sn app.Season) string {
	if sn.Number == 0 {
		return "特别篇"
	}
	for _, ep := range sn.Episodes {
		if ep.Local != nil && ep.Local.Season != nil && ep.Local.Season.Title != "" {
			return ep.Local.Season.Title
		}
	}
	n := sn.Number
	return seasonName(&domain.Season{Number: &n})
}

func episodeCardNumber(ep app.SeasonEpisode) string {
	if ep.Local != nil {
		if ep.Local.Episode.Number != nil {
			return number(*ep.Local.Episode.Number)
		}
		if ep.Local.Episode.Absolute != nil {
			return number(*ep.Local.Episode.Absolute)
		}
		switch ep.Local.Episode.Kind {
		case domain.EpisodeMovie:
			return "剧"
		case domain.EpisodeSpecial:
			return "SP"
		case domain.EpisodeOVA:
			return "OVA"
		case domain.EpisodeOAD:
			return "OAD"
		case domain.EpisodeOpening:
			return "OP"
		case domain.EpisodeEnding:
			return "ED"
		}
	}
	if ep.Number > 0 {
		return number(ep.Number)
	}
	if ep.Online.Number > 0 {
		return number(ep.Online.Number)
	}
	if ep.Online.Sort > 0 {
		return number(ep.Online.Sort)
	}
	return "·"
}

func episodeDisplayName(ep app.SeasonEpisode) string {
	if ep.Local != nil {
		return episodeName(ep.Local.Episode)
	}
	e := domain.Episode{Kind: ep.Online.Kind}
	num := cmp.Or(ep.Number, ep.Online.Number, ep.Online.Sort)
	if num > 0 {
		e.Number = &num
	}
	return episodeName(e)
}

func episodeDisplayTitle(ep app.SeasonEpisode, v *detail) string {
	if ep.Local != nil {
		if ep.Local.Episode.Title != "" {
			return ep.Local.Episode.Title
		}
		if ep.Online.Title != "" {
			return ep.Online.Title
		}
		return v.titles[ep.Local.Episode.ID].Title
	}
	return ep.Online.Title
}

func episodeAirDate(ep app.SeasonEpisode) string {
	if ep.Online.AirDate != "" {
		return ep.Online.AirDate
	}
	if ep.Local != nil {
		return ep.Local.Episode.AirDate
	}
	return ""
}

func (d *desk) episodeSubline(ep app.SeasonEpisode, a *domain.AssetView, resume episodeResume, v *detail) string {
	if resume.at > 0 {
		return "看到 " + clock(resume.at)
	}
	date := shortAirDate(episodeAirDate(ep))
	if !ep.Aired {
		if date != "" {
			return date + " 播出"
		}
		return "尚未播出"
	}
	var parts []string
	if date != "" {
		parts = append(parts, date)
	}
	switch {
	case v.entry != nil: // nor has any other
	case ep.Local == nil:
		parts = append(parts, "无文件")
	case a == nil && len(ep.Local.Assets) > 0:
		parts = append(parts, d.shelf.Peek().missingEpisode(ep.Local))
	case a == nil:
		parts = append(parts, "无文件")
	default:
		if dur := duration(*a); dur > 0 {
			parts = append(parts, clock(dur))
		}
	}
	return strings.Join(parts, "　")
}

func (d *desk) seriesEpisodesSection(
	v *detail,
	art *ui.Signal[*domain.Artwork],
	tab *ui.Signal[int],
	tabDir *float32,
	gridMode *ui.Signal[bool],
	expandedGrid *ui.Signal[bool],
	fetcher *stillFetcher,
	dlg *editDialog,
) {
	seasons := v.seasons
	if len(seasons) == 0 {
		return
	}
	// Each season keeps its own horizontal scroll state while the page lives.
	rowScrolls := map[int]*ui.ScrollState{}
	scrollFor := func(num int) *ui.ScrollState {
		st := rowScrolls[num]
		if st == nil {
			st = ui.NewScrollState()
			rowScrolls[num] = st
		}
		return st
	}
	scrolledInit := map[int]bool{}

	curSeason := func() app.Season {
		i := tab.Get()
		if i < 0 || i >= len(seasons) {
			i = 0
		}
		return seasons[i]
	}

	only := seasonTabName(seasons[0])
	if v.entry != nil {
		only = "剧集" // which season it is, its own name says
	}

	ui.Column().Style(s.MarginTop(28), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.PaddingLeft(d.edge), s.PaddingRight(edge), s.MinHeight(36), s.Align(s.Center), s.Gap(16)).Children(func() {
			if len(seasons) == 1 {
				ui.Text(only).Role(ui.RoleHeading).Style(h2, cut, s.Grow(1), s.MinWidth(0)).TooltipTruncated()
			} else {
				list := ui.Row().Role(ui.RoleTabList).Label("季").FocusGroup(ui.Horizontal).ScrollbarAxes(false, false)
				tabs := make([]ui.Element, len(seasons))
				list.Style(s.Align(s.Center), s.Gap(20), s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0)).Children(func() {
					for i, sn := range seasons {
						name := seasonTabName(sn)
						on := func() bool { return tab.Get() == i }
						// Reserve the selected width so that choosing a season never
						// moves another tab out from under the pointer.
						width := min(288, float32(math.Ceil(float64(ui.Current().ShapeText(name, h2, 0).Width))))
						tabs[i] = ui.ButtonBase().Role(ui.RoleTab).Checked(on).Label(name).TooltipTruncated().OnClick(func() {
							prev := tab.Peek()
							if i == prev {
								return
							}
							if i > prev {
								*tabDir = 16
							} else {
								*tabDir = -16
							}
							expandedGrid.Set(false)
							tab.Set(i)
						}).Style(
							s.Width(width), s.Height(36), s.NoShrink(true), s.Justify(s.Start),
							s.FontSize(17), s.FontWeight(s.Medium), s.TextColor(muted),
							fadeColors, s.Hover(s.TextColor(ink)), s.Checked(s.Background(s.Transparent), s.TextColor(ink)),
						).Children(func() {
							ui.Text(name).Style(cut, s.When(on, h2))
						})
					}
				})
				// A late still can bring in the toolbar, shrinking the strip.
				size := list.Size()
				ui.Effect(func() {
					i := tab.Get()
					if size.Get().Width > 0 && i >= 0 && i < len(tabs) {
						tabs[i].ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
					}
				})
			}

			// Right controls appear only in still state for the active season.
			ui.Show(func() bool { return seasonHasStills(curSeason(), art.Get()) }, func() {
				blurOn := func() bool { return d.prefs.Get().BlurStills }
				ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
					// Blur unseen stills toggle.
					ui.ButtonBase().Role(ui.RoleToggleButton).Label("模糊未看剧照").Tooltip("模糊未看剧照").Checked(blurOn).OnClick(func() {
						d.set(func(p *settings.Settings) { p.BlurStills = !p.BlurStills })
					}).Style(
						s.Height(32), s.Padding(0, 12), s.Gap(8), s.Radius(16), s.NoShrink(true),
						s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(muted),
						fadeColors, s.Hover(s.Background(wash), s.TextColor(ink)), s.Pressed(s.Background(washDown)),
					).Children(func() {
						glyphOf(func() *mark {
							if blurOn() {
								return iconEyeOff
							}
							return iconEye
						}, 16)
						ui.Text(func() string {
							if blurOn() {
								return "未看剧照已模糊"
							}
							return "未看剧照已显示"
						}).Style(s.NoWrap(true))
					})

					// All episodes (row / grid) toggle.
					bGrid := ui.ButtonBase().Role(ui.RoleToggleButton).Label("全部剧集").Tooltip("全部剧集").Checked(gridMode.Get).OnClick(func() {
						gridMode.Set(!gridMode.Peek())
					})
					overGrid := hovering(bGrid)
					bGrid.Style(
						s.Width(32), s.Height(32), s.Radius(16), s.NoShrink(true),
						s.TextColor(muted), fadeColors,
						s.Hover(s.Background(wash), s.TextColor(ink)), s.Pressed(s.Background(washDown)),
						s.Checked(s.Background(picked), s.TextColor(ink)),
					).Children(func() {
						glyph(iconGrid, 16, overGrid)
					})

					// Prev / Next row arrows (hidden in grid mode).
					ui.Show(func() bool { return !gridMode.Get() }, func() {
						stepRow := func(dir float32) {
							sn := seasons[min(max(tab.Peek(), 0), len(seasons)-1)]
							rs := scrollFor(sn.Number)
							cardW := float32(292)
							if d.roomPeek() < 900 {
								cardW = 220
							}
							pitch := cardW + 20
							fit := max(1, int((d.roomPeek()+20)/pitch))
							step := float32(fit) * pitch
							cur := rs.X()
							if tx, _, ok := rs.Target(); ok {
								cur = tx
							}
							target := min(max(cur+dir*step, 0), rs.MaxX())
							rs.ScrollTo(target, 0, ui.Animation{Duration: foldTime, Ease: glide})
						}
						atStart := func() bool {
							sn := curSeason()
							return scrollFor(sn.Number).X() <= 1
						}
						atEnd := func() bool {
							sn := curSeason()
							rs := scrollFor(sn.Number)
							return rs.MaxX() <= 1 || rs.X() >= rs.MaxX()-1
						}
						// These scroll behind the search field in the same layer.
						drawnRoundButton("向前", iconChevronLeft, 32, dressing{dress: ghost}, func() { stepRow(-1) }).Disabled(atStart)
						drawnRoundButton("向后", iconChevronRight, 32, dressing{dress: ghost}, func() { stepRow(1) }).Disabled(atEnd)
					})
				})
			})
		})

		// Episodes body: switches directionally on season change.
		type bodyKey struct {
			tabIdx int
			stills bool
			grid   bool
			resume bool
		}
		ui.DynamicOn(func() bodyKey {
			i := min(max(tab.Get(), 0), len(seasons)-1)
			st := seasonHasStills(seasons[i], art.Get())
			return bodyKey{tabIdx: i, stills: st, grid: st && gridMode.Get(), resume: d.prefs.Get().Resume}
		}, func(k bodyKey) {
			sn := seasons[k.tabIdx]
			dir := *tabDir
			*tabDir = 0
			wrap := ui.Box().Style(s.Width(s.Fill))
			if dir != 0 {
				wrap.Style(from(dir, 0))
			}
			wrap.Children(func() {
				if len(sn.Episodes) == 0 {
					if v.waiting {
						d.pendingEpisodes()
					}
					return
				}
				switch {
				case k.stills && !k.grid:
					d.stillRow(v, sn, art, scrollFor(sn.Number), scrolledInit, fetcher, dlg)
				case k.stills && k.grid:
					d.stillGrid(v, sn, art, expandedGrid, fetcher, dlg)
				default:
					d.numberGrid(v, sn, expandedGrid, fetcher, dlg)
				}
			})
		})
	})
}

func (d *desk) stillRow(
	v *detail,
	sn app.Season,
	art *ui.Signal[*domain.Artwork],
	rs *ui.ScrollState,
	scrolledInit map[int]bool,
	fetcher *stillFetcher,
	dlg *editDialog,
) {
	cardW := func() float32 {
		if d.room() < 900 {
			return 220
		}
		return 292
	}
	// Start so that the episode before the current one is first.
	if !scrolledInit[sn.Number] {
		scrolledInit[sn.Number] = true
		if next := v.playEpisode(); next != nil {
			if curIdx := slices.IndexFunc(sn.Episodes, func(ep app.SeasonEpisode) bool {
				return ep.Local != nil && ep.Local.Episode.ID == next.ID
			}); curIdx > 1 {
				w := float32(292)
				if d.roomPeek() < 900 {
					w = 220
				}
				target := float32(curIdx-1) * (w + 20)
				d.c.Post(func() { rs.ScrollTo(target, 0) })
			}
		}
	}
	// Resizing can expose more cards without moving the first one.
	type cardRange struct{ lo, hi int }
	ui.Watch(func() cardRange {
		pitch := cardW() + 20
		first := int(rs.X() / pitch)
		visible := max(2, int(math.Ceil(float64((d.room()+20)/pitch))))
		return cardRange{first - 2, first + visible + 2}
	}, func(r, _ cardRange) {
		fetcher.fetchRange(sn.Episodes, r.lo, r.hi)
	})

	ui.DynamicOn(cardW, func(w float32) {
		ui.Row().Label(seasonTabName(sn)).TrackScroll(rs).ScrollbarAxes(false, false).Style(
			s.Overflow(s.ScrollX), s.Gap(20), s.Align(s.Start), s.Width(s.Fill), s.NoShrink(true),
			s.PaddingTop(12), s.PaddingBottom(8), s.PaddingRight(edge), s.PaddingLeft(d.edge),
		).Children(func() {
			for _, ep := range sn.Episodes {
				d.stillCard(ep, v, art, w, dlg)
			}
		})
	})
}

func (d *desk) stillGrid(
	v *detail,
	sn app.Season,
	art *ui.Signal[*domain.Artwork],
	expanded *ui.Signal[bool],
	fetcher *stillFetcher,
	dlg *editDialog,
) {
	type gridLayout struct {
		cols int
		w    float32
		open bool
	}
	ui.DynamicOn(func() gridLayout {
		room := d.room()
		cols := max(2, min(4, int((room+20)/(220+20))))
		w := float32(math.Floor(float64((room - 20*float32(cols-1)) / float32(cols))))
		return gridLayout{cols: cols, w: max(w, 160), open: expanded.Get()}
	}, func(gl gridLayout) {
		show := sn.Episodes
		if !gl.open && len(show) > folded {
			show = show[:folded]
		}
		fetcher.fetchRange(sn.Episodes, 0, len(show)+4)
		ui.Column().Style(s.PaddingLeft(d.edge), s.PaddingRight(edge), s.PaddingTop(12), s.Gap(gridGap), s.Width(s.Fill)).Children(func() {
			for rowStart := 0; rowStart < len(show); rowStart += gl.cols {
				end := min(len(show), rowStart+gl.cols)
				ui.Row().Style(s.Gap(20), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
					for i := rowStart; i < end; i++ {
						d.stillCard(show[i], v, art, gl.w, dlg)
					}
				})
			}
			moreEpisodes(len(sn.Episodes)-len(show), expanded)
		})
	})
}

func moreEpisodes(n int, expanded *ui.Signal[bool]) {
	if n > 0 {
		button(fmt.Sprintf("显示后面 %d 集", n), dressing{dress: link}, func() {
			expanded.Set(true)
		}).Style(s.AlignSelf(s.Start), s.MarginLeft(-10))
	}
}

// Playback and the versions popover are siblings. MyGo presents a button's
// descendants as its label, so a nested version picker would be unreachable.
// A single offline file needs its own tab stop for the card's context menu.
// With several files the version picker already provides one.
func (d *desk) episodeAction(ep app.SeasonEpisode, a *domain.AssetView, key any, label, sub string) ui.Element {
	if a == nil {
		action := ui.Box().Role(ui.RoleButton).AccessDisabled(true).Label(label).Description(cmp.Or(sub, "无文件")).Style(cover)
		if ep.Local != nil && len(ep.Local.Assets) == 1 {
			action.Focusable()
		}
		return action
	}
	return ui.ButtonBase().Label(label).Description(sub).Style(cover).OnClick(func() {
		d.play(app.PlayRequest{EpisodeID: ep.Local.Episode.ID}, key)
	})
}

// The two episode layouts share a caption. Keep the title on the same
// baseline even when this episode has a progress track under the caption.
func episodeCaption(action ui.Element, title, sub string, current, aired bool, progress float64) {
	caption := ui.Column().AccessHidden(true).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4)).Children(func() {
		ui.Text(title).Style(strong, cut, s.TextAlign(s.Start),
			s.When(!aired, s.FontWeight(s.Medium), s.TextColor(muted)))
		if sub != "" {
			ui.Text(sub).Style(small, cut, s.TextAlign(s.Start), s.FontFeatures("tnum"),
				s.When(current, s.FontWeight(s.Semibold), s.TextColor(accent)))
		}
		if progress > 0 {
			done(progress, 4, false).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(-6))
		}
	})
	// Keep the text out of the hit path. Both hover and keyboard focus on
	// the action can reveal the caption without covering the version picker.
	clipped := caption.Truncated()
	action.Tooltip(func() string {
		if clipped.Get() {
			return strings.TrimSpace(title + " " + sub)
		}
		return ""
	})
}

func (d *desk) stillCard(ep app.SeasonEpisode, v *detail, art *ui.Signal[*domain.Artwork], w float32, dlg *editDialog) {
	c := ui.Current()
	h := float32(math.Round(float64(w * 9 / 16)))
	look := toneOf(v.card.Series.ID)
	var a *domain.AssetView
	var resume episodeResume
	var watched bool
	var key any = heroKey{v.card.Series.ID}
	if ep.Local != nil {
		a = local(*ep.Local)
		resume = d.resumeFor(a, ep.Local.Watch)
		watched = ep.Local.Watch.Watched
		if a != nil {
			key = stillKey{a.Asset.ID, look}
		}
	}
	next := v.playEpisode()
	isCurrent := ep.Local != nil && next != nil && ep.Local.Episode.ID == next.ID
	name := episodeDisplayName(ep)
	title := episodeDisplayTitle(ep, v)
	if !ep.Aired && title == "" {
		title = "尚未播出"
	}
	line1 := name
	if title != "" {
		line1 += "　" + title
	}
	k := resume.ratio()
	sub := d.episodeSubline(ep, a, resume, v)
	accessLabel := strings.TrimSpace(name + " " + title)

	card := ui.Row().Group()
	card.Style(
		s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start),
		s.Width(w), s.Gap(12), s.NoShrink(true),
	)
	if ep.Local != nil {
		d.attachEpisodeMenu(card, *ep.Local, a, v, key, dlg)
	}
	card.Children(func() {
		action := d.episodeAction(ep, a, key, accessLabel, sub)
		// Picture container (with optional 2+2 current ring drawn outside without shifting layout).
		ui.Box().AccessHidden(true).Style(s.Width(w), s.Height(h), s.NoShrink(true)).Children(func() {
			if isCurrent {
				ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Insets(-4)).Draw(func(p *ui.Painter, r ui.Rect) {
					p.Border(r, accent, 2, 16)
					inner := ui.Rect{X: r.X + 2, Y: r.Y + 2, W: r.W - 4, H: r.H - 4}
					p.Border(inner, ground, 2, 14)
				})
			}
			picBox := ui.Box().Style(cover, s.Radius(12), s.Overflow(s.Clip), s.Background(raised), s.When(!ep.Aired, s.Opacity(0.64)))
			picBox.Children(func() {
				if a != nil {
					playerTarget(key, 12)
				}
				id := stillIDOf(ep)
				ui.DynamicOn(func() domain.Still { return id.of(art.Get()) }, func(st domain.Still) {
					if st.File == "" {
						numSize := float32(36)
						if w < 240 {
							numSize = 28
						}
						ui.Row().PassThrough(true).AccessHidden(true).Style(cover, center).Children(func() {
							ui.Text(episodeCardNumber(ep)).Style(s.FontSize(numSize), s.FontWeight(s.Bold), s.TextColor(muted), s.FontFeatures("tnum"))
						})
						return
					}
					ui.DynamicOn(c.Scale().Get, func(scale float32) {
						px := int(math.Ceil(float64(w * scale)))
						unseen := !watched && resume.at == 0
						if unseen && st.Veiled != "" {
							showImage(d.gallery.hold(picture{st.Veiled, px}), .5, fade)
						}
						// Fade the original in on reveal, but remove it immediately
						// on hiding, even if the veil has not decoded yet.
						img := d.gallery.hold(picture{st.File, px})
						ui.Show(func() bool {
							return (!unseen || !d.prefs.Get().BlurStills) && img.Get() != nil
						}, func() {
							ui.Image(func() ui.ImageSource { return img.Get() }).Fit(ui.Cover).AccessHidden(true).Style(
								cover, s.Width(s.Fill), s.Height(s.Fill), s.When(unseen, fadeOpacity, s.Enter(s.Opacity(0))))
						})
					})
				})
				if k > 0 {
					ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(44),
						ui.GradientFill(ui.LinearGradient{Angle: 180, From: onWhite.Alpha(0), To: onWhite.Alpha(0.64)}))
					done(k, 4, true).Style(s.Position(s.Absolute), s.Left(12), s.Right(12), s.Bottom(12))
				}
				if a != nil {
					ui.Row().PassThrough(true).Style(cover, center, s.Opacity(0), s.GroupHover(s.Opacity(1)), fadeOpacity).Children(func() {
						ui.Row().Style(center, s.Size(s.Px(40)), s.Radius(20), s.Background(white), s.TextColor(onWhite), s.Shadow(lift)).Children(func() {
							glyph(iconPlay, 18).Style(s.X(1))
						})
					})
				}
			})
		})

		// Text row below picture.
		ui.Row().Style(s.Gap(8), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
			episodeCaption(action, line1, sub, resume.at > 0 || isCurrent, ep.Aired, 0)
			d.episodeDownloadButton(v, ep, a)
			if ep.Local != nil && len(ep.Local.Assets) > 1 {
				d.versions(*ep.Local, key, nil)
			}
			if watched {
				glyph(iconChecked, 16).Style(s.TextColor(muted), s.MarginTop(2))
			}
		})
	})
}

const episodeRowHeight = 72

func (d *desk) numberColumns() int {
	switch room := d.room(); {
	case room < 900:
		return 2
	case room < 1060:
		return 3
	default:
		return 4
	}
}

// Reserve the first rows while the episode list is missing. Otherwise
// the rating controls briefly take the place of the episode cards.
func (d *desk) pendingEpisodes() {
	ui.Column().Busy(true).Style(s.PaddingLeft(d.edge), s.PaddingRight(edge), s.PaddingTop(12), s.Gap(12), s.Width(s.Fill)).Children(func() {
		ui.DynamicOn(d.numberColumns, func(cols int) {
			for range 2 {
				ui.Row().AccessHidden(true).Style(s.Gap(12), s.Width(s.Fill)).Children(func() {
					for range cols {
						ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(episodeRowHeight),
							s.Radius(16), s.Background(surface.Alpha(.52)), s.Padding(0, 16), s.Gap(10), s.Justify(s.Center)).Children(func() {
							showBar(s.Percent(65), 12)
							showBar(s.Percent(40), 10)
						})
					}
				})
			}
		})
		ui.Text("正在获取剧集…").Role(ui.RoleStatus).Style(small)
	})
}

func (d *desk) numberGrid(
	v *detail,
	sn app.Season,
	expanded *ui.Signal[bool],
	fetcher *stillFetcher,
	dlg *editDialog,
) {
	type gridLayout struct {
		cols int
		open bool
	}
	ui.DynamicOn(func() gridLayout {
		return gridLayout{cols: d.numberColumns(), open: expanded.Get()}
	}, func(gl gridLayout) {
		show := sn.Episodes
		if !gl.open && len(show) > folded {
			show = show[:folded]
		}
		// Still attempt lazy still fetch for the first visible cards when artwork is online.
		fetcher.fetchRange(sn.Episodes, 0, min(len(show), 8))
		ui.Column().Style(s.PaddingLeft(d.edge), s.PaddingRight(edge), s.PaddingTop(12), s.Gap(12), s.Width(s.Fill)).Children(func() {
			for rowStart := 0; rowStart < len(show); rowStart += gl.cols {
				end := min(len(show), rowStart+gl.cols)
				ui.Row().Style(s.Gap(12), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
					for i := rowStart; i < end; i++ {
						d.numberCard(show[i], v, dlg)
					}
					for pad := end - rowStart; pad < gl.cols; pad++ {
						ui.Box().Style(s.Grow(1), s.Basis(0), s.MinWidth(0))
					}
				})
			}
			moreEpisodes(len(sn.Episodes)-len(show), expanded)
		})
	})
}

func (d *desk) numberCard(ep app.SeasonEpisode, v *detail, dlg *editDialog) {
	look := toneOf(v.card.Series.ID)
	var a *domain.AssetView
	var resume episodeResume
	var watched bool
	var key any = heroKey{v.card.Series.ID}
	if ep.Local != nil {
		a = local(*ep.Local)
		resume = d.resumeFor(a, ep.Local.Watch)
		watched = ep.Local.Watch.Watched
		if a != nil {
			key = stillKey{a.Asset.ID, look}
		}
	}
	next := v.playEpisode()
	isCurrent := ep.Local != nil && next != nil && ep.Local.Episode.ID == next.ID
	name := episodeDisplayName(ep)
	title := episodeDisplayTitle(ep, v)
	line1 := title
	if line1 == "" {
		if !ep.Aired {
			line1 = "尚未播出"
		} else {
			line1 = name
		}
	}
	k := resume.ratio()
	sub := d.episodeSubline(ep, a, resume, v)
	accessLabel := strings.TrimSpace(name + " " + title)

	card := ui.Row().Group()
	card.Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(episodeRowHeight),
		s.Radius(16), s.Padding(0, 16),
		s.Gap(12), s.Justify(s.Start), s.Align(s.Center),
	)
	// Keep the episode identifier intact at the narrow end of each grid
	// breakpoint. Only the secondary control and its spacing need to shrink.
	var compact func() bool
	if ep.Local != nil && len(ep.Local.Assets) > 1 {
		size := card.Size()
		compact = func() bool { return size.Get().Width < 304 }
		card.Style(s.When(compact, s.Padding(0, 12), s.Gap(8)))
	}
	if ep.Local != nil {
		d.attachEpisodeMenu(card, *ep.Local, a, v, key, dlg)
	}
	card.Children(func() {
		action := d.episodeAction(ep, a, key, accessLabel, sub).Style(
			s.Radius(16), s.Background(surface.Alpha(0.52)),
			s.When(a != nil, s.Background(surface), fadeColors, s.Hover(s.Background(raised)), s.Pressed(s.Background(raisedUp))),
		)
		// A file with no title already says "第 n 集" in its caption.
		playMark := title == "" && ep.Aired
		left := ui.Box().AccessHidden(true).Style(s.MinWidth(40), s.Height(40), s.NoShrink(true),
			s.Radius(20), s.TextColor(muted), s.When(playMark, s.Background(wash)),
			s.When(isCurrent, s.Background(accent), s.TextColor(onAccent)))
		left.Children(func() {
			if a != nil {
				playerTarget(key, 20)
			}
			ui.Row().PassThrough(true).Style(center, s.Height(s.Fill), s.When(a != nil, fadeOpacity, s.GroupHover(s.Opacity(0)))).Children(func() {
				switch {
				case playMark && a != nil:
					glyph(iconPlay, 18).Style(s.X(1))
				case playMark:
					glyph(iconFilm, 18)
				default:
					n := episodeCardNumber(ep)
					ui.Text(n).Style(s.FontSize(20), s.When(len(n) > 2, s.FontSize(16)), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.NoWrap(true))
				}
			})
			if a != nil {
				ui.Row().PassThrough(true).Style(cover, center, s.Radius(20), s.Background(heroFill), s.TextColor(heroInk),
					s.Opacity(0), s.GroupHover(s.Opacity(1)), fadeOpacity).Children(func() {
					glyph(iconPlay, 18).Style(s.X(1))
				})
			}
		})
		episodeCaption(action, line1, sub, resume.at > 0 || isCurrent, ep.Aired, k)
		d.episodeDownloadButton(v, ep, a)
		if ep.Local != nil && len(ep.Local.Assets) > 1 {
			d.versions(*ep.Local, key, compact)
		}
		if watched {
			glyph(iconChecked, 16).Style(s.TextColor(muted))
		}
	})
}

func (d *desk) attachEpisodeMenu(row ui.Element, e domain.EpisodeView, a *domain.AssetView, v *detail, key any, dlg *editDialog) {
	id := e.Episode.ID
	row.ContextMenu(func(m *ui.Menu) {
		m.Item("从头播放").Disabled(a == nil).OnClick(func() { d.play(app.PlayRequest{EpisodeID: id, StartOver: true}, key) })
		if e.Watch.Watched {
			m.Item("标记为未看").OnClick(func() { d.watched(false, id) })
		} else {
			m.Item("标记为看过").OnClick(func() { d.watched(true, id) })
			m.Item("标记到本集为看过").OnClick(func() {
				var ids []domain.EpisodeID
				for _, x := range v.eps {
					if !x.Episode.Kind.Extra() && !x.Watch.Watched {
						ids = append(ids, x.Episode.ID)
					}
					if x.Episode.ID == id {
						break
					}
				}
				d.watched(true, ids...)
			})
		}
		if len(e.Assets) > 0 {
			m.Separator()
			m.Item("更正识别…").OnClick(func() { dlg.openCorrect(v, e) })
			if a != nil {
				m.Item("在访达中显示").OnClick(func() { d.Reveal(a.Path) })
			}
		}
	})
}
