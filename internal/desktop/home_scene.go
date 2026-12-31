package desktop

import (
	"fmt"
	"math"
	"slices"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

// sceneSizes are the sizes of the scene on the home page. Its picture is laid
// out as on the page of a series, so that it stays in place between the two.
type sceneSizes struct {
	heroMetrics
	high   float32 // of the scene with what stands on it
	bottom float32 // where the text ends
	row    float32 // where the row begins
	cardW  float32
	cardH  float32
	gap    float32
	text   float32 // the width of the text
}

func sceneOf(m heroMetrics, row bool) sceneSizes {
	k := (m.heroH - 458) / (645 - 458)
	between := func(small, wide float32) float32 { return float32(math.Round(float64(small + (wide-small)*k))) }
	z := sceneSizes{
		heroMetrics: m, bottom: between(316, 482), row: between(378, 548), cardW: 224, cardH: 126, gap: 16, text: 540,
	}
	if m.small {
		z.cardW, z.cardH, z.gap, z.text = 188, 106, 12, 390
	}
	// Keep room for the whole caption and use the same rhythm before the
	// next shelf, whether the screen is wide or only one row is showing.
	z.high = z.row + z.cardH + 76
	if !row {
		z.high, z.bottom = between(420, 609), between(352, 517)
	} else if h := z.row - 44 - z.coverTop; h < z.coverH {
		// Keep the poster centered over the right side, clear of both
		// chevrons, even just after the change to the larger cover.
		w := float32(math.Round(float64(h * 2 / 3)))
		inset := (z.coverW - w) / 2
		z.coverLeft, z.coverRight = z.coverLeft+inset, z.coverRight+inset
		z.coverW, z.coverH = w, h
	}
	return z
}

// sceneLook is what the pictures of a series say about the colors and the
// title over them.
type sceneLook struct {
	backdrop *ui.Signal[backdropLook]
	cover    *ui.Signal[coverLook]
	logo     *ui.Signal[*chosenLogo]
}

func (d *desk) sceneLook(id domain.SeriesID) *sceneLook {
	v := d.front.looks[id]
	if v == nil {
		light, dark := washColors(0, 0, false, toneOf(id))
		v = &sceneLook{ui.NewSignal(backdropLook{hue: unread, light: light, dark: dark}), ui.NewSignal(defaultCoverLook(toneOf(id))), ui.NewSignal[*chosenLogo](nil)}
		d.front.looks[id] = v
	}
	return v
}

// followLook keeps the look of a series on its pictures. Every series of the
// row has one, so that it is there when it is chosen.
func (d *desk) followLook(v lead) {
	c, id := ui.Current(), v.key.series
	if id == 0 {
		return
	}
	k, on := d.sceneLook(id), true
	ui.OnCleanup(func() { on = false })
	alive := func() bool { return on }
	backdrop := func() string { return d.artOf(id).Backdrop }
	ui.Watch(backdrop, func(file, _ string) {
		if file != "" {
			d.resolveBackdropLook(file, v.tone(), k.backdrop, func() bool { return on && d.artOf(id).Backdrop == file })
		}
	})
	if v.cover != "" {
		d.resolveCoverLook(v.cover, v.tone(), k.cover, alive)
	}
	type need struct {
		logos string
		look  backdropLook
		dark  bool
		scale float32
	}
	ui.Watch(func() need {
		a := d.artOf(id)
		if a.Backdrop == "" || len(a.Logos) == 0 {
			return need{}
		}
		b := k.backdrop.Get()
		if b.hue == unread {
			return need{}
		}
		return need{fmt.Sprintf("%q", a.Logos), b, c.Theme().Dark || b.darkLeft, c.Scale().Get()}
	}, func(n, _ need) {
		if n.logos == "" {
			k.logo.Set(nil)
			return
		}
		wash := n.look.light
		if n.dark {
			wash = n.look.dark
		}
		logos := d.picturesOf(id).Peek().Logos
		d.resolveLogo(logos, n.dark, wash, n.look.hue, n.look.hasHue, n.scale, k.logo, func() bool {
			return on && slices.Equal(logos, d.picturesOf(id).Peek().Logos) && (c.Theme().Dark || k.backdrop.Peek().darkLeft) == n.dark
		})
	})
}

// nightly reports whether a dark picture lies under the text of a light window.
func (d *desk) nightly(v lead) bool {
	return v.key.series != 0 && d.artOf(v.key.series).Backdrop != "" && d.sceneLook(v.key.series).backdrop.Get().darkLeft
}

// wideSide is the longer side a wide picture is read at, in steps, so that a
// window that grows does not read it for each frame.
func wideSide(m heroMetrics, scale float32) int {
	return max(512, (int(math.Ceil(float64(m.imgW*scale)))+255)/256*256)
}

// sceneBackdrop is the picture of the chosen series, or what stands in for it.
func (d *desk) sceneBackdrop(v lead, coming bool, sizes *ui.Memo[sceneSizes]) {
	c, id := ui.Current(), v.key.series
	k := d.sceneLook(id)
	wide := func() string {
		if id == 0 {
			return ""
		}
		return d.artOf(id).Backdrop
	}
	wash := func(dark bool) s.Color {
		switch b := k.backdrop.Get(); {
		case wide() != "" && (dark || b.darkLeft):
			return b.dark
		case wide() != "":
			return b.light
		case v.cover != "" && dark:
			return k.cover.Get().darkWash
		case v.cover != "":
			return k.cover.Get().lightWash
		}
		return c.Theme().Resolve(v.tone().color())
	}
	ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Top(0), s.Right(0),
		s.Left(func() s.Length {
			// A dark picture would stain the glass of the light sidebar.
			if !c.Theme().Dark && d.nightly(v) {
				return s.Px(d.side.Get())
			}
			return s.Px(0)
		}),
		s.Height(func() s.Length { return s.Px(d.heroMetrics().heroH) }), crossfade,
	).Children(func() {
		ui.Box().Style(cover, s.Overflow(s.Clip), carry(v.origin(), false)).Children(func() {
			ui.Box().Style(cover, s.Background(func() s.Color { return wash(c.Theme().Dark) }), blend)
			ui.DynamicOn(wide, func(file string) {
				if file == "" {
					if v.cover == "" {
						scenery(v.tone(), true).Style(s.Left(func() s.Length { return s.Px(d.side.Get()) }))
						return
					}
					live(ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Width(func() s.Length { return s.Px(d.heroMetrics().imgW) })),
						func() { k.cover.Get(); c.Theme() }, func(p *ui.Painter, r ui.Rect) { p.FillGradient(r, k.cover.Peek().gradient(p.Theme().Dark, 180), 0) })
					return
				}
				ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Overflow(s.Clip),
					s.Width(func() s.Length { return s.Px(d.heroMetrics().imgW) }), s.Height(func() s.Length { return s.Px(d.heroMetrics().imgH) }),
				).Children(func() {
					ui.DynamicOn(func() int { return wideSide(d.heroMetrics(), c.Scale().Get()) }, func(side int) {
						in := fade
						if coming {
							in = settleIn
						}
						d.filled(file, side, in, v.tone(), true)
					})
				})
			})
			live(ui.Box().Style(cover), func() {
				d.heroMetrics()
				wash(c.Theme().Dark)
			}, func(p *ui.Painter, r ui.Rect) {
				m, dark := d.heroMetricsPeek(), p.Theme().Dark
				paintScene(p, r, m, ui.Untrack(func() s.Color { return wash(dark) }), ui.Untrack(wide) != "", !dark && ui.Untrack(func() bool { return d.nightly(v) }), v.cover == "")
			})
			ui.Show(func() bool { return wide() == "" && v.cover != "" }, func() {
				ui.Box().Style(s.Position(s.Absolute), s.Top(func() float32 { return sizes.Get().coverTop }),
					s.Right(func() float32 { return sizes.Get().coverRight }),
					s.Width(func() s.Length { return s.Px(sizes.Get().coverW) }), s.Height(func() s.Length { return s.Px(sizes.Get().coverH) }),
					s.Radius(14), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(4, 8, 24, .28)})).Children(func() {
					// Use the same two decode sizes as the detail view during resize.
					ui.DynamicOn(func() float32 { return d.heroMetrics().coverH }, func(h float32) {
						d.art(v.tone(), v.cover, h*2/3, h).Style(cover, s.Radius(14), carry(coverKey{series: id}, true))
					})
				})
			})
		})
	})
}

