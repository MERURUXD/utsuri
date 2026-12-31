package desktop

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// quiet is the accent pulled most of the way to gray. Pictures of what is not
// there use it, so that the real accent stays with the buttons.
var quiet = s.LightDark(s.Hex("#7A869D"), s.Hex("#969696"))

// rise brings an empty state in and lets what replaces it take over quickly.
var rise = s.Of(
	ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: 300 * time.Millisecond, Ease: arrive}, ExitDuration: 180 * time.Millisecond, ExitEase: ui.EaseIn}),
	s.Enter(s.Opacity(0), s.Y(6)), s.Exit(s.Opacity(0)),
)

// blank is the one way a page says that it has nothing to show. Titles name
// the state, the text says how it changes, and a page where nothing is left to
// do has no buttons.
type blank struct {
	picture func()
	title   string
	text    string
	actions func()
}

// blankPage centers a blank beside the sidebar, its middle a little above the
// middle of the page.
func (d *desk) blankPage(v blank) {
	ui.Column().Style(cover, s.Align(s.Center), s.PaddingLeft(d.edge), s.PaddingRight(edge), s.PaddingTop(func() float32 {
		if d.at.Get().page == pageLibrary {
			return d.top() + d.stripSpace()
		}
		return pageTop
	}), rise).Children(func() {
		ui.Box().Style(s.Grow(2), s.Basis(0))
		if v.picture != nil {
			ui.Box().AccessHidden(true).Style(s.MarginBottom(20), s.NoShrink(true)).Children(v.picture)
		}
		ui.Text(v.title).Role(ui.RoleHeading).Style(h2, s.TextAlign(s.Center), s.MaxWidth(480), s.MaxLines(2)).TooltipTruncated()
		if v.text != "" {
			ui.Text(v.text).Style(s.FontSize(14), s.TextColor(muted), s.TextAlign(s.Center), s.MaxWidth(400), s.LineHeight(1.6), s.MarginTop(6))
		}
		if v.actions != nil {
			ui.Row().Style(s.Gap(12), s.MarginTop(24), s.NoShrink(true)).Children(v.actions)
		}
		ui.Box().Style(s.Grow(3), s.Basis(0))
	})
}

// duo shows a two-tone icon.
func duo(v *mark, size float32) func() {
	return func() { glyph(v, size).Style(s.TextColor(quiet)) }
}

// wire draws a small copy of a screen on a sheet 120 wide, twice as large.
func wire(draw func(w wires)) func() {
	return func() {
		ui.Box().Style(s.Width(240), s.Height(156)).Draw(func(p *ui.Painter, r ui.Rect) { draw(wires{p, r, 2}) })
	}
}

type wires struct {
	p *ui.Painter
	r ui.Rect
	k float32
}

func (w wires) at(x, y, wide, high float32) ui.Rect {
	return ui.Rect{X: w.r.X + x*w.k, Y: w.r.Y + y*w.k, W: wide * w.k, H: high * w.k}
}

func (w wires) card(x, y, wide, high float32) {
	t := w.p.Theme()
	r := w.at(x, y, wide, high)
	w.p.Shadow(r, 5*w.k, 0, 2*w.k, 3*w.k, 0, s.RGBA(4, 8, 24, 0.08))
	w.p.Fill(r, t.Resolve(surface), 5*w.k)
	w.p.Border(r, t.Resolve(border), 1, 5*w.k)
}

// faint is the gray of the words, mixed into the surface.
func (w wires) faint(k float32) s.Color {
	t := w.p.Theme()
	return t.Resolve(surface).Mix(t.Resolve(muted), k)
}

