package desktop

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

type detail struct {
	meta   domain.Metadata
	titles map[domain.EpisodeID]domain.SubjectEpisode
	card   domain.SeriesCard
	eps    []domain.EpisodeView
}

const (
	stripH   = 360
	folded   = 24 // episodes of a long season shown at first
	thumbW   = 112
	thumbH   = 63
	episodeH = 80
)

func (d *desk) seriesPage(r route) {
	dlg := d.newEditDialog()
	known := d.details[r.series]
	if known == nil {
		// The poster the page grew from already knows this much.
		if v := d.shelf.Peek(); v != nil {
			if i := slices.IndexFunc(v.cards, func(c domain.SeriesCard) bool { return c.Series.ID == r.series }); i >= 0 {
				known = &detail{card: v.cards[i]}
			}
		}
	}
	view := ui.NewSignal(known)
	choose := d.subjectPicker(view)
	expanded := ui.NewSignal(false)
	turn := 0
	ui.OnCleanup(func() { turn++ })
	ui.Watch(func() int {
		if v := d.shelf.Get(); v != nil {
			return v.revision + 1
		}
		return 0
	}, func(_, _ int) {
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
			return func() {
				if mine != turn {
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
				if now := d.at.Peek(); now.page != pageSeries || now.series != r.series {
					return
				}
				d.details[r.series] = &detail{card: card, eps: eps, meta: meta, titles: titles}
				view.Set(d.details[r.series])
			}
		})
	})
	ui.ScrollView().TrackScroll(d.scroll(seriesScroll(r.series))).Style(cover).Children(func() {
		ui.Box().Children(func() {
			d.backdrop(toneOf(r.series), heroKey{r.series}, stripH)
			ui.DynamicOn(func() float32 {
				if d.room() < 820 {
					return 168
				}
				return 240
			}, func(w float32) {
				ui.Row().Style(s.Align(s.Start), s.Gap(40), s.PaddingLeft(d.edge), s.PaddingRight(edge), s.PaddingTop(pageTop+34), s.PaddingBottom(60), s.MinHeight(func() s.Length { return s.Px(d.c.Size().Get().Height) })).Children(func() {
					ui.Column().Style(s.Width(w), s.NoShrink(true), s.Gap(20)).Children(func() {
						ui.DynamicOn(func() string {
							if v := view.Get(); v != nil {
								return v.card.Series.CoverPath
							}
							return ""
						}, func(file string) {
							ui.Box().Style(s.Width(w), s.Height(w*1.5), s.Radius(14), s.Shadow(lift)).Children(func() {
								d.art(toneOf(r.series), file, w, w*1.5).Style(cover, s.Radius(14), carry(coverKey{r.series, r.shelf}, true))
							})
						})
						ui.DynamicOn(view.Get, func(v *detail) {
							if v != nil {
								d.facts(v)
							}
						})
					})
					ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
						ui.DynamicOn(view.Get, func(v *detail) {
							if v != nil {
								d.about(v, dlg, choose)
								subjectSummary(v.meta.Subject.Summary, expanded)
							}
						})
						open := ui.NewSignal(false)
						ui.DynamicOn(func() int {
							return max(1, min(3, int((d.room()-w-40+21)/380)))
						}, func(cols int) {
							ui.DynamicOn(func() *detail { open.Get(); return view.Get() }, func(v *detail) {
								if v != nil && v.eps != nil {
									d.seasons(v, cols, open, dlg)
								}
							})
						})
					})
				})
			})
		})
	})
}

func seriesScroll(id domain.SeriesID) string { return "series/" + strconv.FormatInt(int64(id), 10) }

func fact(name, text string) {
	if text == "" {
		return
	}
	ui.Row().Style(s.Align(s.Start), s.FontSize(13), s.FixedLineHeight(20)).Children(func() {
		ui.Text(name).Style(s.Width(52), s.NoShrink(true), s.TextColor(muted))
		ui.Text(text).Selectable().Style(s.FontWeight(s.Medium), s.Grow(1), s.MinWidth(0))
	})
}

