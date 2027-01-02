package desktop

import (
	"context"
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/schedule"
)

func (d *desk) home() {
	d.followAhead()
	// With all watched, the page is about what comes next. That is known soon
	// after the library, which would show something else for an instant.
	hold := ui.NewSignal(!d.front.opened && d.prefs.Peek().Schedule)
	if hold.Peek() {
		ui.OnCleanup(d.c.After(300*time.Millisecond, func() { hold.Set(false) }))
	}
	type state struct{ loaded, roots, items, busy, gone, hidden bool }
	ui.DynamicOn(func() state {
		v := d.shelf.Get()
		if v == nil || len(v.next) == 0 && len(v.cards) > 0 && hold.Get() && d.front.ahead.Get() == nil {
			return state{}
		}
		st := state{loaded: true, roots: len(v.roots) > 0, items: len(v.cards)+len(v.pending) > 0}
		st.hidden = len(v.hidden) > 0 && len(v.hidden) == len(v.cards) && len(v.pending) == 0 && len(v.next) == 0
		st.gone = st.roots && len(v.offline()) == len(v.roots)
		st.busy = !st.items && d.scan.Get() != nil
		return st
	}, func(v state) {
		switch {
		case !v.loaded:
		case !v.roots:
			d.addFirst()
		case v.busy:
			d.firstScan()
		case v.gone:
			d.allGone()
		case v.hidden:
			d.blankPage(blank{duo(duoFilm, 48), "番剧已隐藏", "", func() {
				plainButton("显示搁置和抛弃", nil, func() { d.showHidden.Set(true); d.open(route{page: pageLibrary}) })
			}})
		case !v.items:
			d.nothingFound()
		default:
			d.homePage()
		}
	})
}

// firstScan stands where the series will be, until the first are found.
func (d *desk) firstScan() {
	d.blankPage(blank{duo(duoFolder, 48), "正在扫描", "", func() {
		ui.Column().Style(s.Align(s.Center), s.Gap(20), s.MarginTop(-14)).Children(func() {
			ui.Text(func() string {
				if v := d.scan.Get(); v != nil {
					return fmt.Sprintf("已处理 %d / 已发现 %d", v.done, v.discovered)
				}
				return ""
			}).Style(s.FontSize(14), s.FixedLineHeight(22), s.TextColor(muted), s.FontFeatures("tnum"))
			progress(d.scanned, 4, wash).Style(s.Width(240))
		})
	}})
}

// allGone is a library of which no disk is connected.
func (d *desk) allGone() {
	d.blankPage(blank{duo(duoDrive, 48), "硬盘未连接", "连接后重新扫描", func() {
		accentButton("重新扫描", nil, d.rescan).Disabled(func() bool { return d.scan.Get() != nil })
		button("添加文件夹", dressing{dress: secondary, size: medium36}, func() { d.addFolder(d.PickFolder()) })
	}})
}

