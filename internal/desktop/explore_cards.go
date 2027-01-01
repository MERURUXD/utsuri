package desktop

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	stripRadius = 16
	tileText    = 72 // two lines of title and one of facts below the cover
	cardHeight  = 76
	coverSide   = 240 // read the small covers at the size they grow to
)

// wallGrid keeps the covers, their placeholders and paging on the same rows.
type wallGrid struct {
	cols          int
	h, gapX, gapY float32
}

func showGrid(room float32, bare bool) wallGrid {
	if bare {
		return wallGrid{fits(room, 272, 16), cardHeight, 16, 12}
	}
	least, gap := float32(144), float32(gridGap)
	if room < smallRoom {
		least, gap = 136, 16
	}
	cols := fits(room, least, gap)
	w := (room - float32(cols-1)*gap) / float32(cols)
	return wallGrid{cols, 1.5*w + tileText, gap, 16}
}

func (d *desk) showColumns(bare bool) ui.Element {
	return ui.Box().Style(s.Dynamic(func() s.Attr {
		g := showGrid(d.room(), bare)
		return s.Of(s.Columns(s.Repeat(g.cols, s.Fr(1))), s.GapX(g.gapX), s.GapY(g.gapY))
	}))
}

// posterFrame keeps the hit area still while the cover lifts.
func posterFrame() ui.Element {
	return ui.Box().Style(s.Width(s.Fill), s.AspectRatio(2.0/3), s.NoShrink(true), s.Radius(tileRadius),
		raise, s.GroupHover(s.Shadow(lift), s.Y(-3)), s.GroupPressed(s.Shadow(s.BoxShadow{}), s.Y(-1)))
}

// showWall uses the same entries in Explore and below the day's episodes.
// The shelf that sent a cover to the detail page must also get it back.
type showWall struct {
	*desk
	key   func(show) coverKey
	facts func(show) string
	open  func(show)
}

func (w showWall) cell(v *ui.Store[show], bare bool, in entrance) {
	title := func() string { return v.Get().entry.Title }
	label := func() string {
		if v.Get().id != 0 {
			return title() + "，在追番里"
		}
		return title()
	}
	facts := ui.NewMemo(func() string { return w.facts(v.Get()) })
	caption := func() {
		ui.Row().Style(s.Align(s.Start), s.Gap(4), s.MinWidth(0)).Children(func() {
			ui.Show(func() bool { return v.Get().id != 0 }, func() {
				ui.Row().AccessHidden(true).Style(s.Height(20), s.NoShrink(true), s.TextColor(accent)).Children(func() { glyph(iconFollowed, 14) })
			})
			ui.Text(title).Style(strong, s.Grow(1), s.Basis(0), s.MinWidth(0), s.MaxLines(2), s.Balance(true), s.TextAlign(s.Start)).TooltipTruncated()
		})
		ui.Show(func() bool { return facts.Get() != "" }, func() {
			ui.Spans(func() []ui.Span {
				// In a pair, the score is the figure readers compare across a row.
				score, detail, both := strings.Cut(facts.Get(), "　")
				if !both {
					return []ui.Span{{Text: score}}
				}
				return []ui.Span{{Text: score, Style: s.Of(s.TextColor(soft), s.FontWeight(s.Semibold))}, {Text: "　" + detail}}
			}).Style(small, cut, s.FontFeatures("tnum"), s.TextAlign(s.Start)).TooltipTruncated()
		})
	}
	ui.Box().Style(s.MinWidth(0), settle).Children(func() {
		b := in.apply(ui.ButtonBase().Group().Label(label).Description(facts).OnClick(func() { w.open(v.Peek()) }).ContextMenu(w.showMenu(v))).Style(
			s.Direction(s.Vertical), s.Align(s.Stretch), s.Width(s.Fill), s.MinWidth(0), s.Radius(tileRadius))
		if bare {
			b.Style(s.Justify(s.Center), s.Height(cardHeight), s.Padding(0, 16), s.Gap(4), fadeColors, s.Background(surface),
				s.Hover(s.Background(raised)), s.Pressed(s.Background(raisedUp))).Children(caption)
			return
		}
		b.Style(s.Justify(s.Start)).Children(func() {
			posterFrame().Children(func() {
				w.showPicture(v.Get, w.key, 152, 228, tileRadius, nil, s.Insets(0))
			})
			ui.Column().Style(s.Height(tileText), s.PaddingTop(8), s.Gap(4), s.NoShrink(true)).Children(caption)
		})
	})
}

