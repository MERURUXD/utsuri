package desktop

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

// The consent lifetime also covers searches and manual changes.
type metadataSync struct {
	ctx                    context.Context
	cancel                 context.CancelFunc
	running, again, notify bool
	completing             bool
}

func (d *desk) metadataConsent(on, notify bool) {
	m := &d.metadata
	if m.cancel != nil {
		m.cancel()
	}
	m.again, m.notify = false, false
	if on {
		m.ctx, m.cancel = context.WithCancel(d.ctx)
		d.syncMetadata(notify)
	}
}

func (d *desk) syncMetadata(notify bool) {
	m := &d.metadata
	if !d.prefs.Peek().Metadata || m.ctx == nil {
		return
	}
	if m.running {
		m.again = true
		m.notify = m.notify || notify
		return
	}
	m.running = true
	ctx := m.ctx
	d.run(func(context.Context) func() {
		var last time.Time
		touched := false
		_, err := d.App.SyncMetadata(ctx, func(done, total int) {
			touched = true
			if now := time.Now(); done < total && now.Sub(last) >= time.Second {
				last = now
				d.c.Post(d.reload)
			}
		})
		return func() {
			m.running = false
			if touched {
				d.reload()
			}
			if err != nil && ctx.Err() == nil {
				d.Logger.Warn("sync metadata", "code", domain.CodeOf(err))
				if notify {
					d.fail("获取番剧资料失败，请重试")
				}
			}
			if m.again {
				next := m.notify
				m.again, m.notify = false, false
				d.syncMetadata(next)
			} else {
				d.completeEpisodes()
			}
		}
	})
}

// completeEpisodes runs beside later syncs, which must not wait for it.
func (d *desk) completeEpisodes() {
	m := &d.metadata
	if m.completing || m.ctx == nil || m.ctx.Err() != nil {
		return
	}
	m.completing = true
	ctx := m.ctx
	d.run(func(context.Context) func() {
		err := d.App.CompleteEpisodes(ctx, func() { d.c.Post(d.reload) })
		return func() {
			m.completing = false
			if err != nil && ctx.Err() == nil {
				d.Logger.Warn("complete episodes", "code", domain.CodeOf(err))
			}
		}
	})
}

func (d *desk) stripMode() int {
	v, p := d.shelf.Get(), d.prefs.Get()
	if v == nil || len(v.cards) == 0 {
		return 0
	}
	art := d.calls.artworkAvailable()
	if !p.Metadata && !p.MetadataAsked {
		if art {
			return 2
		}
		return 1
	}
	if p.Metadata && art && !p.Artwork && !p.ArtworkAsked {
		return 3
	}
	return 0
}

func (d *desk) stripSpace() float32 {
	if d.stripMode() > 0 {
		return 62
	}
	return 0
}

func (d *desk) metadataStrip(top float32, room func() float32) {
	ui.DynamicOn(d.stripMode, func(mode int) {
		if mode == 0 {
			return
		}
		var text string
		var answer func(bool)
		switch mode {
		case 1:
			text = "向 Bangumi 发送番名，获取封面、简介和分集标题"
			answer = func(on bool) { d.set(func(v *settings.Settings) { v.Metadata, v.MetadataAsked = on, true }) }
		case 2:
			text = "向 Bangumi 发送番名，并从 TMDB 获取横图和剧照"
			answer = func(on bool) {
				d.set(func(v *settings.Settings) {
					v.Metadata, v.MetadataAsked, v.Artwork, v.ArtworkAsked = on, true, on, true
				})
			}
		case 3:
			text = "从 TMDB 获取横图、Logo 和剧照"
			answer = func(on bool) { d.set(func(v *settings.Settings) { v.Artwork, v.ArtworkAsked = on, true }) }
		}
		// Leave the right of a home scene clear. The notice is short and has
		// no reason to cover the art between the words and the two choices.
		ui.Row().Style(s.Position(s.Absolute), s.Top(top), s.Left(func() s.Length { return s.Px(d.edge()) }),
			s.Right(edge), s.MaxWidth(func() s.Length { return s.Px(min(496, room())) }), s.ZIndex(3), s.MinHeight(48), s.Padding(8, 10, 8, 14), s.Gap(4),
			s.Radius(16), s.Background(surface), s.Shadow(rest)).Children(func() {
			glyph(duoFilm, 20).Style(s.TextColor(muted), s.MarginRight(6))
			ui.Text(text).Style(s.FontSize(13), s.FixedLineHeight(19), s.TextColor(soft), s.Grow(1), s.MinWidth(0))
			button("暂不", dressing{dress: ghost}, func() { answer(false) })
			button("开启", dressing{dress: link}, func() { answer(true) })
		})
	})
}

