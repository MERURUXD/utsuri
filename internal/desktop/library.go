package desktop

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

// listing is the answer to one query.
type listing struct {
	cards []domain.SeriesCard
	query domain.SeriesQuery
}

func (d *desk) library(filter domain.SeriesFilter) {
	dlg := d.newEditDialog()
	list := ui.NewSignal(d.listings[filter]) // shown at once, so that a cover flying back finds its place
	turn := 0
	type key struct {
		q        domain.SeriesQuery
		revision int
	}
	ui.Watch(func() key {
		k := key{q: domain.SeriesQuery{Text: d.query.Get(), Filter: filter, Sort: d.sort.Get()}}
		if v := d.shelf.Get(); v != nil {
			k.revision = v.revision
		}
		return k
	}, func(k, _ key) {
		turn++
		mine := turn
		d.run(func(ctx context.Context) func() {
			cards, err := d.App.Series(ctx, k.q)
			if err != nil {
				d.Logger.Error("list series", "error", err)
			}
			return func() {
				if mine == turn {
					d.listings[filter] = &listing{cards, k.q}
					list.Set(d.listings[filter])
				}
			}
		})
	})
	d.metadataStrip(pageTop + choicesH)
	type state struct {
		loaded, empty, searched, roots bool
		text                           string
	}
	ui.DynamicOn(func() state {
		l, v := list.Get(), d.shelf.Get()
		if l == nil || v == nil {
			return state{}
		}
		st := state{true, len(l.cards) == 0, l.query.Text != "", len(v.roots) > 0, ""}
		if st.empty {
			st.text = l.query.Text
		}
		return st
	}, func(st state) {
		switch {
		case !st.loaded:
		case !st.empty:
			d.wall(list, filter, dlg)
		case st.searched:
			d.noMatch(st.text, filter != domain.FilterAll)
		case !st.roots:
			d.addFirst()
		case filter == domain.FilterAll:
			d.nothingFound()
		default:
			d.blankPage(d.unfilled(filter))
		}
	})
}

// unfilled is a part of the library that nothing belongs to yet.
func (d *desk) unfilled(filter domain.SeriesFilter) blank {
	browse := func() { accentButton("查看全部", iconGrid, func() { d.open(route{page: pageLibrary}) }) }
	switch filter {
	case domain.FilterWatching:
		return blank{duo(duoFilm, 48), "没有在看的番剧", "", browse}
	case domain.FilterWatched:
		return blank{duo(duoCheck, 48), "没有看完的番剧", "", browse}
	case domain.FilterFavorite:
		return blank{duo(duoHeart, 48), "没有收藏", "在番剧页点心形收藏", browse}
	}
	return blank{duo(duoCheck, 48), "全部看过", "", nil}
}

func (d *desk) wall(list *ui.Signal[*listing], filter domain.SeriesFilter, dlg *editDialog) {
	scroll := d.scroll("library/" + string(filter))
	chosen := ui.NewSignal[domain.SeriesID](0)
	ui.DynamicOn(func() float32 {
		// Cells fill the row, so posters grow or shrink a little to fit.
		w := float32(d.prefs.Get().PosterWidth)
		n := max(1, math.Round(float64((d.room()+gridGap)/(w+gridGap))))
		w = (d.room() - gridGap*float32(n-1)) / float32(n)
		return float32(int(w/contentStep) * contentStep)
	}, func(w float32) {
		w = max(w, 120)
		grid := ui.GridView(func() []domain.SeriesCard { return list.Get().cards }, func(c domain.SeriesCard) domain.SeriesID { return c.Series.ID },
			func(c domain.SeriesCard, r ui.ListRow) {
				// The poster is the cell: nothing around it, and its shadow
				// may leave it.
				r.Element().Style(s.Padding(0), s.Overflow(s.Visible), s.Background(s.Hex("#00000000")))
				d.posterWith(c, w, w*1.5, "library", dlg)
				ui.Show(func() bool { return r.Selected() && r.Focused() }, func() {
					ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(-4), s.Left(-4), s.Width(w+8), s.Height(w*1.5+8), s.Radius(16), s.BorderWidth(3), s.BorderColor(accent))
				})
			}).
			CellSize(w, w*1.5).Select(chosen).ItemLabel(func(c domain.SeriesCard) string { return c.Series.Title }).
			OnActivate(func(c domain.SeriesCard) { d.openSeries(c.Series.ID, "library") }).Label("番剧")
		top := func() float32 { return pageTop + choicesH + d.stripSpace() }
		ui.Show(func() bool { return len(d.shelf.Get().offline()) > 0 }, func() {
			ui.Row().Style(s.Position(s.Absolute), s.Top(func() s.Length { return s.Px(top()) }), s.Right(edge), s.Left(func() s.Length { return s.Px(d.edge()) }), s.ZIndex(2),
				s.Height(44), s.Padding(0, 16), s.Gap(11), s.Radius(12), s.Background(surface), s.Shadow(rest)).Children(func() {
				glyph(iconUnplugged, 18)
				ui.Text(d.offlineNote).Style(s.FontSize(14), cut)
			})
		})
		padding := func() float32 {
			if v := d.shelf.Get(); v != nil && len(v.offline()) > 0 {
				return top() + 62
			}
			return top()
		}
		grid.TrackScroll(scroll)
		grid.Style(cover, s.Gap(gridGap), s.PaddingTop(padding), s.PaddingRight(edge-4), s.PaddingBottom(edge), s.PaddingLeft(d.left), s.X(d.drift))
	})
}

