package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/plugins/controls"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
)

func (d *desk) episodeDownloadPanel(m *editDialog, sub domain.Subject, p *episodePicker, submit *downloadSubmit, raw func()) {
	ui.Row().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
		ui.Text(sub.Title).Role(ui.RoleHeading).Style(h2, cut, s.Grow(1), s.MinWidth(0)).TooltipTruncated()
		button("全部资源", dressing{dress: link}, raw).Disabled(m.busy.Get)
	})
	ui.Row().Style(s.Gap(20), s.NoShrink(true)).Disabled(m.busy.Get).Children(func() { p.filters(submit) })
	ui.Column().Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Gap(8)).Disabled(m.busy.Get).Children(func() {
		ui.Row().Style(s.NoShrink(true), s.Gap(2)).Children(func() {
			ui.Text("选集").Role(ui.RoleHeading).Style(h3)
			ui.Spacer()
			button("补齐缺集", dressing{dress: link}, func() { submit.clear(); p.fill(true) }).Disabled(func() bool { return p.view.Get().available == 0 })
			button("清空", dressing{dress: link}, func() { submit.clear(); p.fill(false) }).Disabled(func() bool { return p.view.Get().total == 0 }).Style(s.TextColor(muted))
		})
		p.grid(submit)
		ui.Row().Style(s.Gap(6), s.Height(28), s.NoShrink(true)).Children(func() {
			ui.Show(func() bool { return submit.msg.Get() == "" }, p.summary)
			dialogError(submit.msg)
		})
	})
	ui.Row().Style(s.Gap(8), s.NoShrink(true), s.BorderWidth(1, 0, 0, 0), s.BorderColor(hairline), s.PaddingTop(16)).Children(func() {
		controls.Switch(p.remember, "本季记住这个版本").OnKey(activationKey(func() { p.remember.Set(!p.remember.Peek()) })).Style(s.TextColor(muted), s.FontSize(13)).Disabled(func() bool { return m.busy.Get() || p.view.Get().available == 0 })
		ui.Spacer()
		d.releaseCancel(m, submit)
		label := func() string { return downloadLabel(p.view.Get().items, "集") }
		accentButton(label, nil, func() {
			batch := downloadBatch{sub: sub, items: p.view.Peek().items, plan: p.plan.Peek(), retry: p.retryOnly}
			if p.remember.Peek() {
				batch.remember = p.selection.Peek().version
			}
			d.startDownloads(m, submit, batch)
		}).Style(s.MinWidth(166), s.FontFeatures("tnum")).Disabled(func() bool { return m.busy.Get() || len(p.view.Get().items) == 0 })
	})
}

func versionButton(label string, value func() string, disabled func() bool, menu func(*ui.Menu)) {
	ui.Row().Style(s.Gap(8), s.MinWidth(0)).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.TextColor(muted), s.NoShrink(true))
		b := ui.ButtonBase().Label(label).Value(value).Disabled(disabled)
		b.Style(s.Height(30), s.MinWidth(90), s.MaxWidth(242), s.Padding(0, 10), s.Gap(8), s.Radius(9),
			s.FontWeight(s.Medium), s.TextColor(ink), s.Background(raised), s.Hover(s.Background(raisedOver)),
			s.Pressed(s.Background(raisedUp)), s.Disabled(s.Opacity(1))).Children(func() {
			ui.Text(value).Style(cut, s.MinWidth(0), s.FontFeatures("tnum")).TooltipTruncated()
			ui.Show(func() bool { return !disabled() }, func() { glyph(iconChevronDown, 14).Style(s.TextColor(muted), s.NoShrink(true)) })
		})
		b.Menu(menu).Role(ui.RolePopUpButton)
	})
}

func (v *episodeView) fraction(version domain.DownloadVersion) string {
	if v.total == 0 {
		return ""
	}
	return fmt.Sprintf("%d/%d", v.coverage[version], v.total)
}