// showPicture keeps the same flight identity as the cover arrives or fails.
func (d *desk) showPicture(v func() show, key func(show) coverKey, w, h, radius float32, mark func(), place s.Attr) {
	type look struct {
		calendarCover
		tone tone
		key  coverKey
	}
	ui.DynamicOn(func() look { v := v(); return look{d.coverOf(v), v.tone(), key(v)} }, func(l look) {
		var el ui.Element
		switch {
		case l.file != "":
			el = d.artAt(l.tone, l.file, w, h, coverSide)
		case l.missing:
			el = d.sleeve(l.tone, h, mark)
		default:
			el = d.sleeve(l.tone, h, func() {})
		}
		// The shadow must travel with the cover, leaving no empty frame.
		el.Style(s.Position(s.Absolute), s.Radius(radius), s.Shadow(rest), carry(l.key, true), place)
	})
}

func showBar(w s.Length, h float32) {
	ui.Box().Style(s.Width(w), s.Height(h), s.Radius(h/2), s.Background(wash))
}

func (d *desk) wallShape(rows int) {
	ui.DynamicOn(func() int { return showGrid(d.room(), false).cols }, func(n int) {
		d.showColumns(false).AccessHidden(true).Style(fade).Children(func() {
			for range rows * n {
				ui.Column().Style(s.MinWidth(0)).Children(func() {
					ui.Box().Style(s.Width(s.Fill), s.AspectRatio(2.0/3), s.Radius(tileRadius), s.Background(wash))
					ui.Column().Style(s.Height(tileText), s.PaddingTop(12), s.Gap(12)).Children(func() {
						showBar(s.Percent(84), 12)
						showBar(s.Percent(60), 10)
					})
				})
			}
		})
	})
}

// showTint takes a little of the first cover's color into the header.
func (d *desk) showTint(page pageKind, first func() (show, bool)) *ui.Memo[s.Color] {
	type source struct {
		calendarCover
		tone  tone
		title string
		none  bool
	}
	fallback := ui.NewSignal(raised)
	look := ui.NewSignal(coverLook{})
	ui.OnCleanup(func() {
		if d.wallColor.Peek().look == look {
			d.wallColor.Set(wallColor{})
		}
	})
	ui.Watch(func() source {
		if v, ok := first(); ok {
			return source{d.coverOf(v), v.tone(), v.entry.Title, false}
		}
		return source{none: true}
	}, func(v, _ source) {
		fallback.Set(raised)
		look.Set(coverLook{})
		d.wallColor.Set(wallColor{page, v.title, look})
		switch {
		case v.none:
			return
		case v.missing:
			fallback.Set(v.tone.color())
		case v.file != "":
			d.resolveCoverLook(v.file, v.tone, look, d.heroRequest())
		}
	})
	// Resolve the current side of the theme here. Each cover can bring
	// a different hue; LightDark pairs are for a fixed palette.
	return ui.NewMemo(func() s.Color {
		t := d.c.Theme()
		color := t.Resolve(fallback.Get())
		if v := look.Get(); v != (coverLook{}) {
			sat := min(max(v.sat*0.5, 0.07), 0.40)
			light := 0.89
			if t.Dark {
				light = 0.23
			}
			color = hsl(v.hue, sat, light)
		}
		return color.Mix(t.Resolve(ground), 0.52)
	})
}

func (d *desk) stripSelection() s.Attr {
	return s.Of(s.Radius(stripRadius), s.Shadow(rest), s.Background(func() s.Color {
		if d.c.Theme().Dark {
			return raisedUp
		}
		return surface
	}))
}

func (d *desk) showBackdrop(tint *ui.Memo[s.Color]) {
	ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
		s.Height(func() s.Length { return s.Px(d.c.Size().Get().Height * 0.40) }),
		s.Background(tint), blend).Children(func() {
		ui.Box().Style(cover, ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{{Color: groundUp, At: 0}, {Color: ground, At: 1}}}))
	})
}