// homePage is one large scene, a row to choose another from, and shelves.
func (d *desk) homePage() {
	d.matchWeek() // the week may have turned since
	leads := ui.NewMemoFunc(d.leads, func(a, b []lead) bool { return equalLeads(a, b) })
	chosen := ui.NewMemo(func() lead {
		v, _ := chosenLead(leads.Get(), d.front.order, d.front.at.Get())
		return v
	})
	ui.WatchFunc(leads.Get, func(list, _ []lead) {
		if v, ok := chosenLead(list, d.front.order, d.front.at.Peek()); ok {
			d.front.order = leadKeys(list)
			d.front.at.Set(v.key)
		}
	}, equalLeads)
	d.followArt(func() []artNeed {
		var out []artNeed
		for _, v := range leads.Get() {
			n := artNeed{series: v.key.series}
			if v.kind == leadStarted {
				n.episode = v.episode
			}
			out = append(out, n)
		}
		return out
	})
	ui.For(leads, func(v lead) leadKey { return v.key }, d.followLook)
	d.holdScenes(leads.Get)
	ui.Watch(func() bool { return d.nightly(chosen.Get()) }, func(on, _ bool) { d.front.night.Set(on) })
	ui.OnCleanup(func() { d.front.night.Set(false) })

	// Everything comes in once; the text also on the way back from a series.
	coming, back := !d.front.opened, d.front.back
	d.front.opened, d.front.back = true, false
	in := func() s.Attr {
		switch {
		case coming:
			return arriving(0, 8, 0)
		case back:
			return arriving(-16, 0, 0)
		}
		return s.Of()
	}

	// Without a second one there is nothing to choose.
	row := func() bool { return len(leads.Get()) > 1 || len(d.shelf.Get().pending) > 0 }
	sizes := ui.NewMemo(func() sceneSizes { return sceneOf(d.heroMetrics(), row()) })
	ui.ScrollView().TrackScroll(d.scroll("home")).Style(cover).Children(func() {
		ui.DynamicOn(func() bool { return len(leads.Get()) > 0 }, func(any bool) {
			if !any {
				ui.Box().Style(s.PaddingTop(pageTop)).Children(func() { d.leadRow(leads, chosen, sizes, s.Of()) })
				return
			}
			ui.Box().Style(s.Width(s.Fill), s.NoShrink(true), s.Height(func() s.Length { return s.Px(sizes.Get().high) })).Children(func() {
				type subject struct {
					key   leadKey
					cover string // can come later than the series
				}
				ui.DynamicOn(func() subject { v := chosen.Get(); return subject{v.key, v.cover} }, func(subject) { d.sceneBackdrop(ui.Untrack(chosen.Get), coming, sizes) })
				d.sceneWords(leads, chosen, sizes, in)
				ui.Show(row, func() {
					d.leadHeading(leads, sizes)
					d.leadRow(leads, chosen, sizes, s.Of(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(func() s.Length { return s.Px(sizes.Get().row) }), in()))
				})
				d.metadataStrip(pageTop, func() float32 {
					z := sizes.Get()
					return min(z.areaW*.6, z.coverLeft-d.edge()-16)
				})
			})
		})
		ui.Column().Style(s.PaddingLeft(d.left), s.X(d.drift), s.PaddingTop(func() float32 {
			if sizes.Get().small {
				return 12
			}
			return 18
		}), s.PaddingBottom(48)).Children(func() {
			ui.Column().Style(s.Width(func() s.Length { return s.Px(d.room()) }), s.Gap(18), in()).Children(func() { d.homeShelves(leads, row) })
		})
	})
	coming, back = false, false
}

func equalLeads(a, b []lead) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// holdScenes keeps the pictures of the first leads read, so that choosing one
// goes from picture to picture.
func (d *desk) holdScenes(leads func() []lead) {
	c := ui.Current()
	type scene struct {
		file string
		side int
	}
	ui.For(func() []scene {
		var out []scene
		side := wideSide(d.heroMetrics(), c.Scale().Get())
		for _, v := range leads() {
			if v.key.series != 0 && len(out) < 6 {
				if file := d.artOf(v.key.series).Backdrop; file != "" {
					out = append(out, scene{file, side})
				}
			}
		}
		return out
	}, func(v scene) scene { return v }, func(v scene) { d.gallery.hold(picture{v.file, v.side}) })
}

// sceneWords changes the text over the picture. What is chosen further on in
// the row comes from the right, what stands before from the left.
func (d *desk) sceneWords(leads *ui.Memo[[]lead], chosen *ui.Memo[lead], sizes *ui.Memo[sceneSizes], in func() s.Attr) {
	c := ui.Current()
	last := -1
	ui.DynamicOn(func() leadKey { return chosen.Get().key }, func(k leadKey) {
		at := indexOf(ui.Untrack(leads.Get), k)
		come := in()
		if last >= 0 {
			way := float32(16)
			if at < last {
				way = -way
			}
			come = from(way, 0)
		}
		last = at
		ui.Themed(func() *ui.Theme { return d.pageTheme(c.Theme().Dark || d.nightly(chosen.Get()), d.shades.Get()) }).Style(
			s.Position(s.Absolute), s.Left(func() s.Length { return s.Px(d.edge()) }), s.Top(0), s.Background(s.Transparent),
			s.Width(func() s.Length {
				z := sizes.Get()
				w := min(z.text, d.room())
				if v := chosen.Get(); v.cover != "" && d.artOf(v.key.series).Backdrop == "" {
					w = min(w, max(200, z.coverLeft-d.edge()-24))
				}
				return s.Px(w)
			}),
			s.Height(func() s.Length { return s.Px(sizes.Get().bottom) }), s.Direction(s.Vertical), s.Justify(s.End), s.Align(s.Start), come,
		).Children(func() {
			type words struct {
				lead
				small bool
			}
			ui.DynamicOn(func() words { return words{chosen.Get(), sizes.Get().small} }, func(v words) {
				if v.key == k {
					ui.Column().Style(s.Align(s.Start), s.Width(s.Fill)).Children(func() { d.sceneText(v.lead, v.small, sizes) })
				}
			})
		})
	})
}

