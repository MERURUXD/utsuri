package desktop

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/schedule"
)

func (d *desk) home() {
	type state struct{ loaded, roots, cards bool }
	ui.DynamicOn(func() state {
		v := d.shelf.Get()
		if v == nil {
			return state{}
		}
		return state{true, len(v.roots) > 0, len(v.cards)+len(v.pending) > 0}
	}, func(v state) {
		switch {
		case !v.loaded:
		case !v.roots:
			d.addFirst()
		case !v.cards:
			d.nothingFound()
		default:
			d.homeShelves()
		}
	})
}

// backdrop colors the top of a page and runs into the ground.
func (d *desk) backdrop(t tone, key any, height float32) {
	ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(height), s.Background(t.color()), carry(key, false)).Children(func() {
		ui.Box().Style(cover, ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{{Color: groundUp, At: 0}, {Color: ground, At: 1}}}))
	})
}

func (d *desk) homeShelves() {
	ui.ScrollView().TrackScroll(d.scroll("home")).Style(cover).Children(func() {
		ui.DynamicOn(d.shelf.Get, func(v *shelf) {
			ui.Column().Style(s.PaddingBottom(48)).Children(func() {
				rest := v.resume
				if len(rest) > 0 && rest[0].Series != nil {
					d.hero(rest[0])
					rest = rest[1:]
				} else if len(v.added) > 0 {
					d.firstHero(v.added[0])
				} else {
					ui.Box().Style(s.Height(pageTop))
				}
				if len(rest) > 0 || len(v.pending) > 0 {
					d.shelfRow("继续观看", 14, func() {
						for _, it := range rest {
							d.continueCard(it)
						}
						if len(v.pending) > 0 {
							d.pendingCard(v.pending[0], len(v.pending))
						}
					})
				}
				ui.Show(func() bool { w := d.week.Get(); return w != nil && !w.FetchedAt.IsZero() }, d.homeWeek)
				var unseen, liked []domain.SeriesCard
				for _, c := range v.added {
					if c.Watched == 0 && c.LastWatchedAt == nil {
						unseen = append(unseen, c)
					}
				}
				for _, c := range v.cards {
					if c.Series.Favorite {
						liked = append(liked, c)
					}
				}
				d.posters("最近添加", v.added, route{page: pageLibrary})
				if len(unseen) < len(v.added) {
					d.posters("未看", unseen, route{page: pageLibrary, filter: domain.FilterUnwatched})
				}
				d.posters("收藏", liked, route{page: pageLibrary, filter: domain.FilterFavorite})
			})
		})
	})
}

func (d *desk) heroText(v *domain.Series, kicker, sub string, buttons func(), more func()) {
	d.backdrop(toneOf(v.ID), heroKey{v.ID}, heroH)
	k := func() float32 { return min(max(d.c.Size().Get().Width/1920, 0.6), 1.25) }
	ui.Column().Style(
		s.PaddingLeft(func() float32 { return d.edge() + 24*k() }), s.PaddingTop(func() float32 { return max(92, 112*k()) + d.stripSpace() }), s.PaddingRight(edge), s.PaddingBottom(34), s.Align(s.Start),
	).Children(func() {
		d.metadataStrip(pageTop)
		ui.Text(kicker).Style(s.FontSize(16), s.FontWeight(s.Medium), s.TextColor(soft), s.FixedLineHeight(24))
		ui.Text(v.Title).Role(ui.RoleHeading).Style(
			s.FontSize(func() float32 { return max(34, 64*k()) }), s.FontWeight(s.Bold), s.TextColor(heroFill), s.LineHeight(1.26), s.LetterSpacing(1),
			s.MarginTop(6), s.MaxLines(2), s.MaxWidth(func() s.Length { return s.Px(d.c.Size().Get().Width * 0.62) }))
		if sub != "" {
			ui.Text(sub).Style(s.FontSize(19), s.TextColor(soft), s.FixedLineHeight(30), s.MarginTop(6), s.MaxLines(1), s.MaxWidth(func() s.Length { return s.Px(d.c.Size().Get().Width * 0.5) }))
		}
		ui.Row().Style(s.Gap(6), s.MarginTop(24)).Children(buttons)
		if more != nil {
			more()
		}
	})
}