// A small version of the wall at first run. Keep even the picture in
// muted ink so the actual Add button is the one that draws the eye.
func wireWall() {
	ui.Box().Style(s.Width(236), s.Height(144)).Children(func() {
		poster := func(x, y, angle float32, moon float32) {
			ui.Box().Style(s.Position(s.Absolute), s.Left(x), s.Top(y), s.Width(80), s.Height(116), s.Rotate(angle), s.Radius(12), s.Background(surface), s.Shadow(rest), s.BorderWidth(1), s.BorderColor(border)).Draw(func(p *ui.Painter, r ui.Rect) {
				v := wires{p, r, 1}
				ink := v.faint
				slot := v.at(7, 7, 66, 76)
				p.Clip(slot, 6, func() {
					p.FillGradient(slot, ui.LinearGradient{Angle: 180, From: ink(.25), To: ink(.07)}, 6)
					p.Fill(v.at(moon, 22, 17, 17), p.Theme().Resolve(surface), 9)
					hill := new(ui.Path).MoveTo(r.X+6, r.Y+67).LineTo(r.X+25, r.Y+43).LineTo(r.X+45, r.Y+63).LineTo(r.X+58, r.Y+51).LineTo(r.X+75, r.Y+70).LineTo(r.X+75, r.Y+86).LineTo(r.X+6, r.Y+86).Close()
					p.FillPath(hill, ink(.29))
				})
				p.Fill(v.at(9, 91, 49, 5), ink(.46), 2.5)
				p.Fill(v.at(9, 101, 31, 4), ink(.23), 2)
			})
		}
		poster(16, 18, -11, 17)
		poster(140, 18, 11, 49)
		poster(78, 3, 0, 42)
		ui.Row().Style(s.Position(s.Absolute), s.Left(135), s.Top(92), s.Size(s.Px(36)), s.Radius(18), s.Background(quiet), s.BorderWidth(3), s.BorderColor(ground), center).Children(func() { glyph(iconPlus, 18).Style(s.TextColor(white)) })
	})
}

// A week of which one day is open.
var wireWeek = wire(func(w wires) {
	fill := func(x, y, wide, high, r, k float32) { w.p.Fill(w.at(x, y, wide, high), w.faint(k), r*w.k) }
	w.card(6.25, 8.25, 107.5, 61.5)
	for _, x := range []float32{12, 26, 40, 68, 82, 96} {
		fill(x, 15.5, 5, 3, 1.5, 0.34)
	}
	fill(51.5, 13, 15, 16, 3.5, 0.16)
	fill(54, 15.5, 5, 3, 1.5, 0.55)
	for _, x := range []float32{12, 40, 82, 96} {
		fill(x, 21, 4, 6, 1, 0.26)
	}
	fill(85, 21, 4, 6, 1, 0.4)
	fill(99, 21, 4, 6, 1, 0.4)
	for _, x := range []float32{12, 45.5, 79} {
		fill(x, 35, 18, 27, 2.5, 0.24)
		fill(x+21, 42, 9, 2.5, 1.25, 0.5)
		fill(x+21, 47, 6.5, 2, 1, 0.28)
	}
})

// addFirst is where every page starts while there is no folder.
func (d *desk) addFirst() {
	d.blankPage(blank{wireWall, "添加番剧文件夹", "也可以把文件夹拖进窗口", func() {
		button("添加文件夹", dressing{dress: primary, size: large44, icon: iconPlus}, func() { d.addFolder(d.PickFolder()) })
	}})
}

// nothingFound is a library whose folders gave no episodes.
func (d *desk) nothingFound() {
	type state struct{ busy, offline bool }
	ui.DynamicOn(func() state {
		v := d.shelf.Get()
		return state{d.scan.Get() != nil, v != nil && len(v.offline()) == len(v.roots)}
	}, func(st state) {
		add := func() { plainButton("添加文件夹", iconPlus, func() { d.addFolder(d.PickFolder()) }) }
		switch {
		case st.busy:
			d.blankPage(blank{duo(duoFolder, 48), "正在扫描", "", nil})
		case st.offline:
			d.blankPage(blank{duo(duoDrive, 48), "硬盘未连接", "连接后重新扫描", func() {
				accentButton("重新扫描", iconRefresh, d.rescan)
				add()
			}})
		default:
			d.blankPage(blank{duo(duoFolder, 48), "文件夹里没有视频", "", func() {
				accentButton("重新扫描", iconRefresh, d.rescan)
				add()
			}})
		}
	})
}

func (d *desk) noMatch(text string, elsewhere bool) {
	hint := ""
	if elsewhere {
		hint = "仅搜索了当前分类"
	}
	title := "没有找到“" + text + "”"
	d.c.Announce(title)
	d.blankPage(blank{duo(duoSearch, 48), title, hint, func() {
		if elsewhere {
			accentButton("查看全部", iconGrid, func() { d.open(route{page: pageLibrary}) })
		}
		plainButton("清除搜索", iconClose, func() { d.query.Set("") })
	}})
}

// waiting holds the place of what is being fetched, but not for a short wait.
func (d *desk) waiting(fn func()) {
	late := ui.NewSignal(false)
	ui.OnCleanup(d.c.After(300*time.Millisecond, func() { late.Set(true) }))
	ui.Show(late.Get, fn)
}