func indexOf(list []lead, k leadKey) int {
	for i, v := range list {
		if v.key == k {
			return i
		}
	}
	return -1
}

func leadShelf(list []lead) string {
	if len(list) > 0 {
		switch list[0].kind {
		case leadWaiting:
			return "等更新"
		case leadAdded:
			return "最近添加"
		case leadSeen:
			return "看过的番剧"
		}
	}
	return "接着看"
}

// When another card is off screen, the chevrons page by whole cards.
// Looking further along the row never changes what is playing or selected.
func (d *desk) leadHeading(leads *ui.Memo[[]lead], sizes *ui.Memo[sceneSizes]) {
	rs, c := d.scroll("home/leads"), ui.Current()
	vertical := d.scroll("home")
	// Native chevrons otherwise float over the search field as the heading scrolls.
	behindBar := func() bool { return sizes.Get().row-34-vertical.Y() < barTop+barHeight }
	ui.Themed(func() *ui.Theme {
		return d.pageTheme(c.Theme().Dark || d.front.night.Get(), d.shades.Get())
	}).Style(s.Background(s.Transparent), s.Direction(s.Horizontal), s.Align(s.Center),
		s.Position(s.Absolute), s.Left(func() s.Length { return s.Px(d.edge()) }), s.Right(edge-6), s.Top(func() s.Length { return s.Px(sizes.Get().row - 34) }), s.Height(32), s.Gap(4), s.Invisible(behindBar)).Children(func() {
		ui.Text(func() string { return leadShelf(leads.Get()) }).Role(ui.RoleHeading).Style(h2, s.Grow(1))
		ui.Show(func() bool { return rs.MaxX() > 1 }, func() {
			step := func(dir float32) {
				z := sizes.Peek()
				pitch := z.cardW + z.gap
				n := max(1, float32(math.Floor(float64((ui.Untrack(d.room)+z.gap)/pitch))))
				x, _, moving := rs.Target()
				if !moving {
					x = rs.X()
				}
				to := float32(math.Round(float64(x/pitch))) + dir*n
				rs.ScrollTo(min(max(0, to*pitch), rs.MaxX()), 0, ui.Animation{Duration: openTime, Ease: glide})
			}
			prev := iconButton("向前", iconChevronLeft, 32, func() { step(-1) })
			next := iconButton("向后", iconChevronRight, 32, func() { step(1) })
			first := func() bool { return rs.X() < 1 }
			last := func() bool { return rs.X() >= rs.MaxX()-1 }
			// A disabled button loses focus. Keep keyboard paging available
			// in the other direction when the row reaches an end.
			ui.Watch(func() [2]bool { return [2]bool{first(), last()} }, func(edge, _ [2]bool) {
				if edge[0] && prev.FocusVisible() {
					next.Focus()
				} else if edge[1] && next.FocusVisible() {
					prev.Focus()
				}
			})
			prev.Disabled(first)
			next.Disabled(last)
		})
	})
}

