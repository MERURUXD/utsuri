package desktop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

func (d *danmakuState) applyLoaded(data app.Danmaku, list *comments) {
	d.err.Set(nil)
	d.list.Set(list)
	d.source.Set(data.Source)
	d.title.Set(data.Link.Title)
	d.origin.Set(data.Link.Origin)
	d.total.Set(data.Total)
	d.candidates.Set(data.Candidates)
	d.service.Set(data.Link.Service)
	d.unlisted.Set(data.Unlisted)
	d.status.Set(danmakuReady)
}

func (p *player) danmakuOnline() bool {
	return p.danmakuCore() != nil
}

func (p *player) danmakuOnlinePeek() bool {
	return ui.Untrack(p.danmakuOnline)
}

// An edit changes the saved link before we read it back. Only a failed
// refresh of the same source may keep its comments on screen. A failed
// download can still carry a manual link the user needs to undo.
func (p *player) loadDanmaku(refresh bool, edit func(context.Context, string) error) {
	d := &p.danmaku
	path := d.path
	if path == "" {
		return
	}
	core := ui.Untrack(p.danmakuCore)
	// A newer request always supersedes the previous one, including any
	// automatic match still in flight when a user chooses another source.
	d.seq++
	seq := d.seq
	if d.cancel != nil {
		d.cancel()
	}
	ctx, cancel := context.WithCancel(p.ctx)
	d.cancel = cancel
	d.status.Set(danmakuLoading)
	d.err.Set(nil)
	p.jobs.Go(func() {
		var editErr error
		if edit != nil {
			editErr = edit(ctx, path)
		}
		var data app.Danmaku
		var list *comments
		err := editErr
		if err == nil {
			data, err = cmp.Or(core, p.App).Danmaku(ctx, path, app.DanmakuOptions{
				Refresh: refresh,
				Offline: core == nil,
			})
			if err == nil {
				list = prepareComments(ctx, data, p.Settings.Get().DanmakuKeywords)
			}
		}
		p.c.Post(func() {
			if ctx.Err() != nil || p.leaving || d.seq != seq || d.path != path || core != ui.Untrack(p.danmakuCore) {
				return
			}
			if err != nil {
				p.Logger.Warn("load danmaku", "code", domain.CodeOf(err))
				if !refresh && editErr == nil {
					d.reset()
					d.title.Set(data.Link.Title)
					d.origin.Set(data.Link.Origin)
					d.service.Set(data.Link.Service)
				}
				d.err.Set(err)
				d.status.Set(danmakuFailed)
				return
			}
			d.applyLoaded(data, list)
			if core != nil && data.CanUpgrade {
				p.jobs.Go(func() { _ = core.UpgradeDanmaku(ctx, path, data.Link) })
			}
		})
	})
}

func (p *player) chooseDanmaku(ep app.DanmakuEpisode) {
	core := ui.Untrack(p.danmakuCore)
	if ep.ID <= 0 || core == nil || !slices.Contains(core.DanmakuServices(), cmp.Or(ep.Service, domain.Dandanplay)) {
		return
	}
	p.danmaku.picker.Set(false)
	p.loadDanmaku(false, func(ctx context.Context, path string) error {
		return core.LinkDanmaku(ctx, path, ep)
	})
}

func (p *player) unlinkDanmaku() {
	p.danmaku.picker.Set(false)
	p.loadDanmaku(false, p.App.UnlinkDanmaku)
}

func (p *player) refreshDanmaku() {
	if p.danmakuOnlinePeek() {
		p.loadDanmaku(true, nil)
	}
}

func (p *player) onDanmakuServiceChanged() {
	if p.leaving || p.ctx.Err() != nil {
		return
	}
	d := &p.danmaku
	d.close()
	d.candidates.Set(nil)
	d.err.Set(nil)
	if d.source.Peek() != app.DanmakuFile {
		d.reset()
	}
	if d.path != "" {
		p.loadDanmaku(false, nil)
	}
}

