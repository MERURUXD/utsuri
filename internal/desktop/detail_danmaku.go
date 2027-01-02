package desktop

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

func danmakuSubjects(v *detail, tab int) []domain.Subject {
	if v == nil {
		return nil
	}
	if v.entry != nil || len(v.seasons) == 0 {
		if v.meta.Subject.ID > 0 {
			return []domain.Subject{v.meta.Subject}
		}
		return nil
	}
	if tab < 0 || tab >= len(v.seasons) || v.seasons[tab].Number == 0 {
		return nil
	}
	return v.seasons[tab].Subjects
}

// Keep the picker mounted above the changing hero buttons. A split season
// must never silently change the choice of the other part.
func (d *desk) seasonDanmakuMenu(view *ui.Signal[*detail], tab *ui.Signal[int]) func(*ui.Menu) {
	var selected domain.Subject
	dialog := d.dialog(func(m *editDialog, panel ui.Element) {
		panel.Label("弹幕来源").Style(s.Width(536))
		sub := selected
		split := len(danmakuSubjects(view.Peek(), tab.Peek())) > 1
		ui.Watch(func() bool {
			return slices.ContainsFunc(danmakuSubjects(view.Get(), tab.Get()), func(s domain.Subject) bool { return s.ID == sub.ID })
		}, func(valid, _ bool) {
			if !valid {
				m.busy.Set(false)
				m.close()
			}
		})
		// A saved grant can finish loading here, before the first playback.
		// A change in Settings invalidates every result from the old source.
		type source struct {
			core            *app.App
			online, reading bool
		}
		ui.DynamicOn(func() source {
			return source{d.danmakuCore(), d.prefs.Get().DanmakuOnline, d.keychain.Get().busy}
		}, func(v source) {
			if v.reading {
				ui.Text("弹幕来源").Role(ui.RoleHeading).Style(h2)
				ui.Text("正在读取钥匙串").Role(ui.RoleStatus).Style(body)
				plainButton("关闭", nil, m.close)
				return
			}
			ctx, cancel := context.WithCancel(d.ctx)
			ui.OnCleanup(func() {
				cancel()
				m.busy.Set(false)
			})
			d.seasonDanmakuBody(ctx, m, sub, v.core, split)
		})
		ui.Watch(func() bool { return d.prefs.Get().DanmakuOnline }, func(on, was bool) {
			if was && !on {
				m.busy.Set(false)
				m.close()
			}
		})
	})
	add := func(m *ui.Menu, label string, sub domain.Subject) {
		m.Item(label).OnClick(func() {
			for _, current := range danmakuSubjects(view.Peek(), tab.Peek()) {
				if current.ID == sub.ID && current.ID > 0 {
					selected = current
					d.resumeDanmakuKeychain()
					dialog.open.Set(true)
					return
				}
			}
		})
	}
	return func(m *ui.Menu) {
		parts := danmakuSubjects(view.Peek(), tab.Peek())
		switch len(parts) {
		case 0:
			m.Item("弹幕来源…").Disabled(true).Trailing("未关联条目")
		case 1:
			add(m, "弹幕来源…", parts[0])
		default:
			m.Submenu("弹幕来源", func(menu *ui.Menu) {
				for i, sub := range parts {
					add(menu, fmt.Sprintf("第 %d 部分 · %s…", i+1, sub.Title), sub)
				}
			})
		}
	}
}

func danmakuWorkName(work app.DanmakuWork) string {
	if work.ID == 0 {
		return cmp.Or(work.Title, "弹弹play")
	}
	if work.Title == "" {
		return fmt.Sprintf("弹弹play #%d", work.ID)
	}
	return fmt.Sprintf("%s · #%d", work.Title, work.ID)
}