func (d *desk) metadataMenu(m *ui.Menu, v *detail, choose func()) {
	if !d.prefs.Peek().Metadata {
		return
	}
	m.Separator()
	label := "选择对应条目…"
	sub := v.meta.Subject
	if sub.ID != 0 {
		label = "更换对应条目…"
	}
	m.Item(label).OnClick(choose)
	m.Item("重新获取资料").Disabled(sub.ID == 0 && v.meta.Origin == domain.OriginManual).OnClick(func() {
		if !d.prefs.Peek().Metadata {
			return
		}
		ctx := d.metadata.ctx
		d.run(func(context.Context) func() {
			err := d.App.RefreshMetadata(ctx, v.card.Series.ID)
			return func() {
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					d.fail("获取番剧资料失败，请重试")
					return
				}
				d.reload()
			}
		})
	})
	if sub.ID != 0 {
		m.Item("在 Bangumi 查看").OnClick(func() {
			if d.prefs.Peek().Metadata {
				d.visitSubject(sub.URL)
			}
		})
	}
}

func subjectInfo(v domain.Subject) string {
	var parts []string
	if len(v.AirDate) >= 4 {
		parts = append(parts, v.AirDate[:4])
	}
	switch v.Kind {
	case domain.SeriesTV:
		parts = append(parts, "TV")
	case domain.SeriesMovie:
		parts = append(parts, "剧场版")
	case domain.SeriesOVA:
		parts = append(parts, "OVA")
	}
	if v.Episodes > 0 {
		parts = append(parts, plural(v.Episodes, "集"))
	}
	return strings.Join(parts, "，")
}

func (d *desk) subjectPicker(view *ui.Signal[*detail]) func() {
	m := &editDialog{open: ui.NewSignal(false), busy: ui.NewSignal(false)}
	ui.Watch(m.open.Get, func(on, _ bool) {
		if !on && m.busy.Peek() {
			m.open.Set(true)
		}
	})
	ui.Watch(func() bool { return d.prefs.Get().Metadata }, func(on, _ bool) {
		if !on {
			m.close()
		}
	})
	ui.Dialog(m.open, func(panel ui.Element) {
		panel.Label("选择对应条目").Style(s.Width(500), s.Gap(14), s.Background(surface), s.TextColor(ink), s.Radius(16))
		d.subjectBody(m, view.Peek())
	})
	return func() {
		if d.prefs.Peek().Metadata {
			m.open.Set(true)
		}
	}
}

type subjectResults struct {
	items   []domain.Subject
	message string
}