func (p *player) openDanmakuPicker() {
	if !p.danmakuOnlinePeek() {
		return
	}
	p.danmaku.picker.Set(true)
}

func (p *player) danmakuOnlineView() {
	p.watchDanmakuGrant()
	p.watchDanmakuKeywords()
	was := ui.Untrack(p.danmakuCore)
	ui.Watch(p.danmakuCore, func(core, _ *app.App) {
		if core == was {
			return
		}
		was = core
		p.onDanmakuServiceChanged()
	})
	if p.App.DanmakuAvailable() || p.Dandanplay.Supplied != nil || p.Dandanplay.ReadKeychain != nil {
		p.danmakuDialog()
	}
}

func serviceName(v domain.DanmakuService) string {
	if v == domain.Bilibili {
		return "B 站"
	}
	return "弹弹play"
}

func danmakuFailure(err error) string {
	switch {
	case errors.Is(err, app.ErrDanmakuUnauthorized):
		return "弹幕服务拒绝了请求，暂时无法使用"
	case errors.Is(err, app.ErrDanmakuLimited):
		return "弹幕请求过于频繁，请稍后再试"
	case domain.CodeOf(err) == domain.CodeInvalidArgument:
		return "请输入至少 2 个字"
	case domain.CodeOf(err) == domain.CodeNotFound:
		return "没有找到这个弹幕，可能已下架"
	default:
		return "无法连接弹幕服务，请检查网络"
	}
}

func candidateLabel(e app.DanmakuEpisode) string {
	return strings.TrimSpace(e.Anime + " " + e.Title)
}

func menuAction(label string, ic *mark, do func()) {
	row := playerRow(label, do)
	over := hovering(row)
	row.Children(func() {
		if ic != nil {
			glyph(ic, 16, over)
		}
		ui.Text(label).TruncateMiddle().Style(body, cut, s.MinWidth(0), s.TextAlign(s.Start))
	})
}

func danmakuSourceTitle(title, detail string) {
	ui.Column().Style(s.Padding(8, 12), s.Gap(4), s.NoShrink(true)).Children(func() {
		ui.Text(title).TruncateMiddle().TooltipTruncated().Style(strong, cut)
		ui.Text(detail).Style(small, s.FontFeatures("tnum"))
	})
}

type danmakuMenuState struct {
	online    bool
	status    danmakuStatus
	source    app.DanmakuSource
	title     string
	origin    domain.Origin
	total     int
	candCount int
	errMsg    string
	hasList   bool
	allCount  int
	service   domain.DanmakuService
	unlisted  bool
}