// leadRow is where another series is chosen. It scrolls sideways across the
// whole window, so that what leaves at the left passes under the sidebar.
func (d *desk) leadRow(leads *ui.Memo[[]lead], chosen *ui.Memo[lead], sizes *ui.Memo[sceneSizes], place s.Attr) {
	const above = 10
	label := func() string { return leadShelf(leads.Get()) }
	rs := d.scroll("home/leads")
	ui.DynamicOn(func() [3]float32 { z := sizes.Get(); return [3]float32{z.cardW, z.cardH, z.gap} }, func(z [3]float32) {
		w, h, gap := z[0], z[1], z[2]
		ui.Row().TrackScroll(rs).ScrollbarAxes(false, false).Style(
			s.Overflow(s.ScrollX), s.Align(s.Start), s.Width(s.Fill), s.NoShrink(true), s.PaddingTop(above), s.PaddingBottom(12), s.PaddingRight(edge), s.PaddingLeft(d.edge), place,
		).Children(func() {
			follow := func(card ui.Element, index func() int) {
				keepCardVisible(card, func() cardSpan {
					return cardSpan{rs, ui.Horizontal, float32(index()) * (w + gap), w, d.room()}
				}, func() cardSpan {
					top := sizes.Get().row
					if len(leads.Get()) == 0 {
						top = pageTop
					}
					return cardSpan{d.scroll("home"), ui.Vertical, top + above - pageTop, h + 48, d.c.Size().Get().Height - pageTop}
				})
			}
			// One chosen while it stands half outside comes in whole.
			ui.Watch(func() int { return max(0, indexOf(leads.Get(), chosen.Get().key)) }, func(at, _ int) {
				x := float32(at) * (w + gap)
				if to := min(max(rs.X(), x+w-ui.Untrack(d.room)), x); to != rs.X() {
					rs.ScrollTo(to, 0, ui.Animation{Duration: openTime, Ease: glide})
				}
			})
			ui.Row().Style(s.Gap(gap), s.Align(s.Start), s.NoShrink(true)).Children(func() {
				ui.Row().Role(ui.RoleRadioGroup).Label(label).FocusGroup(ui.Horizontal).Style(s.Gap(gap), s.Align(s.Start), s.NoShrink(true)).Children(func() {
					ui.For(leads, func(v lead) leadKey { return v.key }, func(v lead) {
						follow(d.leadCard(v, chosen, w, h), func() int { return indexOf(leads.Get(), v.key) })
					})
				})
				ui.Show(func() bool { return len(d.shelf.Get().pending) > 0 }, func() {
					follow(d.pendingCard(w, h), func() int { return len(leads.Get()) })
				})
				ui.Show(func() bool { return len(leads.Get()) > 0 }, func() {
					at := ui.AnimateTo(func() float32 { return float32(max(0, indexOf(leads.Get(), chosen.Get().key))) * (w + gap) }, slide)
					ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Left(-5), s.Top(-5), s.Width(w+10), s.Height(h+10), s.X(at.Get)).Draw(func(p *ui.Painter, r ui.Rect) {
						p.Border(r, p.Theme().Resolve(ink), 2, 17)
						p.Border(ui.Rect{X: r.X + 2, Y: r.Y + 2, W: r.W - 4, H: r.H - 4}, p.Theme().Resolve(ground), 3, 15)
					})
				})
			})
		})
	})
}

// leadCard chooses its series, and plays it when it is chosen already.
func (d *desk) leadCard(v lead, chosen *ui.Memo[lead], w, h float32) ui.Element {
	on := func() bool { return chosen.Get().key == v.key }
	name := v.title
	if v.name != "" {
		name += "，" + v.name
	}
	card := ui.ButtonBase().Group().Role(ui.RoleRadio).Checked(on).Label(name).OnClick(func() {
		if chosen.Peek().key != v.key {
			d.front.at.Set(v.key)
		} else if v.plays() {
			d.play(v.request(), v.origin())
		}
	})
	card.ContextMenu(func(m *ui.Menu) {
		if v.key.series != 0 {
			m.Item("打开番剧页").OnClick(func() { d.openSeries(v.key.series, "") })
			m.Separator()
		}
		var actions actionMenu
		d.leadMenu(&actions, v)
		actions.appendTo(m)
	})
	card.Style(s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start), s.Width(w), s.NoShrink(true), s.Radius(12), settle).Children(func() {
		ui.Box().Style(s.Width(w), s.Height(h), s.NoShrink(true), s.Radius(12), s.Shadow(rest), raise, s.Dynamic(func() s.Attr {
			if on() {
				return s.Of()
			}
			return s.GroupHover(s.Shadow(lift), s.Y(-3))
		})).Children(func() {
			ui.Box().Style(cover, s.Radius(12), s.Overflow(s.Clip), s.Background(ground)).Children(func() { d.leadPicture(v, w, h) })
			ui.Show(func() bool { return on() && v.plays() }, func() { playHint() })
		})
		tint, weight := muted, s.Regular
		if v.kind == leadNew && !v.away {
			tint, weight = accent, s.Semibold
		}
		ui.Text(v.title).Style(strong, cut, s.MarginTop(8), s.TextAlign(s.Start)).TooltipTruncated()
		ui.Text(v.note).Style(small, cut, s.FontFeatures("tnum"), s.TextAlign(s.Start), s.TextColor(tint), s.FontWeight(weight), s.MarginTop(2)).TooltipTruncated()
	})
	return card
}

