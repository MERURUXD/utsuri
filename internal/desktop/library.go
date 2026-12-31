package desktop

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

// collected is what the library page has to show: everything that a search
// finds. The tabs only choose from it, so that a cover that stays can move.
type collected struct {
	titles []app.Title
	text   string
}

func (v *collected) in(f domain.SeriesFilter, showHidden bool) []app.Title {
	if v == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(v.titles), func(t app.Title) bool { return !t.In(f) || !showHidden && v.text == "" && hiddenTitle(t) })
}

func (d *desk) library() {
	dlg := d.newEditDialog()
	list := d.collection
	d.collect(list)
	d.metadataStrip(pageTop+choicesH, d.room)
	// The filter stays as the page leaves for another.
	filter := ui.NewSignal(d.at.Peek().filter)
	ui.Watch(func() domain.SeriesFilter {
		if r := d.at.Get(); r.page == pageLibrary {
			return r.filter
		}
		return filter.Peek()
	}, func(f, _ domain.SeriesFilter) { filter.Set(f) })
	type state struct {
		loaded, shown, others, roots bool
		filter                       domain.SeriesFilter
		text                         string
	}
	ui.DynamicOn(func() state {
		l, v, f := list.Get(), d.shelf.Get(), filter.Get()
		if l == nil || v == nil {
			return state{}
		}
		if len(l.in(f, d.showHidden.Get())) > 0 {
			return state{loaded: true, shown: true}
		}
		return state{true, false, len(l.titles) > 0, len(v.roots) > 0, f, l.text}
	}, func(st state) {
		switch {
		case !st.loaded:
		case st.shown:
			d.wall(list, filter, dlg)
		case st.text != "":
			d.noMatch(st.text, st.others)
		case st.others:
			d.blankPage(d.unfilled(st.filter))
		case !st.roots:
			d.addFirst()
		default:
			d.nothingFound()
		}
	})
}

// collect keeps list up to date with the library, the follows and the search.
func (d *desk) collect(list *ui.Signal[*collected]) {
	type key struct {
		text    string
		sort    domain.SeriesSort
		shelf   *shelf
		owner   int
		follows *followList
	}
	ui.Watch(func() key {
		return key{d.query.Get(), d.sort.Get(), d.shelf.Get(), d.account.Get().me.ID, d.follows.list.Get()}
	}, func(k, _ key) {
		if k.shelf == nil {
			return
		}
		ctx, cancel := context.WithCancel(app.ForAccount(d.ctx, k.owner))
		ui.OnCleanup(cancel)
		d.run(func(context.Context) func() {
			titles, err := d.App.Collection(ctx, k.text, k.sort)
			if err != nil {
				if ctx.Err() == nil {
					d.Logger.Error("list series", "error", err)
				}
				return nil
			}
			return func() {
				if ctx.Err() != nil || k.owner != d.account.Peek().me.ID {
					return
				}
				if old := list.Peek(); old != nil && old.text != k.text {
					d.scroll("library").ScrollTo(0, 0)
				}
				list.Set(&collected{titles, k.text})
			}
		})
	})
}

// unfilled is a part of the library that nothing belongs to yet.
func (d *desk) unfilled(filter domain.SeriesFilter) blank {
	browse := func() { accentButton("查看全部", iconGrid, func() { d.open(route{page: pageLibrary}) }) }
	switch filter {
	case domain.FilterAll:
		return blank{duo(duoFilm, 48), "番剧已隐藏", "", func() { plainButton("显示搁置和抛弃", nil, func() { d.showHidden.Set(true) }) }}
	case domain.FilterWatching:
		return blank{duo(duoFilm, 48), "没有在看的番剧", "", browse}
	case domain.FilterWatched:
		return blank{duo(duoCheck, 48), "没有看完的番剧", "", browse}
	case domain.FilterFavorite:
		return blank{duo(duoHeart, 48), "没有喜欢", "在番剧页点心形，仅保存在本机", browse}
	}
	return blank{duo(duoCheck, 48), "全部看过", "", nil}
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
	return d.titleMenu(app.Title{Card: c}, dlg)
}

// titleMenu leaves out what a title without files, or without a follow, has no
// use for.
func (d *desk) titleMenu(t app.Title, dlg *editDialog) func(m *ui.Menu) {
	c := t.Card
	owned := c.Series.ID != 0
	return func(m *ui.Menu) {
		m.Item("打开番剧页").OnClick(func() { d.openTitle(t, "") })
		if owned {
			label := "喜欢（仅本机）"
			if c.Series.Favorite {
				label = "取消喜欢（仅本机）"
			}
			m.Item(label).OnClick(func() { d.favorite(c.Series) })
		}
		sub := t.Subject()
		if owned && sub.ID == 0 {
			sub = d.seriesSubject(c.Series.ID)
		}
		d.collectionMenu(m, sub)
		if t.Follow != nil {
			d.followItems(m, *t.Follow)
		}
		if !owned {
			return
		}
		m.Separator()
		m.Item("全部标记为看过").OnClick(func() { d.watchAll(c.Series.ID, true) })
		m.Item("全部标记为未看").OnClick(func() { d.watchAll(c.Series.ID, false) })
		m.Separator()
		m.Item("重命名…").OnClick(func() { dlg.openRename(c.Series) })
		m.Item("合并到其他番剧…").Disabled(d.mergeUnavailable()).OnClick(func() { dlg.openMerge(c) })
	}
}

func (d *desk) followItems(m *ui.Menu, f domain.Follow) {
	id := f.Subject.ID
	m.Separator()
	if offer := d.offerOf(f); offer != nil {
		label := "选择资源…"
		if offer.episode > 0 {
			label = "选择第 " + number(offer.episode) + " 集的资源…"
		}
		m.Item(label).OnClick(func() { d.showFollowOffer(f, *offer) })
	}
	do := func(op string, work func(context.Context) error) func() {
		return func() { d.try(op, work, d.reloadFollows) }
	}
	m.Item("立即检查更新").OnClick(do("check follow", func(ctx context.Context) error { return d.checkFollow(ctx, id) }))
	pause := "暂停追更"
	if f.Paused {
		pause = "继续追更"
	}
	m.Item(pause).OnClick(do("pause follow", func(ctx context.Context) error { return d.App.SetFollowPaused(ctx, id, !f.Paused) }))
	m.Item("编辑追更…").OnClick(func() { d.showFollow(f.Subject) })
	m.Item("取消追更").OnClick(do("delete follow", func(ctx context.Context) error { return d.App.DeleteFollow(ctx, id) }))
}

func (d *desk) favorite(v domain.Series) {
	d.change("favorite", func(ctx context.Context) error { return d.App.SetFavorite(ctx, v.ID, !v.Favorite) })
}

func (d *desk) watchAll(id domain.SeriesID, on bool) {
	owner, loads := d.account.Peek().me.ID, d.loads
	var changed []domain.EpisodeID
	started := false
	d.try("mark series", func(ctx context.Context) error {
		ctx = app.ForAccount(ctx, owner)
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
		if loads != d.loads || owner != d.account.Peek().me.ID {
			return
		}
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
			d.undo(text, func() { d.watchedFor(owner, !on, changed...) })
		}
	})
}

func status(c domain.SeriesCard) string {
	switch {
	case c.Episodes > 0 && c.Watched >= c.Episodes:
		return "看完"
	case c.Watched == 0 && !c.Started:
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