func (v coverLook) gradient(dark bool, angle float32) ui.LinearGradient {
	if dark {
		return ui.LinearGradient{Angle: angle, From: v.darkTop, To: v.darkBot}
	}
	return ui.LinearGradient{Angle: angle, From: v.lightTop, To: v.lightBot}
}

// paintScene lets the picture run into the color beside it and the ground
// below. Under a night picture in a light window that color goes on further
// down, for the text on it is white.
func paintScene(p *ui.Painter, r ui.Rect, m heroMetrics, wash s.Color, pictured, night, plain bool) {
	band := func(x, y, w, h, angle float32, stops []ui.GradientStop) {
		p.FillGradient(ui.Rect{X: r.X + x, Y: r.Y + y, W: w, H: h}, ui.LinearGradient{Angle: angle, Stops: stops}, 0)
	}
	left := r.W - m.imgW
	end := min(m.imgH, m.heroH-20) // of the picture, or where it has to be gone
	switch {
	case pictured:
		band(left, 0, float32(math.Round(float64(m.imgW*0.62))), min(m.imgH, m.heroH), 90, washLeftStops(wash, 1))
		if p.Theme().Dark {
			p.Fill(r, s.RGBA(8, 10, 20, 0.14), 0)
		}
	case plain:
		x := r.W - m.areaW
		band(x, 0, m.areaW, m.heroH, 90, []ui.GradientStop{{Color: wash, At: 0}, {Color: wash.Alpha(.96), At: .24}, {Color: wash.Alpha(.84), At: .45}, {Color: wash.Alpha(.6), At: .56}, {Color: wash.Alpha(0), At: .74}})
		band(x, 0, m.areaW, 155, 180, []ui.GradientStop{{Color: wash.Alpha(.7), At: 0}, {Color: wash.Alpha(0), At: 1}})
	default:
		band(left, 0, m.imgW, m.heroH, 90, washLeftStops(wash, 0.88))
	}
	ground := p.Theme().Resolve(ground)
	if plain && !pictured {
		band(0, 0, r.W, m.heroH, 180, []ui.GradientStop{
			{Color: ground.Alpha(0), At: .45}, {Color: ground.Alpha(.18), At: .62}, {Color: ground.Alpha(.74), At: .79}, {Color: ground, At: .94}})
		return
	}
	if night {
		h := end * 0.4
		band(0, end-h, r.W, h, 180, groundBottomStops(wash, 0.95))
		p.Fill(ui.Rect{X: r.X, Y: r.Y + end - 1, W: r.W, H: m.heroH - end + 1}, wash, 0)
		band(0, m.heroH-75, r.W, 77, 180, groundBottomStops(ground, 0.88))
	} else {
		y := end * 0.52
		h := m.heroH - y + 2
		solid := (end - y) / h
		if !pictured {
			solid = 0.86
		}
		band(0, y, r.W, h, 180, groundBottomStops(ground, solid))
	}
	if !plain {
		band(0, 0, r.W, 90, 180, washTopStops(wash))
	}
}