func (d *desk) offlineNote() string {
	v := d.shelf.Get()
	off := v.offline()
	if len(off) == 0 {
		return ""
	}
	n := 0
	for _, r := range off {
		n += v.totals[r.ID].series
	}
	return fmt.Sprintf("“%s”未连接，%d 部番剧无法播放", filepath.Base(off[0].Path), n)
}

func (d *desk) seriesMenu(c domain.SeriesCard, dlg *editDialog) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		m.Item("打开番剧页").OnClick(func() { d.openSeries(c.Series.ID, "") })
		label := "收藏"
		if c.Series.Favorite {
			label = "取消收藏"
		}
		m.Item(label).OnClick(func() { d.favorite(c.Series) })
		m.Separator()
		m.Item("全部标记为看过").OnClick(func() { d.watchAll(c.Series.ID, true) })
		m.Item("全部标记为未看").OnClick(func() { d.watchAll(c.Series.ID, false) })
		m.Separator()
		m.Item("重命名…").OnClick(func() { dlg.openRename(c.Series) })
		m.Item("合并到其他番剧…").Disabled(d.mergeUnavailable()).OnClick(func() { dlg.openMerge(c) })
	}
}

func (d *desk) favorite(v domain.Series) {
	d.change("favorite", func(ctx context.Context) error { return d.App.SetFavorite(ctx, v.ID, !v.Favorite) })
}

func (d *desk) watchAll(id domain.SeriesID, on bool) {
	var changed []domain.EpisodeID
	started := false
	d.try("mark series", func(ctx context.Context) error {
		eps, err := d.App.Episodes(ctx, id)
		if err != nil {
			return err
		}
		for _, e := range eps {
			if !e.Episode.Kind.Extra() && e.Watch.Watched != on {
				if err := d.App.SetWatched(ctx, e.Episode.ID, on); err != nil {
					return err
				}
				changed = append(changed, e.Episode.ID)
				for _, a := range e.Assets {
					started = started || a.Progress != nil && !a.Progress.Completed && a.Progress.Position > 0
				}
			}
		}
		return nil
	}, func() {
		d.reload()
		text := plural(len(changed), "集标记为看过")
		if !on {
			text = plural(len(changed), "集标记为未看")
		}
		switch {
		case len(changed) == 0:
		case started:
			d.say(text) // the position in an episode does not come back, so there is no undo
		default:
			d.undo(text, func() { d.watched(!on, changed...) })
		}
	})
}

func status(c domain.SeriesCard) string {
	switch {
	case c.Episodes > 0 && c.Watched >= c.Episodes:
		return "看完"
	case c.Watched == 0 && c.LastWatchedAt == nil:
		return "未看"
	}
	return fmt.Sprintf("%d / %d", c.Watched, c.Episodes)
}