func (d *desk) subjectBody(m *editDialog, v *detail) {
	ctx := d.metadata.ctx
	query := ui.NewSignal(v.card.Series.Title)
	results := ui.NewSignal[*subjectResults](nil)
	chosen := ui.NewSignal(0)
	msg := ui.NewSignal("")
	type search struct {
		text    string
		attempt int
	}
	retry := ui.NewSignal(1)
	ui.Watch(func() search { return search{strings.TrimSpace(query.Get()), retry.Get()} }, func(q, prev search) {
		results.Set(nil)
		chosen.Set(0)
		msg.Set("")
		text := q.text
		if text == "" {
			results.Set(&subjectResults{})
			return
		}
		req, abort := context.WithCancel(ctx)
		delay := time.Duration(0)
		if prev.attempt == q.attempt {
			delay = 300 * time.Millisecond
		}
		timer := d.c.After(delay, func() {
			d.run(func(context.Context) func() {
				items, err := d.App.SearchSubjects(req, text)
				return func() {
					if req.Err() != nil || strings.TrimSpace(query.Peek()) != text {
						return
					}
					switch {
					case err != nil:
						results.Set(&subjectResults{message: "搜索失败"})
					case len(items) == 0:
						results.Set(&subjectResults{message: "没有匹配的条目"})
					default:
						results.Set(&subjectResults{items: items})
					}
				}
			})
		})
		ui.OnCleanup(func() { timer(); abort() })
	})
	save := func(id int) {
		if m.busy.Peek() || ctx.Err() != nil {
			return
		}
		m.busy.Set(true)
		msg.Set("")
		d.run(func(context.Context) func() {
			var err error
			if id == 0 {
				err = d.App.UnlinkSubject(ctx, v.card.Series.ID)
			} else {
				err = d.App.LinkSubject(ctx, v.card.Series.ID, id)
			}
			return func() {
				m.busy.Set(false)
				if err != nil && ctx.Err() == nil {
					msg.Set("资料未保存，请重试")
					return
				}
				m.close()
				d.reload()
			}
		})
	}
	ui.Text("选择对应条目").Role(ui.RoleHeading).Style(h3)
	var list ui.Element
	input := ui.TextInput(query).Placeholder("搜索番剧")
	input.OnTextKey(func(k ui.TextKey) bool {
		r := results.Peek()
		if r == nil || len(r.items) == 0 {
			return false
		}
		switch k.Key {
		case ui.KeyDown:
			chosen.Set(r.items[0].ID)
			list.Focus()
			return true
		case ui.KeyEnter:
			if len(r.items) == 1 {
				save(r.items[0].ID)
				return true
			}
		}
		return false
	})
	look(input.Element).Label("搜索番剧").Disabled(m.busy.Get).Style(s.Width(s.Fill), s.Focused(s.BorderColor(accent)))
	input.Focus()
	input.SetTextSelection(0, utf8.RuneCountInString(v.card.Series.Title))
	ui.DynamicOn(results.Get, func(r *subjectResults) {
		if r == nil || len(r.items) == 0 {
			ui.Row().Style(center, s.Height(240), s.Gap(8)).Children(func() {
				if r == nil {
					ui.Text("搜索中…").Style(small)
				} else if r.message != "" {
					ui.Text(r.message).Style(small)
					plainButton("重试", iconRefresh, func() { retry.Set(retry.Peek() + 1) }).Disabled(m.busy.Get)
				}
			})
			return
		}
		current := func(sub domain.Subject) string {
			if sub.ID == v.meta.Subject.ID {
				return "当前条目"
			}
			return ""
		}
		rows := ui.List(func() []domain.Subject { return r.items }, func(sub domain.Subject) int { return sub.ID }, func(sub domain.Subject, row ui.ListRow) {
			ui.Row().Style(s.Width(s.Fill), s.Height(60), s.Padding(0, 10), s.Gap(10)).Children(func() {
				ring(row.Selected)
				ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
					ui.Text(sub.Title).Style(strong, cut).TooltipTruncated()
					if sub.Title != sub.Original {
						ui.Text(sub.Original).Style(small, cut).TooltipTruncated()
					}
				})
				if label := current(sub); label != "" {
					ui.Text(label).Style(small, s.TextColor(accent))
				}
				ui.Text(subjectInfo(sub)).Style(small, s.NoShrink(true))
			})
		}).RowHeight(60).Select(chosen).SelectionColor(picked).SelectionTextColor(ink).RowStyle(s.Radius(10)).RowLabel(func(sub domain.Subject) string {
			label := sub.Title
			if sub.Original != "" && sub.Original != sub.Title {
				label += " " + sub.Original
			}
			return strings.TrimSpace(label + " " + subjectInfo(sub) + " " + current(sub))
		}).Label("对应条目").OnActivate(func(sub domain.Subject) { save(sub.ID) })
		list = rows.Element
		list.Disabled(m.busy.Get).Style(s.Width(s.Fill), s.Height(240))
	})
	dialogError(msg)
	ui.Row().Style(s.Gap(8)).Children(func() {
		button("不使用资料", dressing{dress: ghost}, func() { save(0) }).Disabled(m.busy.Get)
		ui.Spacer()
		plainButton("取消", nil, m.close).Disabled(m.busy.Get)
		accentButton("选择", nil, func() {
			if id := chosen.Peek(); id != 0 {
				save(id)
			}
		}).Disabled(func() bool { return m.busy.Get() || chosen.Get() == 0 })
	})
}