func (d *desk) facts(v *detail) {
	files, playable := 0, 0
	for _, e := range v.eps {
		files += len(e.Assets)
		if !e.Episode.Kind.Extra() && local(e) != nil {
			playable++
		}
	}
	names := v.card.Series.Aliases
	ui.Column().Style(s.Gap(6)).Children(func() {
		subjectFacts(v.meta.Subject, v.card.Series)
		fact("别名", strings.Join(names[:min(len(names), 4)], "\n"))
		if v.eps != nil {
			fact("本地", fmt.Sprintf("%d 集，%d 个文件", playable, files))
		}
	})
}

func (d *desk) about(v *detail, dlg *editDialog, choose func()) {
	c := v.card
	ui.Column().Style(s.Align(s.Start), s.MinHeight(stripH/2)).Children(func() {
		ui.Text(c.Series.Title).Role(ui.RoleHeading).Style(s.FontSize(40), s.FontWeight(s.Bold), s.TextColor(heroFill), s.LineHeight(1.2), s.MaxLines(2), s.LetterSpacing(0.5))
		var parts []string
		if c.Series.Year > 0 {
			parts = append(parts, fmt.Sprintf("%d 年", c.Series.Year))
		}
		if c.Episodes > 0 {
			parts = append(parts, fmt.Sprintf("全 %d 集", c.Episodes))
		}
		parts = append(parts, seen(c.Watched, c.Episodes))
		ui.Text(strings.Join(parts, "　")).Style(s.FontSize(15), s.FontWeight(s.Medium), s.TextColor(soft), s.FixedLineHeight(24), s.MarginTop(10))
		ui.Row().Style(s.Gap(8), s.MarginTop(16)).Children(func() {
			label := "播放"
			switch next := c.Next; {
			case next == nil && c.Watched > 0:
				label = "重看"
			case next != nil && resume(v, next.ID) > 0:
				label = "继续" + episodeName(*next)
			case next != nil:
				label = "播放" + episodeName(*next)
			}
			heroButton(label, iconPlay, false, func() {
				d.play(app.PlayRequest{SeriesID: c.Series.ID, StartOver: c.Next == nil}, heroKey{c.Series.ID})
			}).Disabled(c.Playable == 0)
			ui.Box().Style(s.Width(4))
			d.heart(c.Series)
			all := c.Episodes > 0 && c.Watched >= c.Episodes
			tip, icon := "全部标记为看过", iconCircle
			if all {
				tip, icon = "全部标记为未看", iconChecked
			}
			iconButton(tip, icon, 44, func() { d.watchAll(c.Series.ID, !all) })
			if sub := v.meta.Subject; sub.ID > 0 && d.App.DownloadsAvailable() {
				if sub.Title == "" {
					sub.Title = c.Series.Title
				}
				if sub.Original == "" {
					sub.Original = c.Series.OriginalTitle
				}
				if len(sub.Aliases) == 0 {
					sub.Aliases = c.Series.Aliases
				}
				iconButton("下载", iconDownload, 44, func() { d.showReleases(sub) })
				if d.App.FollowsAvailable() && canFollow(sub) {
					d.followButton(sub)
				}
			}
			iconButton("更多", iconMore, 44, nil).PopoverMenuButton(func(m *ui.Menu) {
				m.Item("从第 1 集重看").Disabled(c.Playable == 0).OnClick(func() { d.playFirst(v) })
				for _, e := range v.eps {
					if a := local(e); a != nil {
						m.Item("在访达中显示").OnClick(func() { d.Reveal(a.Path) })
						break
					}
				}
				d.metadataMenu(m, v, choose)
				m.Separator()
				m.Item("重命名…").OnClick(func() { dlg.openRename(c.Series) })
				m.Item("合并到其他番剧…").Disabled(d.mergeUnavailable()).OnClick(func() { dlg.openMerge(c) })
			})
		})
		if v.meta.SeriesID != 0 && v.meta.Subject.ID == 0 && v.meta.Origin != domain.OriginManual {
			ui.Show(func() bool { return d.prefs.Get().Metadata }, func() {
				ui.Row().Style(s.MarginTop(10)).Children(func() {
					ui.Text("未找到对应资料").Style(small)
					button("选择条目", dressing{dress: link}, choose)
				})
			})
		}
		if c.Playable == 0 && c.Episodes > 0 {
			ui.Row().Style(s.Gap(8), s.MarginTop(12), s.TextColor(soft)).Children(func() {
				glyph(iconUnplugged, 16)
				ui.Text(d.missingWord() + "，无法播放").Style(s.FontSize(13))
			})
		}
	})
}