// leadPicture is the still of an episode half watched, else the wide picture of
// the series, else its cover. A still of what was not begun would tell too much.
func (d *desk) leadPicture(v lead, w, h float32) {
	c, id := ui.Current(), v.key.series
	type source struct {
		file   string
		scale  float32
		cover  coverLook
		covers bool
	}
	ui.DynamicOn(func() source {
		if id == 0 {
			return source{}
		}
		out := source{scale: c.Scale().Get()}
		art := d.artOf(id)
		if v.kind == leadStarted {
			out.file = art.Stills[v.episode].File
		}
		if out.file == "" {
			out.file = art.Backdrop
		}
		if out.file == "" && v.cover != "" {
			out.covers, out.cover = true, d.sceneLook(id).cover.Get()
		}
		return out
	}, func(src source) {
		dim := s.Of()
		if v.away {
			dim = s.Opacity(0.42)
		}
		ui.Box().PassThrough(true).Style(cover, dim).Children(func() {
			switch {
			case src.file != "":
				d.gallery.illustrated(picture{src.file, int(math.Ceil(float64(w * src.scale)))}, stillPrint(v.tone()), fade)
			case src.covers:
				live(ui.Box().Style(cover), func() { c.Theme() }, func(p *ui.Painter, r ui.Rect) { p.FillGradient(r, src.cover.gradient(p.Theme().Dark, 90), 0) })
				high := float32(math.Round(float64(h * 0.83)))
				wide := float32(math.Round(float64(high * 2 / 3)))
				ui.Row().Style(cover, center).Children(func() {
					d.art(v.tone(), v.cover, wide, high).Style(s.Width(wide), s.Height(high), s.Radius(6), s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.3)}))
				})
			default:
				d.gallery.scenery(stillPrint(v.tone()))
			}
		})
		if v.progress > 0 && !v.away {
			ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(44),
				ui.GradientFill(ui.LinearGradient{Angle: 180, From: s.RGBA(0, 0, 0, 0), To: s.RGBA(0, 0, 0, 0.5)}))
			done(v.progress, 4, true).Style(s.Position(s.Absolute), s.Left(12), s.Right(12), s.Bottom(10))
		}
		if v.away {
			glyph(iconUnplugged, 18).Style(s.Position(s.Absolute), s.Left(12), s.Top(12), s.TextColor(ink))
		}
	})
}

func (d *desk) pendingCard(w, h float32) ui.Element {
	text := func() string { return plural(len(d.shelf.Get().pending), "个文件待确认") }
	return ui.ButtonBase().Label(text).OnClick(func() { d.open(route{page: pagePending}) }).Style(
		s.Direction(s.Vertical), s.Align(s.Start), s.Justify(s.SpaceBetween), s.Width(w), s.Height(h), s.Radius(12), s.Padding(14), s.NoShrink(true),
		s.Background(raised), raise, settle, s.Hover(s.Shadow(lift), s.Y(-3)),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill)).Children(func() { glyph(iconQuestion, 22).Style(s.TextColor(accent)) })
		ui.Text(text).Style(strong)
	})
}

// playHint shows over a card while it is hovered or holds the focus.
func playHint() {
	ui.Row().PassThrough(true).Style(cover, center, s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)),
		ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: hoverTime}})).Children(func() {
		ui.Row().Style(s.Height(40), s.Width(40), s.Radius(20), s.Background(white), s.TextColor(onWhite), s.Justify(s.Center), s.Shadow(lift)).Children(func() {
			glyph(iconPlay, 18)
		})
	})
}

func (d *desk) watched(on bool, ids ...domain.EpisodeID) {
	d.watchedFor(d.account.Peek().me.ID, on, ids...)
}

func (d *desk) watchedFor(owner int, on bool, ids ...domain.EpisodeID) {
	if d.account.Peek().me.ID != owner {
		return
	}
	d.change("mark watched", func(ctx context.Context) error {
		ctx = app.ForAccount(ctx, owner)
		for _, id := range ids {
			if err := d.App.SetWatched(ctx, id, on); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *desk) openEntry(w *week, e schedule.Entry) {
	if id := w.owned[e.ID]; id != 0 {
		d.openSeries(id, "")
	} else if d.prefs.Peek().Schedule {
		d.openListed(e)
	}
}