func (d *desk) poster(c domain.SeriesCard, w, h float32, shelf string) {
	d.posterWith(c, w, h, shelf, d.newEditDialog())
}

func (d *desk) posterWith(c domain.SeriesCard, w, h float32, shelf string, dlg *editDialog) {
	v := c.Series
	key := coverKey{v.ID, shelf}
	missing := c.Playable == 0 && c.Episodes > 0
	card := ui.ButtonBase().Group().Label(v.Title + "，" + status(c)).OnClick(func() { d.openSeries(v.ID, shelf) })
	card.Style(s.Width(w), s.Height(h), s.Radius(12), s.Overflow(s.Clip), s.NoShrink(true), s.Shadow(rest), raise, s.Hover(s.Shadow(lift), s.Y(-3)), s.Pressed(s.Y(-1)))
	card.ContextMenu(d.seriesMenu(c, dlg)).Children(func() {
		d.art(toneOf(v.ID), v.CoverPath, w, h).Style(cover, s.Radius(12), carry(key, true))
		text, sub, pictured := ink, muted, v.CoverPath != ""
		if pictured {
			text, sub = white, white
			ui.Box().Style(cover, ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{{Color: s.RGBA(0, 0, 0, 0), At: 0.55}, {Color: s.RGBA(0, 0, 0, 0.8), At: 1}}}))
		}
		if missing {
			text, sub = white, white
			ui.Box().Style(cover, s.Background(s.RGBA(12, 12, 12, 0.62)))
			ui.Row().Style(s.Position(s.Absolute), s.Left(10), s.Top(10), s.Height(24), s.Padding(0, 9, 0, 7), s.Gap(5), s.Radius(6), s.Background(s.RGBA(10, 10, 10, 0.9)), s.TextColor(white), s.FontSize(11), s.FontWeight(s.Semibold)).Children(func() {
				glyph(iconUnplugged, 14)
				ui.Text(d.missingWord())
			})
		} else {
			label := ""
			if c.Next != nil {
				label = episodeName(*c.Next)
			}
			play := ui.ButtonBase().TabStop(false).Label("播放" + label).OnClick(func() { d.play(app.PlayRequest{SeriesID: v.ID}, key) })
			play.Style(s.Position(s.Absolute), s.Left(w/2-54), s.Top(h*0.42-22), s.Width(108), s.Height(44), s.Gap(7), s.Radius(12), s.Background(white), s.TextColor(onWhite), s.FontSize(14), s.FontWeight(s.Semibold), s.Shadow(lift),
				s.Opacity(0), s.GroupHover(s.Opacity(1)), s.Hover(s.Background(s.Hex("#E6E6E6"))), ui.Animate(&ui.Transition{Opacity: true, Colors: true, Animation: ui.Animation{Duration: hoverTime}}))
			play.Children(func() {
				glyph(iconPlay, 17)
				if label == "" {
					label = "重看"
				}
				ui.Text(label).Style(cut)
			})
		}
		ui.Column().PassThrough(true).Style(s.Position(s.Absolute), s.Left(14), s.Right(14), s.Bottom(13), s.TextColor(text), s.Gap(3)).Children(func() {
			size := float32(16)
			if len([]rune(v.Title)) > 11 {
				size = 14
			}
			ui.Text(v.Title).Style(s.FontSize(size), s.FontWeight(s.Semibold), s.LineHeight(1.4), s.MaxLines(2))
			ui.Row().Style(s.FontSize(12), s.FontWeight(s.Medium), s.FixedLineHeight(17), s.TextColor(sub)).Children(func() {
				ui.Text(status(c)).Style(s.Grow(1))
				if v.Year > 0 {
					ui.Text(strconv.Itoa(v.Year))
				}
			})
			if c.Watched < c.Episodes && c.Watched > 0 {
				done(float64(c.Watched)/float64(c.Episodes), 3, pictured || missing).Style(s.MarginTop(4))
			}
		})
	})
}

func (d *desk) missingWord() string {
	if v := d.shelf.Peek(); v != nil && len(v.offline()) > 0 {
		return "硬盘未连接"
	}
	return "文件缺失"
}