func (d *desk) seasonDanmakuBody(ctx context.Context, m *editDialog, sub domain.Subject, core *app.App, split bool) {
	enabled := core != nil && slices.Contains(core.DanmakuServices(), domain.Dandanplay)
	title := cmp.Or(sub.Title, sub.Original)
	choice := ui.NewSignal[*domain.DanmakuSeason](nil)
	current := ui.NewSignal("正在读取")
	loading := ui.NewSignal(false)
	chosen := ui.NewSignal[int64](0)
	message := ui.NewSignal("")
	lookupProblem := ui.NewSignal("")

	resolve := func(local domain.DanmakuSeason, refresh bool) {
		d.run(func(context.Context) func() {
			work, err := core.ResolveDanmakuSeason(ctx, local, refresh)
			return func() {
				if ctx.Err() != nil || !m.open.Peek() {
					return
				}
				loading.Set(false)
				switch {
				case domain.CodeOf(err) == domain.CodeNotFound:
					lookupProblem.Set("没有对应的弹弹play 番剧")
				case err != nil:
					lookupProblem.Set(danmakuFailure(err))
				default:
					how := "自动匹配"
					if local.WorkID > 0 {
						how = "手动关联"
					}
					current.Set(how + " · " + danmakuWorkName(work))
				}
			}
		})
	}
	load := func(refresh bool) {
		if loading.Peek() || m.busy.Peek() || ctx.Err() != nil {
			return
		}
		loading.Set(true)
		lookupProblem.Set("")
		d.run(func(context.Context) func() {
			local, err := d.App.DanmakuSeason(ctx, sub.ID)
			return func() {
				if ctx.Err() != nil || !m.open.Peek() {
					return
				}
				if err != nil {
					loading.Set(false)
					current.Set("读取失败，请重试")
					return
				}
				choice.Set(&local)
				if local.WorkID > 0 {
					current.Set("手动关联 · " + danmakuWorkName(app.DanmakuWork{ID: local.WorkID, Title: local.Title}))
				} else {
					current.Set("自动匹配")
				}
				if !enabled || local.WorkID > 0 && !refresh {
					loading.Set(false)
					return
				}
				resolve(local, refresh)
			}
		})
	}
	save := func(id int64) {
		before := choice.Peek()
		if ctx.Err() != nil || !m.open.Peek() || m.busy.Peek() || before == nil || id != 0 && (!enabled || !d.prefs.Peek().DanmakuOnline) {
			return
		}
		m.busy.Set(true)
		message.Set("")
		d.run(func(context.Context) func() {
			err := cmp.Or(core, d.App).SetDanmakuSeason(ctx, *before, id)
			return func() {
				if ctx.Err() != nil {
					return
				}
				m.busy.Set(false)
				switch domain.CodeOf(err) {
				case "":
					m.close()
				case domain.CodeConflict:
					message.Set("来源已更改，请重新打开")
				case domain.CodeNotFound:
					message.Set("找不到正片，请选择其他番剧")
				case domain.CodeInternal:
					message.Set("来源未保存，请重试")
				default:
					message.Set(danmakuFailure(err))
				}
			}
		})
	}

	ui.Row().Style(s.Align(s.Center), s.Gap(16), s.Width(s.Fill)).Children(func() {
		ui.Text("弹幕来源").Role(ui.RoleHeading).Style(h2, s.NoShrink(true))
		name := fmt.Sprintf("Bangumi #%d", sub.ID)
		if title != "" {
			name = title + " · " + name
		}
		ui.Text(name).TruncateMiddle().TooltipTruncated().Style(small, cut, s.MinWidth(0), s.Grow(1), s.TextAlign(s.End))
	})
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10), s.Padding(8, 12), s.Radius(14), s.Background(raised)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Text(current.Get).TooltipTruncated().Style(strong, cut)
			ui.Text("下次播放生效，单集选择不变").Style(small)
			ui.Show(func() bool { return lookupProblem.Get() != "" }, func() {
				ui.Text(lookupProblem.Get).Role(ui.RoleStatus).Style(small)
			})
		})
		ui.Show(loading.Get, func() {
			ui.Spinner().Style(s.Size(s.Px(16)), s.TextColor(muted))
		}, func() {
			if enabled {
				iconButton("重新获取", iconRefresh, 32, func() { load(true) }).Disabled(m.busy.Get)
			}
		})
	})
	if enabled {
		d.danmakuWorkSearch(ctx, m, core, title, chosen, message, save)
	} else {
		note := "未开启在线匹配弹幕"
		if d.prefs.Peek().DanmakuOnline {
			note = "请在弹幕设置中启用弹弹play"
			if d.Dandanplay.Supplied == nil && d.Dandanplay.ReadKeychain == nil {
				note = "尚未配置弹弹play"
			}
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(note).Style(body)
			if d.OpenSettings != nil {
				button("弹幕设置…", dressing{dress: link}, d.openDanmakuSettings)
			}
		})
	}
	dialogError(message)
	ui.Row().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool { v := choice.Get(); return v != nil && v.WorkID > 0 }, func() {
			button("恢复自动", dressing{dress: secondary}, func() { save(0) }).Disabled(m.busy.Get)
		})
		ui.Spacer()
		cancelLabel := "取消"
		if !enabled {
			cancelLabel = "关闭"
		}
		plainButton(cancelLabel, nil, m.close).Disabled(m.busy.Get)
		if enabled {
			applyLabel := "关联本季"
			if split {
				applyLabel = "关联条目"
			}
			accentButton(applyLabel, nil, func() {
				if id := chosen.Peek(); id > 0 {
					save(id)
				}
			}).Disabled(func() bool {
				return m.busy.Get() || choice.Get() == nil || chosen.Get() == 0
			})
		}
	})
	ui.Watch(m.open.Get, func(open, _ bool) {
		if open {
			load(false)
		}
	})
}