func (d *desk) hero(it domain.ContinueItem) {
	kicker, sub := "", ""
	if it.Episode != nil {
		name := episodeName(*it.Episode)
		if it.Resume > 0 {
			kicker = lastSeen(time.Now(), it.LastSeen) + "看到" + name
		} else {
			kicker = "接着看" + name
		}
		sub = it.Episode.Title
	}
	total := duration(it.Asset)
	if it.Resume > 0 && total > it.Resume {
		if sub != "" {
			sub += "，"
		}
		sub += "还剩" + spaced(total-it.Resume)
	}
	d.heroText(it.Series, kicker, sub, func() {
		label := "继续播放"
		if it.Resume == 0 {
			label = "播放下一集"
		}
		heroButton(label, iconPlay, true, func() { d.play(continueRequest(it), heroKey{it.Series.ID}) }).Disabled(it.Asset.Path == "")
		ui.Box().Style(s.Width(4))
		iconButton("选集", iconList, 48, func() { d.openSeries(it.Series.ID, "") })
		more := iconButton("更多", iconMore, 48, nil)
		more.PopoverMenuButton(func(m *ui.Menu) {
			m.Item("从头播放").Disabled(it.Asset.Path == "").OnClick(func() {
				r := continueRequest(it)
				r.StartOver = true
				d.play(r, heroKey{it.Series.ID})
			})
			if it.Episode != nil {
				m.Item("标记为看过").OnClick(func() { d.watched(true, it.Episode.ID) })
			}
			if it.Asset.Path != "" {
				m.Separator()
				m.Item("在访达中显示").OnClick(func() { d.Reveal(it.Asset.Path) })
			}
		})
	}, func() {
		if it.Asset.Path == "" {
			ui.Text("硬盘未连接").Style(s.FontSize(14), s.TextColor(soft), s.MarginTop(16))
			return
		}
		if it.Resume > 0 && total > 0 {
			ui.Row().Style(s.Gap(12), s.MarginTop(20), s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(heroFill)).Children(func() {
				ui.Text(clock(it.Resume))
				done(it.Resume.Seconds()/total.Seconds(), 5, false).Style(s.Width(302))
				ui.Text(clock(total))
			})
		}
	})
}

func (d *desk) firstHero(c domain.SeriesCard) {
	d.heroText(&c.Series, "新添加", fmt.Sprintf("全 %d 集", c.Episodes), func() {
		heroButton("开始播放", iconPlay, true, func() { d.play(app.PlayRequest{SeriesID: c.Series.ID}, heroKey{c.Series.ID}) }).Disabled(c.Playable == 0)
		iconButton("选集", iconList, 48, func() { d.openSeries(c.Series.ID, "") })
	}, nil)
}

func duration(a domain.AssetView) time.Duration {
	if a.Progress != nil && a.Progress.Duration > 0 {
		return a.Progress.Duration
	}
	return a.Asset.Info.Duration
}

func continueRequest(it domain.ContinueItem) app.PlayRequest {
	if it.Episode != nil {
		return app.PlayRequest{EpisodeID: it.Episode.ID, AssetID: it.Asset.Asset.ID}
	}
	return app.PlayRequest{Path: it.Asset.Path}
}

func (d *desk) watched(on bool, ids ...domain.EpisodeID) {
	d.change("mark watched", func(ctx context.Context) error {
		for _, id := range ids {
			if err := d.App.SetWatched(ctx, id, on); err != nil {
				return err
			}
		}
		return nil
	})
}

// shelfRow scrolls sideways across the whole window, so that what leaves at
// the left passes under the sidebar.
func (d *desk) shelfRow(label string, gap float32, fn func()) {
	ui.Row().Label(label).TrackScroll(d.scroll("home/"+label)).ScrollbarAxes(false, false).Style(
		s.Overflow(s.ScrollX), s.Gap(gap), s.Align(s.Start), s.Width(s.Fill), s.NoShrink(true),
		s.PaddingTop(10), s.PaddingBottom(26), s.PaddingRight(edge), s.PaddingLeft(d.edge),
	).Children(fn)
}

func (d *desk) head(title string, more string, do func()) {
	ui.Row().Style(s.PaddingLeft(d.edge), s.PaddingRight(edge), s.MarginTop(6)).Children(func() {
		ui.Text(title).Role(ui.RoleHeading).Style(h2, s.Grow(1))
		if more != "" {
			button(more, dressing{dress: link, trail: iconChevronRight}, do)
		}
	})
}

func (d *desk) continueCard(it domain.ContinueItem) {
	title, sub := it.Asset.Asset.OriginalName, "待确认"
	look := tone(0)
	if it.Series != nil {
		title, look = it.Series.Title, toneOf(it.Series.ID)
		sub = ""
		if it.Episode != nil {
			sub = episodeName(*it.Episode)
		}
	}
	total := duration(it.Asset)
	switch {
	case it.Asset.Path == "":
		sub += "，硬盘未连接"
	case it.Resume > 0 && total > it.Resume:
		sub += "，还剩" + spaced(total-it.Resume)
	case it.Series != nil:
		sub += "，下一集"
	}
	key := stillKey{it.Asset.Asset.ID, look}
	card := ui.ButtonBase().Group().Label(title + " " + sub).OnClick(func() { d.play(continueRequest(it), key) }).Disabled(it.Asset.Path == "")
	card.Style(s.Width(cardW), s.Height(cardH), s.Radius(16), s.Overflow(s.Clip), s.NoShrink(true), s.Shadow(rest), raise, s.Hover(s.Shadow(lift), s.Y(-3)), s.Pressed(s.Y(-1)))
	card.ContextMenu(func(m *ui.Menu) {
		if it.Series != nil {
			m.Item("打开番剧页").OnClick(func() { d.openSeries(it.Series.ID, "") })
		}
		if it.Episode != nil {
			m.Item("标记为看过").OnClick(func() { d.watched(true, it.Episode.ID) })
		}
		if it.Asset.Path != "" {
			m.Item("在访达中显示").OnClick(func() { d.Reveal(it.Asset.Path) })
		}
	}).Children(func() {
		sleeve(look, cardW, cardH, func() {}).Style(cover, s.Radius(16), carry(key, false))
		glyph(duoFilm, 26).Style(s.Position(s.Absolute), s.Left(16), s.Top(16), s.TextColor(quiet))
		playHint("")
		ui.Column().Style(s.Position(s.Absolute), s.Left(18), s.Right(18), s.Bottom(14), s.TextColor(ink), s.Gap(1)).Children(func() {
			ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.FixedLineHeight(22), cut)
			ui.Text(sub).Style(s.FontSize(12), s.FontWeight(s.Medium), s.FixedLineHeight(17), s.TextColor(muted), cut)
			if it.Resume > 0 && total > 0 {
				done(it.Resume.Seconds()/total.Seconds(), 4, false).Style(s.MarginTop(7))
			}
		})
	})
}

