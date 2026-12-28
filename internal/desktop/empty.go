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
	ui.Column().Style(cover, s.Align(s.Center), s.PaddingLeft(d.edge), s.PaddingRight(edge), s.PaddingTop(pageTop), rise).Children(func() {
		ui.Box().Style(s.Grow(2), s.Basis(0))
		if v.picture != nil {
			ui.Box().AccessHidden(true).Style(s.MarginBottom(18), s.NoShrink(true)).Children(v.picture)
		}
		ui.Text(v.title).Role(ui.RoleHeading).Style(h2, s.TextAlign(s.Center), s.MaxWidth(480))
		if v.text != "" {
			ui.Text(v.text).Style(s.FontSize(14), s.TextColor(muted), s.TextAlign(s.Center), s.MaxWidth(400), s.LineHeight(1.6), s.MarginTop(6))
		}
		if v.actions != nil {
			ui.Row().Style(s.Gap(10), s.MarginTop(20), s.NoShrink(true)).Children(v.actions)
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

func (w wires) slot(x, y, wide, high float32) { w.p.Fill(w.at(x, y, wide, high), w.faint(0.14), 3*w.k) }
func (w wires) bar(x, y, wide float32)        { w.p.Fill(w.at(x, y, wide, 3), w.faint(0.28), 1.5*w.k) }
func (w wires) title(x, y, wide float32)      { w.p.Fill(w.at(x, y, wide, 4), w.faint(0.52), 2*w.k) }

func (w wires) poster(x, y float32) {
	w.card(x, y, 27, 42)
	w.slot(x+3, y+3, 21, 24)
	w.title(x+3, y+30, 17)
	w.bar(x+3, y+36, 10)
}

// The wall of posters, with the one step there is to take.
var wireWall = wire(func(w wires) {
	w.poster(14, 24)
	w.poster(46.5, 24)
	w.poster(79, 24)
	c := w.at(97, 57, 15, 15)
	t := w.p.Theme()
	w.p.Fill(ui.Rect{X: c.X - 3, Y: c.Y - 3, W: c.W + 6, H: c.H + 6}, t.Resolve(ground), c.W)
	w.p.Fill(c, t.Resolve(quiet), c.W/2)
	x, y, a := c.X+c.W/2, c.Y+c.H/2, 3.2*w.k
	w.p.Line(x-a, y, x+a, y, 2.5, white)
	w.p.Line(x, y-a, x, y+a, 2.5, white)
})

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
		accentButton("添加文件夹", iconPlus, func() { d.addFolder(d.PickFolder()) })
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

func (d *desk) noMatch(text string, wider bool) {
	hint := ""
	if wider {
		hint = "仅搜索了当前分类"
	}
	title := "没有找到“" + text + "”"
	d.c.Announce(title)
	d.blankPage(blank{nil, title, hint, func() {
		plainButton("清除搜索", iconClose, func() { d.query.Set("") })
		if wider {
			button("搜索全部", dressing{dress: ghost, size: medium36, icon: iconSearch}, func() { d.open(route{page: pageLibrary}) })
		}
	}})
}

// waiting holds the place of what is being fetched, but not for a short wait.
func (d *desk) waiting(fn func()) {
	late := ui.NewSignal(false)
	ui.OnCleanup(d.c.After(300*time.Millisecond, func() { late.Set(true) }))
	ui.Show(late.Get, fn)
}