// heart answers a press by swelling for a moment.
func (d *desk) heart(v domain.Series) {
	tip := "收藏"
	if v.Favorite {
		tip = "取消收藏"
	}
	iconButton(tip, func() *mark {
		if v.Favorite {
			return iconHeartFull
		}
		return iconHeart
	}, 44, func() { d.favorite(v) }).Style(ui.Animate(&ui.Transition{Pose: true, Colors: true, Animation: ui.Animation{Duration: 420e6, Ease: ui.CubicBezier(0.34, 1.56, 0.64, 1)}}), s.Pressed(s.Scale(1.25)))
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

func resume(v *detail, id domain.EpisodeID) float64 {
	for _, e := range v.eps {
		if e.Episode.ID == id {
			return started(e)
		}
	}
	return 0
}

// started is how far into an unfinished episode the user is, from 0 to 1.
func started(e domain.EpisodeView) float64 {
	if a := local(e); a != nil && a.Progress != nil && !a.Progress.Completed && !e.Watch.Watched && a.Progress.Duration > 0 && a.Progress.Position.Seconds() >= 5 {
		return a.Progress.Position.Seconds() / a.Progress.Duration.Seconds()
	}
	return 0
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

func (d *desk) seasons(v *detail, cols int, open *ui.Signal[bool], dlg *editDialog) {
	var extras []domain.EpisodeView
	var order []string
	groups := map[string][]domain.EpisodeView{}
	for _, e := range v.eps {
		if e.Episode.Kind.Extra() {
			extras = append(extras, e)
			continue
		}
		name := seasonName(e.Season)
		if _, ok := groups[name]; !ok {
			order = append(order, name)
		}
		groups[name] = append(groups[name], e)
	}
	for _, name := range order {
		eps := groups[name]
		n := 0
		for _, e := range eps {
			if e.Watch.Watched {
				n++
			}
		}
		show := eps
		if len(eps) > folded+folded/2 && !open.Peek() {
			show = eps[:folded]
		}
		d.episodes(name, fmt.Sprintf("%d 集，%s", len(eps), seen(n, len(eps))), show, cols, v, dlg)
		if len(show) < len(eps) {
			ui.Row().Style(s.MarginTop(10)).Children(func() {
				plainButton(fmt.Sprintf("显示后面 %d 集", len(eps)-len(show)), nil, func() { open.Set(true) })
			})
		}
	}
	if len(extras) > 0 {
		d.episodes("特别篇和片头片尾", fmt.Sprintf("%d 个", len(extras)), extras, cols, v, dlg)
	}
}

func (d *desk) episodes(title, note string, eps []domain.EpisodeView, cols int, v *detail, dlg *editDialog) {
	ui.Row().Style(s.Gap(9), s.MarginTop(30), s.MarginBottom(12), s.Align(s.End)).Children(func() {
		ui.Text(title).Role(ui.RoleHeading).Style(h3)
		ui.Text(note).Style(s.FontSize(13), s.TextColor(muted), s.FixedLineHeight(22))
	})
	rows := (len(eps) + cols - 1) / cols
	ui.Row().Style(s.Gap(21), s.Align(s.Start), s.Margin(0, 0, 0, -8)).Children(func() {
		for c := range cols {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4)).Children(func() {
				for i := c * rows; i < min(len(eps), (c+1)*rows); i++ {
					d.episode(eps[i], v, dlg)
				}
			})
		}
	})
}