func (p *player) danmakuSourceSection(shut func()) {
	d := &p.danmaku
	ui.DynamicOn(func() danmakuMenuState {
		st := danmakuMenuState{
			online:    p.danmakuOnline(),
			status:    d.status.Get(),
			source:    d.source.Get(),
			title:     d.title.Get(),
			origin:    d.origin.Get(),
			total:     d.total.Get(),
			candCount: len(d.candidates.Get()),
			service:   d.service.Get(),
			unlisted:  d.unlisted.Get(),
		}
		if err := d.err.Get(); err != nil {
			st.errMsg = danmakuFailure(err)
		}
		if v := d.list.Get(); v != nil {
			st.hasList = true
			st.allCount = len(v.all)
		}
		return st
	}, func(st danmakuMenuState) {
		if !st.online {
			if st.source == app.DanmakuFile {
				danmakuSourceTitle("本地文件", fmt.Sprintf("%d 条", st.total))
				playerDivider()
			} else if st.hasList && st.allCount == 0 {
				heading("没有弹幕文件")
			}
			return
		}

		openPicker := func() {
			shut()
			p.openDanmakuPicker()
		}

		switch st.status {
		case danmakuLoading:
			ui.Row().Style(s.Padding(12), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Spinner().Style(s.Size(s.Px(14)), s.TextColor(muted))
				ui.Text("正在获取弹幕").Style(small)
			})
		case danmakuFailed:
			ui.Text(st.errMsg).Role(ui.RoleAlert).Style(s.FontSize(13), s.TextColor(danger), s.Padding(8, 12), s.LineHeight(1.4))
			menuAction("重试", iconRefresh, p.refreshDanmaku)
			menuAction("选择弹幕…", iconSearch, openPicker)
			if st.origin == domain.OriginManual {
				menuAction("恢复自动匹配", iconClose, p.unlinkDanmaku)
			}
		case danmakuReady:
			switch st.source {
			case app.DanmakuFile:
				danmakuSourceTitle("本地文件", fmt.Sprintf("%d 条", st.total))
				menuAction("选择弹幕…", iconSearch, openPicker)
			case app.DanmakuOnline:
				name := st.title
				if name == "" {
					name = serviceName(st.service)
				}
				danmakuSourceTitle(name, fmt.Sprintf("%s，%d 条", serviceName(st.service), st.total))
				menuAction("选择弹幕…", iconSearch, openPicker)
				menuAction("重新获取", iconRefresh, p.refreshDanmaku)
				if st.origin == domain.OriginManual {
					menuAction("恢复自动匹配", iconClose, p.unlinkDanmaku)
				}
			default:
				if st.unlisted {
					heading("B 站没有这部番剧")
				} else {
					heading("未匹配到弹幕")
				}
				for _, c := range d.candidates.Peek() {
					ep := c
					label := candidateLabel(ep)
					if label == "" {
						continue
					}
					menuAction(label, nil, func() {
						shut()
						p.chooseDanmaku(ep)
					})
				}
				menuAction("选择弹幕…", iconSearch, openPicker)
				menuAction("重新获取", iconRefresh, p.refreshDanmaku)
			}
		}
		playerDivider()
	})
}

type danmakuSearchRow struct {
	key    int64 // positive for episodes, negative for work header rows
	work   string
	ep     app.DanmakuEpisode
	header bool
}

func groupDanmakuEpisodes(eps []app.DanmakuEpisode) []danmakuSearchRow {
	type library struct {
		service domain.DanmakuService
		id      int64
	}
	type origin struct {
		service domain.DanmakuService
		season  int64
		work    string
	}
	type group struct {
		origin
		eps []app.DanmakuEpisode
	}
	var groups []group
	byWork := map[origin]int{}
	seen := map[library]bool{}
	for _, ep := range eps {
		if ep.ID <= 0 || seen[library{ep.Service, ep.ID}] {
			continue
		}
		seen[library{ep.Service, ep.ID}] = true
		work := strings.TrimSpace(ep.Anime)
		if work == "" {
			work = "其他"
		}
		from := origin{ep.Service, ep.Work, work}
		idx, ok := byWork[from]
		if !ok {
			idx = len(groups)
			byWork[from] = idx
			groups = append(groups, group{origin: from})
		}
		groups[idx].eps = append(groups[idx].eps, ep)
	}
	var out []danmakuSearchRow
	next := int64(1) // services number alike, so their IDs are no keys
	for i, g := range groups {
		out = append(out, danmakuSearchRow{key: -int64(i + 1), work: g.work + " · " + serviceName(g.service), header: true})
		for _, ep := range g.eps {
			out = append(out, danmakuSearchRow{key: next, ep: ep})
			next++
		}
	}
	return out
}

func (p *player) danmakuDialog() {
	open := &p.danmaku.picker
	ui.Watch(open.Get, func(on, was bool) {
		if on != was {
			p.keep(on)
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Align(s.Center), s.Justify(s.Center), s.Padding(24), s.Background(shade))
		panel.Label("选择弹幕").Style(
			s.Width(544),
			s.MaxWidth(func() s.Length { return s.Px(max(280, p.c.Size().Get().Width-48)) }),
			s.Padding(24), s.Gap(16), s.Radius(24),
			s.Background(surface), s.BorderWidth(1), s.BorderColor(border), s.Shadow(lift), s.TextColor(ink),
			ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: menuTime, Ease: arrive}, ExitDuration: exitTime, ExitEase: ui.EaseIn}),
			s.Enter(s.Opacity(0), s.Scale(0.96)), s.Exit(s.Opacity(0), s.Scale(0.98)),
		)
		p.danmakuDialogBody()
	})
}