// filled shows a wide picture in all of its parent once it is read. A picture
// at hand is there at once, unless the page comes in with it.
func (d *desk) filled(file string, side int, in s.Attr, t tone, stage bool) {
	img := d.gallery.illustrated(picture{file, side}, t, stage)
	ready := img.Peek() != nil
	ui.Show(func() bool { return img.Get() != nil }, func() {
		el := ui.Image(func() ui.ImageSource { return img.Get() }).Fit(ui.Cover).AccessHidden(true).Style(cover, s.Width(s.Fill), s.Height(s.Fill))
		if !ready {
			el.Style(in)
		}
	})
}

// sceneText is the title, the episode and the buttons over the picture.
func (d *desk) sceneText(v lead, small bool, sizes *ui.Memo[sceneSizes]) {
	id := v.key.series
	ui.DynamicOn(func() *chosenLogo {
		if id == 0 || d.artOf(id).Backdrop == "" {
			return nil
		}
		return d.sceneLook(id).logo.Get()
	}, func(logo *chosenLogo) {
		if logo != nil && logo.bitmap != nil {
			w, h, _ := logoDisplaySize(logo.w, logo.h, small)
			// A vertical wordmark shares the space above the playback
			// controls with the optional consent prompt.
			controls := float32(12 + 24 + 20 + 52)
			if small {
				controls = 12 + 24 + 16 + 44
			}
			room := func() float32 { return min(h, sizes.Get().bottom-pageTop-d.stripSpace()-controls-8) }
			ui.Image(logo.bitmap).Fit(ui.Contain).Role(ui.RoleHeading).Label(v.title).Style(
				s.Width(func() s.Length { return s.Px(w * room() / h) }), s.Height(func() s.Length { return s.Px(room()) }),
				s.MarginLeft(-2), s.NoShrink(true), fade)
			return
		}
		size := float32(52)
		if utf8.RuneCountInString(v.title) > 16 {
			size = 38
		}
		if small {
			size = float32(math.Round(float64(size * 0.7)))
		}
		ui.Text(v.title).Role(ui.RoleHeading).Style(s.FontSize(size), s.FontWeight(s.Bold), s.TextColor(heroFill), s.LineHeight(1.22), s.MaxLines(2), s.LetterSpacing(-.6), fade).TooltipTruncated()
	})
	gap, font, z, icon := float32(20), float32(16), huge52, float32(44)
	if small {
		gap, font, z, icon = 16, 15, large44, 40
	}
	ui.Row().Style(s.MarginTop(12), s.Gap(10), s.FontSize(font), s.FontFeatures("tnum"), s.FixedLineHeight(24), s.Width(s.Fill)).Children(func() {
		ui.Text(v.name).Style(s.FontWeight(s.Semibold), s.TextColor(heroFill), s.NoShrink(true))
		sub := v.sub
		if sub == "" && (v.kind == leadStarted || v.kind == leadNew) {
			sub = v.note
		}
		if sub != "" && sub != v.name {
			ui.Box().AccessHidden(true).Style(s.Size(s.Px(3)), s.NoShrink(true), s.Radius(1.5), s.Background(soft.Alpha(.66)))
			ui.Text(sub).Style(s.TextColor(soft), cut, s.MinWidth(0)).TooltipTruncated()
		}
	})
	ui.Row().Style(s.Gap(10), s.MarginTop(gap), s.NoShrink(true)).Children(func() {
		page := func() { d.openSeries(id, "") }
		if v.kind >= leadWaiting {
			button("番剧页", dressing{dress: secondary, size: z, icon: iconList}, page).Style(s.Background(washDown), s.Hover(s.Background(wash)))
		} else {
			label := "继续播放"
			switch v.kind {
			case leadNext, leadNew:
				label = "播放下一集"
			case leadAdded:
				label = "开始播放"
			}
			heroButton(label, iconPlay, !small, func() { d.play(v.request(), v.origin()) }).Disabled(!v.plays())
			if id != 0 {
				roundButton("番剧页", iconList, icon, dressing{dress: glassy}, page)
			} else {
				roundButton("去确认", iconQuestion, icon, dressing{dress: glassy}, func() { d.open(route{page: pagePending}) })
			}
		}
		roundButton("更多", iconMore, icon, dressing{dress: glassy}, nil).PopoverMenuButton(func(m *ui.Menu) { d.leadMenu(m, v) })
	})
}

func (d *desk) leadMenu(m *ui.Menu, v lead) {
	d.collectionMenu(m, d.seriesSubject(v.key.series))
	switch v.kind {
	case leadStarted:
		m.Item("从头播放").Disabled(v.away).OnClick(func() {
			r := v.request()
			r.StartOver = true
			d.play(r, v.origin())
		})
	case leadWaiting, leadSeen:
		m.Item("重看").Disabled(v.away).OnClick(func() { d.play(app.PlayRequest{SeriesID: v.key.series, StartOver: true}, v.origin()) })
	case leadAdded:
		m.Item("全部标记为看过").OnClick(func() { d.watchAll(v.key.series, true) })
	}
	if v.episode != 0 {
		m.Item("标记为看过").OnClick(func() { d.watched(true, v.episode) })
	}
	if v.path != "" {
		m.Separator()
		m.Item("在访达中显示").OnClick(func() { d.Reveal(v.path) })
	}
}