func (p *episodePicker) filters(submit *downloadSubmit) {
	choose := func(v domain.DownloadVersion) { submit.clear(); p.choose(v) }
	versionButton("字幕组", func() string {
		version := p.selection.Get().version
		return strings.TrimSpace(version.Group + "  " + p.view.Get().fraction(version))
	}, func() bool { return len(p.view.Get().groups) < 2 }, func(menu *ui.Menu) {
		v := p.view.Peek()
		current := p.selection.Peek().version
		for _, g := range v.groups {
			version := v.versions[g][0]
			if g == current.Group {
				version = current
			}
			menu.Item(g).Radio(g == current.Group).Trailing(v.fraction(version)).OnClick(func() { choose(version) })
		}
	})
	versionButton("版本", func() string { return versionLabel(p.selection.Get().version) },
		func() bool { return len(p.view.Get().versions[p.selection.Get().version.Group]) < 2 }, func(menu *ui.Menu) {
			v := p.view.Peek()
			current := p.selection.Peek().version
			for _, version := range v.versions[current.Group] {
				menu.Item(versionLabel(version)).Radio(version == current).Trailing(v.fraction(version)).OnClick(func() { choose(version) })
			}
		})
}

func (p *episodePicker) grid(submit *downloadSubmit) {
	rows := p.plan.Peek().Episodes
	indices := make([]int, len(rows))
	target := -1
	for i, e := range rows {
		indices[i] = i
		if p.target == e.ID {
			target = i
		}
	}
	grid := ui.GridView(indices, func(i int) int { return rows[i].ID }, func(i int, row ui.ListRow) {
		row.Element().Style(s.Padding(0), s.Radius(11))
		name := "第 " + number(rows[i].Number) + " 集"
		cell := func() episodeCell { return p.view.Get().cells[i] }
		state := func() string {
			c := cell()
			switch {
			case c.status != "":
				return c.status
			case c.options[c.version].Hash == "":
				return "缺集"
			case c.changed:
				return "已替换"
			}
			return ""
		}
		description := func() string {
			c := cell()
			if c.status != "" {
				return c.status
			}
			if r := c.options[c.version]; r.Hash != "" {
				return r.Title
			}
			if len(c.options) > 0 {
				return "当前版本缺集，可选其他版本"
			}
			return "未找到匹配资源"
		}
		checked := func() bool { return cell().checked }
		gap := func() bool { return state() == "缺集" }
		warn := s.LightDark(s.Hex("#92480D"), s.Hex("#FFB673"))
		ui.ButtonBase().Role(ui.RoleCheckBox).Checked(checked).Label(name).Description(description).Tooltip(description).
			FocusRingOffset(releaseRingOffset).Disabled(func() bool { return cell().status != "" }).
			OnClick(func() { submit.clear(); p.toggle(i, ui.Current().Modifiers()&ui.Shift != 0) }).
			ContextMenu(func(m *ui.Menu) { p.alternatives(i, m) }).
			Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(11), s.Gap(2), s.Direction(s.Vertical), center,
				s.Background(raised), s.TextColor(ink), fadeColors, s.Hover(s.Background(raisedOver)), s.Pressed(s.Background(raisedUp)),
				s.Checked(s.Background(accent.Alpha(.16)), s.TextColor(accent)),
				s.When(gap, s.Background(warn.Alpha(.08)), s.TextColor(warn)),
				s.Disabled(s.Opacity(1), s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(hairline), s.TextColor(muted)),
			).Children(func() {
			ui.Row().Style(center, s.Gap(5)).Children(func() {
				ui.Show(checked, func() { glyph(iconChecked, 15) })
				ui.Text(fmt.Sprintf("%02d", int(rows[i].Number))).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.FixedLineHeight(19), s.FontFeatures("tnum"))
			})
			ui.Show(func() bool { return state() != "" }, func() { ui.Text(state).Style(cut, s.FontSize(11), s.FixedLineHeight(14)) })
		})
	}).CellSize(90, 48).Label("选择剧集").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill), s.Padding(0), s.Gap(8))
	grid.Description("按住 Shift 连选")
	if target >= 0 {
		// GridView knows how many columns fit only after the first layout.
		// Once visible, leave the scroll position under the user's control.
		size := grid.Size()
		ui.Watch(func() bool { return size.Get().Height > 0 }, func(visible, _ bool) {
			if visible {
				grid.ScrollTo(target, s.Center)
			}
		})
	}
}