func (p *player) danmakuDialogBody() {
	// A missing title must not turn a search into a file-name upload.
	initial := ""
	if b := p.bill.Peek(); b != nil && b.series != nil && b.series.Title != "" {
		initial = b.series.Title
	}

	query := ui.NewSignal(initial)
	rows := ui.NewSignalFunc[[]danmakuSearchRow](nil, nil)
	chosen := ui.NewSignal[int64](0)
	searching := ui.NewSignal(false)
	searched := ui.NewSignal(false)
	searchErr := ui.NewSignal[error](nil)

	var listEl ui.Element
	var searchSeq uint64
	var searchCancel context.CancelFunc

	stopSearch := func() {
		searchSeq++
		if searchCancel != nil {
			searchCancel()
			searchCancel = nil
		}
	}
	ui.OnCleanup(stopSearch)

	runSearch := func() {
		core := ui.Untrack(p.danmakuCore)
		if !p.danmaku.picker.Peek() || core == nil {
			return
		}
		q := strings.TrimSpace(query.Peek())
		stopSearch()
		if len([]rune(q)) < 2 {
			searching.Set(false)
			searched.Set(true)
			rows.Set(nil)
			chosen.Set(0)
			searchErr.Set(domain.E(domain.CodeInvalidArgument, "danmaku search", nil))
			return
		}
		mySeq := searchSeq
		ctx, cancel := context.WithCancel(p.ctx)
		searchCancel = cancel
		searching.Set(true)
		searched.Set(true)
		searchErr.Set(nil)
		rows.Set(nil)
		chosen.Set(0)
		p.jobs.Go(func() {
			eps, err := core.SearchDanmaku(ctx, q, "")
			grouped := groupDanmakuEpisodes(eps)
			p.c.Post(func() {
				if ctx.Err() != nil || p.leaving || !p.danmaku.picker.Peek() || searchSeq != mySeq || core != ui.Untrack(p.danmakuCore) {
					return
				}
				searching.Set(false)
				if err != nil {
					p.Logger.Warn("search danmaku", "code", domain.CodeOf(err))
					searchErr.Set(err)
					rows.Set(nil)
					return
				}
				searchErr.Set(nil)
				rows.Set(grouped)
			})
		})
	}

	placeholder := "搜索番剧"
	if slices.Contains(p.App.DanmakuServices(), domain.Bilibili) {
		placeholder = "搜索番剧，或粘贴 B 站番剧链接"
	}
	pickEpisode := func(ep app.DanmakuEpisode) {
		if ep.ID <= 0 {
			return
		}
		stopSearch()
		p.chooseDanmaku(ep)
	}
	confirmChosen := func() {
		id := chosen.Peek()
		if id <= 0 {
			return
		}
		for _, r := range rows.Peek() {
			if !r.header && r.key == id {
				pickEpisode(r.ep)
				return
			}
		}
	}

	ui.Text("选择弹幕").Role(ui.RoleHeading).Style(h2)
	ui.Row().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
		search := ui.TextInput(query).Placeholder(placeholder).OnSubmit(runSearch)
		search.OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyDown {
				list := rows.Peek()
				if len(list) == 0 {
					return false
				}
				if chosen.Peek() <= 0 {
					for _, r := range list {
						if !r.header {
							chosen.Set(r.key)
							break
						}
					}
				}
				if listEl.Valid() {
					listEl.Focus()
				}
				return true
			}
			return false
		})
		look(search.Element).Label("搜索弹幕").Style(s.Grow(1), s.MinWidth(0), s.Focused(s.BorderColor(accent)))
		search.Focus()
		if initial != "" {
			search.SetTextSelection(0, utf8.RuneCountInString(initial))
		}
		plainButton("搜索", iconSearch, runSearch).Disabled(func() bool {
			return searching.Get() || strings.TrimSpace(query.Get()) == ""
		})
	})

	// Keep the input and actions still as search results replace each other.
	results := s.Of(s.Width(s.Fill), s.Height(func() s.Length {
		return s.Px(min(344, max(120, p.c.Size().Get().Height-320)))
	}))
	type searchViewState struct {
		searching bool
		searched  bool
		errMsg    string
		canRetry  bool
		hasRows   bool
	}
	ui.DynamicOn(func() searchViewState {
		st := searchViewState{
			searching: searching.Get(),
			searched:  searched.Get(),
			hasRows:   len(rows.Get()) > 0,
		}
		if err := searchErr.Get(); err != nil {
			st.errMsg = danmakuFailure(err)
			st.canRetry = domain.CodeOf(err) != domain.CodeInvalidArgument
		}
		return st
	}, func(st searchViewState) {
		switch {
		case st.searching:
			ui.Column().Style(center, results, s.Gap(12)).Children(func() {
				ui.Spinner().Style(s.Size(s.Px(24)), s.TextColor(muted))
				ui.Text("正在搜索").Style(s.FontSize(13), s.TextColor(muted))
			})
		case st.errMsg != "":
			ui.Column().Style(center, results, s.Gap(12)).Children(func() {
				glyph(duoAlert, 32).Style(s.TextColor(danger))
				ui.Text(st.errMsg).Role(ui.RoleAlert).Style(body, s.TextAlign(s.Center))
				if st.canRetry {
					plainButton("重试", iconRefresh, runSearch)
				}
			})
		case !st.hasRows:
			text := "输入番剧名称搜索"
			if st.searched {
				text = "没有找到相关弹幕"
			}
			ui.Column().Style(center, results, s.Gap(12)).Children(func() {
				glyph(iconSearch, 28).Style(s.TextColor(muted))
				ui.Text(text).Style(body, s.TextColor(muted))
			})
		default:
			list := ui.List(rows.Get, func(r danmakuSearchRow) int64 { return r.key },
				func(r danmakuSearchRow, row ui.ListRow) {
					if r.header {
						ui.Row().Style(s.Height(36), s.Padding(12, 12, 4, 12), s.Align(s.Center), s.Width(s.Fill), s.Background(surface)).Children(func() {
							ui.Text(r.work).TruncateMiddle().TooltipTruncated().Style(small, s.FontWeight(s.Semibold), cut, s.MinWidth(0), s.Grow(1))
						})
						return
					}
					title := strings.TrimSpace(r.ep.Title)
					if title == "" {
						title = r.ep.Anime
					}
					ui.Row().Style(s.Height(44), s.Padding(0, 12), s.Gap(12), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						ring(row.Selected)
						ui.Text(title).TooltipTruncated().Style(body, cut, s.Grow(1), s.MinWidth(0))
					})
				}).
				EstimatedRowHeight(42).
				Select(chosen).
				Header(func(r danmakuSearchRow) bool { return r.header }).
				SelectionColor(picked).SelectionTextColor(ink).
				RowStyle(s.Radius(12)).
				RowLabel(func(r danmakuSearchRow) string {
					if r.header {
						return r.work
					}
					return candidateLabel(r.ep)
				}).
				Label("弹幕搜索结果").
				OnActivate(func(r danmakuSearchRow) {
					if !r.header {
						pickEpisode(r.ep)
					}
				})
			list.Style(results)
			listEl = list.Element
		}
	})

	ui.Row().Style(s.Gap(8), s.Justify(s.End), s.MarginTop(4)).Children(func() {
		plainButton("取消", nil, func() { p.danmaku.picker.Set(false) })
		accentButton("选择", nil, confirmChosen).Disabled(func() bool { return chosen.Get() <= 0 })
	})

	if len([]rune(strings.TrimSpace(initial))) >= 2 {
		p.c.Post(runSearch)
	}
}