// playHint shows over a card while it is hovered or holds the focus.
func playHint(label string) {
	ui.Row().PassThrough(true).Style(cover, center, s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)),
		ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: hoverTime}})).Children(func() {
		ui.Row().Style(s.Height(44), s.MinWidth(44), s.Padding(0, 14), s.Gap(8), s.Radius(12), s.Background(white), s.TextColor(onWhite), s.FontSize(14), s.FontWeight(s.Semibold), s.Justify(s.Center), s.Shadow(lift)).Children(func() {
			glyph(iconPlay, 17)
			if label != "" {
				ui.Text(label)
			}
		})
	})
}

func (d *desk) pendingCard(a domain.AssetView, n int) {
	ui.ButtonBase().Label("去确认").OnClick(func() { d.open(route{page: pagePending}) }).Style(
		s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start), s.Width(cardW), s.Height(cardH), s.Radius(16), s.Padding(18), s.NoShrink(true),
		s.Background(surface), s.Shadow(rest), raise, s.Hover(s.Shadow(lift), s.Y(-3)),
	).Children(func() {
		ui.Row().Children(func() {
			glyph(iconQuestion, 24).Style(s.TextColor(accent))
			ui.Spacer()
			ui.Text("去确认").Style(s.FontWeight(s.Semibold), s.TextColor(accent))
		})
		ui.Spacer()
		ui.Text(filepath.Base(a.Asset.OriginalName)).Style(strong, cut, s.TextAlign(s.Start))
		text := "待确认"
		if n > 1 {
			text = fmt.Sprintf("%d 个文件待确认", n)
		}
		ui.Text(text).Style(small, s.TextAlign(s.Start))
	})
}

func (d *desk) posters(title string, cards []domain.SeriesCard, r route) {
	if len(cards) == 0 {
		return
	}
	d.head(title, "全部", func() { d.open(r) })
	d.shelfRow(title, gridGap, func() {
		for _, c := range cards[:min(len(cards), 20)] {
			d.poster(c, 176, 264, title)
		}
	})
}

func (d *desk) homeWeek() {
	d.head("本周放送", "放送日历", func() { d.open(route{page: pageSchedule}) })
	d.shelfRow("本周放送", 16, func() {
		ui.DynamicOn(d.week.Get, func(w *week) {
			if w == nil {
				return
			}
			now := time.Now()
			for i := range 7 {
				day := now.AddDate(0, 0, i)
				list := ownedFirst(w, day.Weekday())
				if len(list) == 0 {
					continue
				}
				ui.Column().Style(s.Width(200), s.Gap(8), s.NoShrink(true)).Children(func() {
					ui.Row().Style(s.Gap(9), s.Align(s.End)).Children(func() {
						tint, name := ink, weekdays[day.Weekday()]
						if i == 0 {
							tint, name = accent, "今天"
						}
						ui.Text(strconv.Itoa(day.Day())).Style(s.FontSize(28), s.FixedLineHeight(32), s.TextColor(tint))
						ui.Text(name).Style(s.FontSize(14), s.FixedLineHeight(24), s.TextColor(muted), s.When(i == 0, s.TextColor(accent), s.FontWeight(s.Semibold)))
					})
					for _, e := range list[:min(4, len(list))] {
						d.airing(w, e, 200)
					}
					if n := len(list) - 4; n > 0 {
						ui.Text(fmt.Sprintf("还有 %d 部", n)).Style(small)
					}
				})
			}
		})
	})
}

func ownedFirst(w *week, day time.Weekday) []schedule.Entry {
	var have, other []schedule.Entry
	for _, e := range w.Days[day] {
		if w.owned[e.ID] != 0 {
			have = append(have, e)
		} else {
			other = append(other, e)
		}
	}
	return append(have, other...)
}

func (d *desk) openEntry(w *week, e schedule.Entry) {
	if id := w.owned[e.ID]; id != 0 {
		d.openSeries(id, "")
	} else if d.prefs.Peek().Schedule {
		d.open(route{page: pageSubject, entry: e})
	}
}