// Changing the text invalidates the selection and cancels the preceding
// request. Only an explicit search sends the title to dandanplay.
func (d *desk) danmakuWorkSearch(ctx context.Context, m *editDialog, core *app.App, title string, chosen *ui.Signal[int64], message *ui.Signal[string], save func(int64)) {
	query := ui.NewSignal(title)
	rows := ui.NewSignalFunc[[]app.DanmakuWork](nil, nil)
	searching := ui.NewSignal(false)
	var list ui.Element
	var abort context.CancelFunc
	clear := func() {
		if abort != nil {
			abort()
			abort = nil
		}
		rows.Set(nil)
		chosen.Set(0)
		message.Set("")
		searching.Set(false)
	}
	ui.Watch(query.Get, func(_, _ string) { clear() })
	search := func() {
		if ctx.Err() != nil || !m.open.Peek() || m.busy.Peek() || searching.Peek() || !d.prefs.Peek().DanmakuOnline {
			return
		}
		clear()
		q := strings.TrimSpace(query.Peek())
		if q == "" {
			return
		}
		req, cancel := context.WithCancel(ctx)
		abort = cancel
		searching.Set(true)
		d.run(func(context.Context) func() {
			works, err := core.SearchDanmakuWorks(req, q)
			return func() {
				if req.Err() != nil || !m.open.Peek() || strings.TrimSpace(query.Peek()) != q {
					return
				}
				searching.Set(false)
				switch {
				case domain.CodeOf(err) == domain.CodeNotFound, err == nil && len(works) == 0:
					message.Set("没有找到相关番剧")
				case err != nil:
					message.Set(danmakuFailure(err))
				default:
					rows.Set(works)
				}
			}
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Text("弹弹play 番名或编号").Style(small)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			input := ui.TextInput(query).Placeholder("搜索番剧或输入弹弹play 编号").OnSubmit(search)
			look(input.Element).Label("搜索弹弹play 番剧").Disabled(m.busy.Get).Style(s.Grow(1), s.MinWidth(0), s.Focused(s.BorderColor(accent)))
			input.OnTextKey(func(k ui.TextKey) bool {
				if k.Key != ui.KeyDown || len(rows.Peek()) == 0 || !list.Valid() {
					return false
				}
				chosen.Set(rows.Peek()[0].ID)
				list.Focus()
				return true
			})
			input.Focus()
			input.SetTextSelection(0, utf8.RuneCountInString(title))
			plainButton("搜索", iconSearch, search).Disabled(func() bool { return searching.Get() || m.busy.Get() || strings.TrimSpace(query.Get()) == "" })
		})
	})
	ui.Show(searching.Get, func() {
		ui.Row().Style(center, s.Height(44), s.Gap(8)).Children(func() {
			ui.Spinner().Style(s.Size(s.Px(16)), s.TextColor(muted))
			ui.Text("正在搜索").Style(small)
		})
	})
	ui.Show(func() bool { return len(rows.Get()) > 0 }, func() {
		items := ui.List(rows.Get, func(w app.DanmakuWork) int64 { return w.ID }, func(w app.DanmakuWork, row ui.ListRow) {
			ui.Row().Style(s.Height(48), s.Align(s.Center), s.Gap(10), s.Padding(0, 10), s.Width(s.Fill)).Children(func() {
				ring(row.Selected)
				ui.Text(danmakuWorkName(w)).TooltipTruncated().Style(strong, cut, s.Grow(1), s.MinWidth(0))
				ui.Text(plural(w.Episodes, "集")).Style(small, s.FontFeatures("tnum"), s.NoShrink(true))
			})
		}).RowHeight(48).Select(chosen).RowStyle(s.Radius(10)).SelectionColor(picked).SelectionTextColor(ink).
			RowLabel(danmakuWorkName).Label("弹弹play 番剧").OnActivate(func(w app.DanmakuWork) { save(w.ID) })
		list = items.Element
		list.Disabled(m.busy.Get).Style(s.Width(s.Fill), s.Height(func() s.Length {
			return s.Px(min(float32(len(rows.Get()))*48, 240, max(48, d.c.Size().Get().Height-400)))
		}))
	})
}