func (d *desk) episode(e domain.EpisodeView, v *detail, dlg *editDialog) {
	a := local(e)
	id := e.Episode.ID
	look := toneOf(v.card.Series.ID)
	var key any = heroKey{v.card.Series.ID}
	if a != nil {
		key = stillKey{a.Asset.ID, look}
	}
	name := episodeName(e.Episode)
	title := e.Episode.Title
	if title == "" {
		title = v.titles[id].Title
	}
	// Keep the row enabled when offline so its context menu can still open.
	row := ui.ButtonBase().Group().Label(name + " " + title).OnClick(func() {
		if a != nil {
			d.play(app.PlayRequest{EpisodeID: id}, key)
		}
	})
	row.Style(s.Height(episodeH), s.Padding(0, 14, 0, 8), s.Gap(14), s.Radius(12), s.Justify(s.Start), fadeColors, s.Hover(s.Background(surface)), s.When(a == nil, s.Opacity(0.55)))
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
	}).Children(func() {
		k := started(e)
		ui.Box().Style(s.Width(thumbW), s.Height(thumbH), s.NoShrink(true)).Children(func() {
			sleeve(look, thumbW, thumbH, numeral(&e.Episode)).Style(cover, s.Radius(8), carry(key, false))
			if k > 0 {
				done(k, 4, false).Style(s.Position(s.Absolute), s.Left(6), s.Right(6), s.Bottom(6))
			}
			if a != nil {
				ui.Row().PassThrough(true).Style(cover, center, s.Opacity(0), s.GroupHover(s.Opacity(1)), ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: hoverTime}})).Children(func() {
					ui.Row().Style(center, s.Size(s.Px(30)), s.Radius(9), s.Background(white), s.TextColor(onWhite)).Children(func() { glyph(iconPlay, 15) })
				})
			}
		})
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Start)).Children(func() {
			text := name
			if title != "" {
				text += "　" + title
			}
			ui.Text(text).Style(strong, cut)
			sub := "无文件"
			if a != nil {
				sub = "时长未知"
				if n := duration(*a); n > 0 {
					sub = clock(n)
				}
			} else if len(e.Assets) > 0 {
				sub = d.missingWord()
			}
			ui.Text(sub).Style(small)
		})
		if len(e.Assets) > 1 {
			d.versions(e, key)
		}
		switch {
		case k > 0:
			ui.Text("看到 "+clock(a.Progress.Position)).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(accent), s.NoShrink(true))
		case e.Watch.Watched:
			glyph(iconChecked, 18).Style(s.TextColor(muted))
		}
	})
}

func (d *desk) versions(e domain.EpisodeView, key any) {
	open := ui.NewSignal(false)
	b := ui.ButtonBase().HasPopup(ui.PopupMenu).OnClick(func() { open.Set(!open.Peek()) })
	b.Style(s.Height(28), s.Padding(0, 8, 0, 11), s.Gap(4), s.Radius(8), s.NoShrink(true), s.Background(raised), s.FontSize(12), s.FontWeight(s.Semibold), fadeColors, s.Hover(s.Background(raisedUp))).Children(func() {
		ui.Text(fmt.Sprintf("%d 个版本", len(e.Assets)))
		glyph(iconChevronDown, 14)
	})
	now := local(e)
	floating(b, open, ui.Placement{Align: s.End}, 420, func() {
		for _, a := range e.Assets {
			d.version(a, func() bool { return now != nil && now.Asset.ID == a.Asset.ID }, func() {
				open.Set(false)
				d.play(app.PlayRequest{EpisodeID: e.Episode.ID, AssetID: a.Asset.ID}, key)
			})
		}
	})
}

func (d *desk) version(a domain.AssetView, on func() bool, do func()) {
	who := a.Asset.Release.Group
	if who == "" {
		who = a.Asset.OriginalName
	}
	option(who, on, do, func() {
		ui.Text(release(a.Asset.Release, a.Asset.Info)).Style(small, s.NoShrink(true))
		text := languages(a.Asset.Release.SubtitleLangs)
		if a.Path == "" {
			text = d.missingWord()
		}
		ui.Text(text).Style(s.FontSize(12), s.FontWeight(s.Medium), s.NoShrink(true), s.TextColor(ink))
	}).Disabled(a.Path == "")
}