func (c episodeCell) alternatives() []domain.DownloadVersion {
	var out []domain.DownloadVersion
	for version := range c.options {
		if version != c.version {
			out = append(out, version)
		}
	}
	slices.SortFunc(out, compareVersions)
	return out
}

func (p *episodePicker) alternatives(i int, menu *ui.Menu) {
	c := p.view.Peek().cells[i]
	if c.status != "" {
		return
	}
	if c.changed {
		menu.Item("撤销替换").OnClick(func() { p.replace(i, domain.DownloadVersion{}) })
		menu.Separator()
	}
	for _, version := range c.alternatives() {
		menu.Item(version.Group + " · " + versionLabel(version)).OnClick(func() { p.replace(i, version) })
	}
	if c.options[c.version].Hash == "" && p.selection.Peek().wanted[i] {
		menu.Item("取消选择").OnClick(func() { p.edit(func(s *episodeSelection) { delete(s.wanted, i); delete(s.overrides, i) }) })
	}
}

func (p *episodePicker) summary() {
	text := func() string {
		v := p.view.Get()
		if len(v.gaps) > 0 {
			return p.selection.Get().version.Group + " 缺第 " + episodeRanges(v.gaps) + " 集"
		}
		if v.focus >= 0 && v.cells[v.focus].changed {
			c := v.cells[v.focus]
			return "第 " + number(c.number) + " 集已改用" + c.version.Group
		}
		if v.available == 0 {
			return "暂无可补的剧集"
		}
		if len(v.chosen) == 0 {
			return "未选中剧集"
		}
		return "第 " + episodeRanges(v.chosen) + " 集"
	}
	ui.Text(text).Role(ui.RoleStatus).Style(cut, s.FontSize(13), s.TextColor(muted), s.FontFeatures("tnum"), s.Grow(1), s.Basis(0), s.MinWidth(0)).TooltipTruncated()
	type action struct {
		index                int
		undo, more, multiple bool
		replacement          domain.DownloadVersion
	}
	ui.DynamicOn(func() action {
		v := p.view.Get()
		i := v.focus
		if i < 0 {
			return action{index: -1}
		}
		c := v.cells[i]
		other := c.alternatives()
		a := action{index: i, undo: c.changed, more: len(other) > 0, multiple: len(v.gaps) > 1}
		if !a.undo && !c.checked && len(other) > 0 {
			a.replacement = other[0]
			a.more = len(other) > 1
		}
		return a
	}, func(a action) {
		if a.index < 0 {
			return
		}
		i := a.index
		if a.undo {
			button("撤销替换", dressing{dress: link}, func() { p.replace(i, domain.DownloadVersion{}) })
		} else if v := a.replacement; v.Group != "" {
			label := "仅此集用" + v.Group + " · " + versionLabel(v)
			if a.multiple {
				label = "第 " + number(p.plan.Peek().Episodes[i].Number) + " 集用" + v.Group + " · " + versionLabel(v)
			}
			ui.ButtonBase().Label(label).OnClick(func() { p.replace(i, v) }).Style(s.MaxWidth(366), s.MinWidth(0), s.Height(28), s.Padding(0, 7), s.Radius(14), s.TextColor(accent), s.FontWeight(s.Semibold), s.Hover(s.Background(wash))).Children(func() {
				ui.Text(label).Style(cut, s.MinWidth(0)).TooltipTruncated()
			})
		}
		if a.more {
			name := "第 " + number(p.plan.Peek().Episodes[i].Number) + " 集的其他版本"
			if a.replacement.Group != "" || a.undo {
				iconButton(name, iconMore, 28, nil).Menu(func(m *ui.Menu) { p.alternatives(i, m) })
			} else {
				button(name, dressing{dress: link, trail: iconChevronDown}, nil).Menu(func(m *ui.Menu) { p.alternatives(i, m) })
			}
		}
	})
}
