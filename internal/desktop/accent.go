package desktop

import (
	"cmp"
	"fmt"
	"image"
	_ "image/jpeg" // covers are read with image.Decode
	_ "image/png"
	"math"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

// shades is an accent as each theme shows it.
type shades struct{ light, dark s.Color }

var (
	standard = shades{s.Hex("#3558BD"), s.Hex("#FFDC9A")}
	// onArt is the accent over pictures, which are dark in both themes.
	onArt = ui.NewThemeKey[s.Color]()
)

const readable = 4.5 // the contrast text needs

// shadesOf keeps a color as it is as far as text in it stays readable on the
// cards of both themes.
func shadesOf(c s.Color) shades {
	light, dark, _ := raised.Pair()
	return shades{until(c, light, -0.01), until(c, dark, 0.01)}
}

// until makes c lighter or darker by steps of its lightness until it stands
// out from ground.
func until(c, ground s.Color, step float64) s.Color {
	h, sat, l := toHSL(c)
	for contrast(c, ground) < readable && l+step > -1 && l+step < 2 {
		l += step
		c = hsl(h, sat, min(max(l, 0), 1))
	}
	return c
}

// textOn is the ink for text on a fill.
func textOn(c s.Color) s.Color {
	if contrast(white, c) >= readable {
		return white
	}
	return onWhite
}

// coverShades turns the main hue of a picture into an accent, a deep one for
// light pages and a pale one for dark pages.
func coverShades(hue, sat float64) shades {
	v := shadesOf(hsl(hue, min(sat+0.15, 0.8), 0.32))
	v.dark = hsl(hue, min(sat+0.25, 0.9), 0.76)
	return v
}

// chosen is the accent the settings name.
func (d *desk) chosen() shades {
	if v := d.prefs.Get().Accent; v != settings.AccentDefault {
		return shadesOf(s.Hex(v))
	}
	return standard
}

// wallColor comes from the same analysis as the wash behind the calendar
// or Explore filters. Scrolling and hovering do not select another picture.
type wallColor struct {
	page  pageKind
	title string
	look  *ui.Signal[coverLook]
}

type accentChoice struct {
	color  shades
	source string
}

// follow keeps a single choice for the main and settings windows. A page
// without a subject always returns to the user's own color.
func (d *desk) follow() {
	type source struct {
		accentChoice
		file     string
		title    string
		tone     tone
		backdrop bool
	}
	want := ui.NewMemo(func() source {
		v := source{accentChoice: accentChoice{d.chosen(), "使用所选强调色"}}
		if !d.prefs.Get().AccentFromCover {
			return v
		}
		if on := d.subject(); on != nil {
			v.file, v.title, v.tone = on.CoverPath, on.Title+" · 封面", toneOf(on.ID)
			bp := d.backdropFor(on.ID)
			if d.at.Get().page == pageHome && d.player.Get() == nil {
				bp = d.artOf(on.ID).Backdrop
			}
			if bp != "" {
				v.file, v.title, v.backdrop = bp, on.Title+" · 横图", true
			}
			if v.file == "" {
				if a, ok := toneShades(toneOf(on.ID)); ok {
					v.accentChoice = accentChoice{a, on.Title + " · 占位图"}
				}
			}
		} else if d.player.Get() == nil {
			if w := d.wallColor.Get(); w.page == d.at.Get().page && w.look != nil {
				if c := w.look.Get(); c.hasHue {
					v.accentChoice = accentChoice{coverShades(c.hue, c.sat), w.title + " · 封面"}
				}
			}
		}
		return v
	})
	target := ui.NewSignal(accentChoice{standard, ""})
	ui.Watch(want.Get, func(v, _ source) {
		if v.file == "" {
			target.Set(v.accentChoice)
			return
		}
		current := d.heroRequest()
		show := func(hue, sat float64, ok bool) {
			if !current() {
				return
			}
			if ok {
				target.Set(accentChoice{coverShades(hue, sat), v.title})
			} else {
				target.Set(v.accentChoice)
			}
		}
		if v.backdrop {
			d.backdropLook(v.file, v.tone, func(c backdropLook) { show(c.hue, c.sat, c.hasHue) })
		} else {
			d.coverLook(v.file, v.tone, func(c coverLook) { show(c.hue, c.sat, c.hasHue) })
		}
	})
	transition := ui.Animation{Duration: 220 * time.Millisecond, Ease: glide, Oklab: true}
	light := ui.NewAnimatedColor(standard.light, transition)
	dark := ui.NewAnimatedColor(standard.dark, transition)
	ui.Watch(func() accentChoice {
		if a := d.preview.Get(); a != (shades{}) {
			return accentChoice{a, ""}
		}
		v := target.Get()
		if !d.prefs.Get().AccentFromCover {
			v.source = ""
		}
		return v
	}, func(v, _ accentChoice) {
		d.accentSource.Set(v.source)
		if v.source == "" || ui.Untrack(d.c.Preferences).ReduceMotion {
			light.Jump(v.color.light)
			dark.Jump(v.color.dark)
		} else {
			light.Set(v.color.light)
			dark.Set(v.color.dark)
		}
	})
	ui.Watch(func() shades { return shades{light.Get(), dark.Get()} }, func(v, _ shades) { d.shades.Set(v) })
}

// subject is the series the window is about: the one playing or open, else
// the one that leads the home page.
func (d *desk) subject() *domain.Series {
	if p := d.player.Get(); p != nil {
		if b := p.bill.Get(); b != nil && b.series != nil {
			return b.series
		}
		return nil
	}
	v := d.shelf.Get()
	if v == nil {
		return nil
	}
	if r := d.at.Get(); r.page == pageSeries {
		// The page can already be showing a cover newer than the shelf.
		d.backdrops.Get()
		if det := d.details[r.series]; det != nil {
			return &det.card.Series
		}
		for i := range v.cards {
			if v.cards[i].Series.ID == r.series {
				return &v.cards[i].Series
			}
		}
		return nil
	} else if r.page != pageHome {
		return nil
	}
	at := d.front.at.Get().series
	for i := range v.cards {
		if v.cards[i].Series.ID == at {
			return &v.cards[i].Series
		}
	}
	if len(v.next) > 0 && v.next[0].Series != nil {
		return v.next[0].Series
	}
	if len(v.added) > 0 {
		return &v.added[0].Series
	}
	return nil
}

// toneShades is the accent beside a series without a cover. A gray one gives
// none.
func toneShades(t tone) (_ shades, ok bool) {
	_, c, _ := t.color().Pair()
	hue, sat, _ := toHSL(c)
	if sat < 0.08 {
		return shades{}, false
	}
	return coverShades(hue, sat+0.2), true
}

// mainHue finds the hue that colors most of a picture, and how strong it is.
// It finds none in a picture that is all but gray.
//
// It comes from Sukimi Desktop. See NOTICE.
func mainHue(img image.Image) (hue, sat float64, ok bool) {
	b := img.Bounds()
	if b.Empty() {
		return 0, 0, false
	}
	const bins, grid = 24, 32
	var all [bins]struct{ weight, x, y, sat float64 }
	total := 0.0
	for gy := range grid {
		for gx := range grid {
			r, g, bl, _ := img.At(b.Min.X+(2*gx+1)*b.Dx()/(2*grid), b.Min.Y+(2*gy+1)*b.Dy()/(2*grid)).RGBA()
			h, sat, l := toHSL(s.RGB(uint8(r>>8), uint8(g>>8), uint8(bl>>8)))
			w := sat * (1 - math.Abs(2*l-1))
			v := &all[int(h/360*bins)%bins]
			v.weight += w
			v.x += w * math.Cos(h*math.Pi/180)
			v.y += w * math.Sin(h*math.Pi/180)
			v.sat += w * sat
			total += w
		}
	}
	top := all[0]
	for _, v := range all {
		if cmp.Compare(v.weight, top.weight) > 0 {
			top = v
		}
	}
	if total/(grid*grid) < 0.04 {
		return 0, 0, false
	}
	hue = math.Atan2(top.y, top.x) * 180 / math.Pi
	if hue < 0 {
		hue += 360
	}
	return hue, top.sat / top.weight, true
}

// contrast is the ratio WCAG defines, from 1 to 21.
func contrast(a, b s.Color) float64 {
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

func luminance(c s.Color) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// toHSL gives the hue from 0 to 360, the rest from 0 to 1.
func toHSL(c s.Color) (h, sat, l float64) {
	r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
	hi, lo := max(r, g, b), min(r, g, b)
	l = (hi + lo) / 2
	d := hi - lo
	if d == 0 {
		return 0, 0, l
	}
	sat = min(d/(1-math.Abs(2*l-1)), 1)
	switch hi {
	case r:
		h = math.Mod((g-b)/d+6, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	return h * 60, sat, l
}

func hsl(h, sat, l float64) s.Color {
	f := func(n float64) uint8 {
		k := math.Mod(n+h/30, 12)
		return uint8(math.Round(255 * (l - sat*min(l, 1-l)*max(-1, min(k-3, 9-k, 1)))))
	}
	return s.RGB(f(0), f(8), f(4))
}

// presets are the accents on offer beside the app's own.
var presets = []struct{ name, color string }{
	{"蓝", "#3f7be8"}, {"青", "#1f9e93"}, {"绿", "#4b9f4a"}, {"橙", "#e07f33"}, {"红", "#dc4f58"}, {"粉", "#d95c98"}, {"紫", "#8d68d8"},
}

const swatchSize = 26

// accents is the row of settings that chooses the accent.
func (d *desk) accents() {
	use := func(v string) {
		d.set(func(p *settings.Settings) { p.Accent, p.AccentFromCover = v, false })
	}
	// While covers decide, none of them does.
	is := func(v string) bool { p := d.prefs.Get(); return !p.AccentFromCover && p.Accent == v }
	own := func() bool {
		v := d.prefs.Get().Accent
		return v != settings.AccentDefault && !slices.ContainsFunc(presets, func(p struct{ name, color string }) bool { return p.color == v })
	}
	ui.Row().Style(s.MinHeight(52), s.Padding(6, 14), s.Gap(8)).Children(func() {
		ui.Text("强调色").Style(s.FontWeight(s.Medium), s.Grow(1))
		ui.RadioGroup(func() {
			swatch("默认", func() bool { return is(settings.AccentDefault) }, func() shades { return standard }).OnClick(func() { use(settings.AccentDefault) })
			for _, v := range presets {
				look := shadesOf(s.Hex(v.color))
				swatch(v.name, func() bool { return is(v.color) }, func() shades { return look }).OnClick(func() { use(v.color) })
			}
		}).Label("强调色").FocusGroup(ui.Horizontal|ui.Vertical).Style(s.Direction(s.Horizontal), s.Gap(4))
		open := ui.NewSignal(false)
		toggle := func() { open.Set(!open.Peek()) }
		ui.Show(own, func() {
			swatch("自定义颜色", func() bool { return is(d.prefs.Get().Accent) }, d.chosen).OnClick(toggle)
		})
		b := button("自定义", dressing{dress: secondary, size: small32, open: open.Get}, toggle)
		floating(b, open, ui.Placement{Align: s.End}, 260, func() { d.customAccent() })
	})
}

func swatch(name string, on func() bool, look func() shades) ui.Element {
	b := ui.ButtonBase().Role(ui.RoleRadio).Checked(on).Label(name).Tooltip(func() string { return name }).Style(s.Size(s.Px(swatchSize)), s.Radius(swatchSize/2), s.NoShrink(true))
	over := hovering(b)
	return live(b, func() { on(); over(); look() }, func(p *ui.Painter, r ui.Rect) {
		c := look().light
		if p.Theme().Dark {
			c = look().dark
		}
		inset := float32(4)
		if on() {
			p.Border(r, c, 2, r.H/2)
			inset = 5
		} else if over() {
			inset = 3
		}
		p.Fill(ui.Rect{X: r.X + inset, Y: r.Y + inset, W: r.W - 2*inset, H: r.H - 2*inset}, c, r.H/2-inset)
	})
}

func (d *desk) followColor() {
	d.flag("跟随番剧取色", "跟随首页主图、当前番剧，或日历和探索的首张封面。其他页面使用所选强调色。", func(v *settings.Settings) *bool { return &v.AccentFromCover })()
	ui.Show(func() bool { return d.prefs.Get().AccentFromCover }, func() {
		ui.Row().Style(s.Padding(0, rowInset, 12), s.Gap(6)).Children(func() {
			ui.Box().AccessHidden(true).Style(s.Size(10), s.Radius(5), s.Background(accent), s.NoShrink(true))
			ui.Text(func() string { return "当前 · " + d.accentSource.Get() }).Style(small, cut, s.MinWidth(0)).Tooltip(d.accentSource.Get)
		})
	})
}

// customAccent picks any color by its hue, how strong it is, or its code. The
// windows follow at once, and the file is written when the hand rests.
func (d *desk) customAccent() {
	c := ui.Current()
	start := d.shades.Peek().light
	if v := d.prefs.Peek().Accent; v != settings.AccentDefault {
		start = s.Hex(v)
	}
	h, sat, l := toHSL(start)
	hue, strength := ui.NewSignal(h), ui.NewSignal(sat*100)
	color := start
	code := ui.NewSignal(codeOf(start))
	var cancel func()
	save := func() {
		if cancel != nil {
			cancel()
			cancel = nil
			v := codeOf(color)
			d.set(func(p *settings.Settings) { p.Accent, p.AccentFromCover = v, false })
			d.preview.Set(shades{})
		}
	}
	ui.OnCleanup(save)
	show := func(v s.Color) {
		color = v
		d.preview.Set(shadesOf(v))
		if cancel != nil {
			cancel()
		}
		cancel = c.After(250*time.Millisecond, save)
	}
	slid := func() {
		// The very dark and the very pale show no hue to choose.
		show(hsl(hue.Peek(), strength.Peek()/100, min(max(l, 0.3), 0.7)))
		code.Set(codeOf(color))
	}
	bar := func(name string, value *ui.Signal[float64], hi float64, read func(), colors func(k float64) s.Color) {
		ui.Column().Style(s.Gap(2)).Children(func() {
			ui.Text(name).Style(small, s.PaddingLeft(2))
			e := drawSlider(ui.SliderBase(value, 0, hi, ui.SliderOptions{Step: 1}), value, func() (float64, float64) { read(); return 0, hi }, func(p *ui.Painter, t ui.Rect, _ float32) {
				stops := make([]ui.GradientStop, 13)
				for i := range stops {
					k := float64(i) / 12
					stops[i] = ui.GradientStop{Color: colors(k), At: float32(k)}
				}
				p.FillGradient(t, ui.LinearGradient{Angle: 90, Stops: stops}, t.H/2)
			})
			e.Label(name).OnChange(slid)
		})
	}
	ui.Column().Style(s.Padding(6, 8, 8, 8), s.Gap(8)).Children(func() {
		bar("色相", hue, 359, func() { strength.Get() }, func(k float64) s.Color { return hsl(k*359, max(strength.Peek()/100, 0.25), 0.55) })
		bar("浓淡", strength, 100, func() { hue.Get() }, func(k float64) s.Color { return hsl(hue.Peek(), k, 0.55) })
		ui.Row().Style(s.Gap(10), s.PaddingTop(4)).Children(func() {
			ui.Text("色值").Style(small, s.PaddingLeft(2), s.Grow(1))
			look(ui.TextInputBase(code).Label("色值").OnChange(func() {
				v := strings.ToLower(strings.TrimSpace(code.Peek()))
				if !strings.HasPrefix(v, "#") {
					v = "#" + v
				}
				if !settings.IsColor(v) {
					return // still typing
				}
				var next float64
				next, sat, l = toHSL(s.Hex(v))
				hue.Set(min(next, 359))
				strength.Set(sat * 100)
				show(s.Hex(v))
			})).Style(s.Width(112), s.Height(32), s.FontSize(13))
		})
	})
}

func codeOf(c s.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
