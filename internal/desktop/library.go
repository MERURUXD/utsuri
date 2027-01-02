package desktop

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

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
	note := fmt.Sprintf("“%s”未连接", filepath.Base(off[0].Path))
	if len(off) > 1 {
		note = plural(len(off), "个文件夹未连接")
	}
	if n := len(v.offlineSeries); n > 0 {
		note += fmt.Sprintf("，%d 部番剧无法播放", n)
	}
	return note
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
		var actions actionMenu
		d.collectionMenu(&actions, sub)
		actions.appendTo(m)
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

func missingWord(offline bool) string {
	if offline {
		return "硬盘未连接"
	}
	return "文件缺失"
}

func (v *shelf) missingSeries(id domain.SeriesID) string {
	return missingWord(v != nil && v.offlineSeries[id])
}

func (v *shelf) assetProblem(id domain.AssetID) string {
	if v == nil || v.unavailable[id] == domain.FileReady {
		return ""
	}
	return missingWord(v.unavailable[id] == domain.FileOffline)
}

func (v *shelf) missingEpisode(e *domain.EpisodeView) string {
	return missingWord(v != nil && slices.ContainsFunc(e.Assets, func(a domain.AssetView) bool {
		return v.unavailable[a.Asset.ID] == domain.FileOffline
	}))
}
