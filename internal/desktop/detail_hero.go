package desktop

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"image"
	"image/draw"
	"math"
	"os"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

// Eleven eased stops shared by the hero edge and bottom gradients.
var heroEaseStops = [11]float32{1, .972, .896, .784, .648, .5, .352, .216, .104, .028, 0}

var heroTopAlphas = [9]float32{.550, .526, .464, .376, .275, .174, .086, .024, 0}

// unread is the hue of a picture that nobody has looked at yet. A logo waits
// for it: which one can be read depends on the colors.
const unread = -1

type backdropLook struct {
	hue      float64
	sat      float64
	hasHue   bool
	darkLeft bool // left half of the picture is clearly dark
	light    s.Color
	dark     s.Color
}

type coverLook struct {
	hue       float64
	sat       float64
	hasHue    bool
	lightWash s.Color
	darkWash  s.Color
	lightTop  s.Color
	lightBot  s.Color
	darkTop   s.Color
	darkBot   s.Color
}

type logoMeta struct {
	ok      bool
	w, h    int
	mono    bool
	samples []s.Color
}

type chosenLogo struct {
	file   string
	bitmap *ui.Bitmap
	w, h   int
}

type logoKey struct {
	file    string
	tint    s.Color
	tinted  bool
	maxSide int
}

// artAnalysisCache caches decoded image analyses on the main thread.
type artAnalysisCache struct {
	backdrops map[string]backdropLook
	covers    map[string]coverLook
	logos     map[string]logoMeta
	bitmaps   map[logoKey]*ui.Bitmap
}

func newArtAnalysisCache() *artAnalysisCache {
	return &artAnalysisCache{
		backdrops: map[string]backdropLook{},
		covers:    map[string]coverLook{},
		logos:     map[string]logoMeta{},
		bitmaps:   map[logoKey]*ui.Bitmap{},
	}
}

func washColors(hue, sat float64, hasHue bool, fallback tone) (light, dark s.Color) {
	if !hasHue {
		_, c, _ := fallback.color().Pair()
		h, st, _ := toHSL(c)
		if st >= 0.05 {
			hue, sat = h, st+0.15
		} else {
			hue, sat = 222, 0.25
		}
	}
	light = hsl(hue, min(max(sat*0.9, 0.35), 0.6), 0.91)
	dark = hsl(hue, min(max(sat*0.75, 0.32), 0.56), 0.15)
	return light, dark
}

func defaultCoverLook(t tone) coverLook {
	lightWash, darkWash := washColors(0, 0, false, t)
	h, sat, _ := toHSL(lightWash)
	return coverLook{
		hue:       h,
		sat:       sat,
		hasHue:    true,
		lightWash: lightWash,
		darkWash:  darkWash,
		lightTop:  hsl(h, min(max(sat, 0.3), 0.5), 0.76),
		lightBot:  hsl(math.Mod(h+30, 360), min(max(sat*0.85, 0.25), 0.45), 0.84),
		darkTop:   hsl(h, min(max(sat, 0.28), 0.40), 0.40),
		darkBot:   hsl(math.Mod(h+35, 360), min(max(sat*0.85, 0.24), 0.34), 0.38),
	}
}

func analyzeBackdropFile(file string, fallback tone) backdropLook {
	data, err := os.ReadFile(file)
	if err != nil {
		l, dk := washColors(0, 0, false, fallback)
		return backdropLook{light: l, dark: dk}
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		l, dk := washColors(0, 0, false, fallback)
		return backdropLook{light: l, dark: dk}
	}
	return analyzeBackdropImage(img, fallback)
}

func analyzeBackdropImage(img image.Image, fallback tone) backdropLook {
	hue, sat, ok := mainHue(img)
	light, dark := washColors(hue, sat, ok, fallback)
	b := img.Bounds()
	darkLeft := false
	if !b.Empty() {
		const grid = 16
		halfW := max(1, b.Dx()/2)
		sum := 0.0
		for gy := range grid {
			for gx := range grid {
				x := b.Min.X + (2*gx+1)*halfW/(2*grid)
				y := b.Min.Y + (2*gy+1)*b.Dy()/(2*grid)
				r, g, bl, _ := img.At(x, y).RGBA()
				sum += luminance(s.RGB(uint8(r>>8), uint8(g>>8), uint8(bl>>8)))
			}
		}
		// Relative luminance below 0.16 reads as a dark scene under light text.
		darkLeft = sum/(grid*grid) < 0.16
	}
	return backdropLook{hue: hue, sat: sat, hasHue: ok, darkLeft: darkLeft, light: light, dark: dark}
}

func analyzeCoverFile(file string, fallback tone) coverLook {
	if file == "" {
		return defaultCoverLook(fallback)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return defaultCoverLook(fallback)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return defaultCoverLook(fallback)
	}
	return analyzeCoverImage(img, fallback)
}

func analyzeCoverImage(img image.Image, fallback tone) coverLook {
	hue, sat, ok := mainHue(img)
	lightWash, darkWash := washColors(hue, sat, ok, fallback)
	b := img.Bounds()
	if b.Empty() {
		return defaultCoverLook(fallback)
	}
	// An average of a half would mix its colors into gray.
	halfColor := func(y0, y1 int) (h, st float64) {
		half := image.NewRGBA(image.Rect(0, 0, 32, 32))
		for y := range 32 {
			for x := range 32 {
				half.Set(x, y, img.At(b.Min.X+(2*x+1)*b.Dx()/64, y0+(2*y+1)*(y1-y0)/64))
			}
		}
		if h, st, found := mainHue(half); found {
			return h, st
		}
		return hue, sat
	}
	mid := b.Min.Y + b.Dy()/2
	th, ts := halfColor(b.Min.Y, mid)
	bh, bs := halfColor(mid, b.Max.Y)
	softLight := func(h, st float64) s.Color { return hsl(h, min(max(st, 0.4), 0.55), 0.80) }
	softDark := func(h, st float64) s.Color { return hsl(h, min(max(st*0.65, 0.26), 0.40), 0.42) }
	return coverLook{
		hue:       hue,
		sat:       sat,
		hasHue:    ok,
		lightWash: lightWash,
		darkWash:  darkWash,
		lightTop:  softLight(th, ts),
		lightBot:  softLight(bh, bs),
		darkTop:   softDark(th, ts),
		darkBot:   softDark(bh, bs),
	}
}

func analyzeLogoImage(img image.Image) logoMeta {
	b := img.Bounds()
	if b.Empty() {
		return logoMeta{}
	}
	w, h := b.Dx(), b.Dy()
	stepX := max(1, w/48)
	stepY := max(1, h/48)
	minL, maxL := 1.0, 0.0
	var satHues []float64
	var samples []s.Color
	opaque := 0
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			r, g, bl, a := img.At(x, y).RGBA()
			if a>>8 < 180 {
				continue
			}
			// Unpremultiply for accurate color inspection.
			aa := float64(a)
			c := s.RGB(
				uint8(min(255, math.Round(float64(r)*255/aa))),
				uint8(min(255, math.Round(float64(g)*255/aa))),
				uint8(min(255, math.Round(float64(bl)*255/aa))),
			)
			opaque++
			if len(samples) < 128 {
				samples = append(samples, c)
			}
			ch, cs, cl := toHSL(c)
			minL = min(minL, cl)
			maxL = max(maxL, cl)
			if cs >= 0.18 {
				satHues = append(satHues, ch)
			}
		}
	}
	if opaque == 0 {
		return logoMeta{}
	}
	mono := maxL-minL < 0.28
	if mono && len(satHues) > 0 {
		// Check whether saturated pixels cluster around a single hue.
		var sx, sy float64
		for _, ch := range satHues {
			sx += math.Cos(ch * math.Pi / 180)
			sy += math.Sin(ch * math.Pi / 180)
		}
		mean := math.Atan2(sy, sx) * 180 / math.Pi
		if mean < 0 {
			mean += 360
		}
		for _, ch := range satHues {
			diff := math.Abs(ch - mean)
			if diff > 180 {
				diff = 360 - diff
			}
			if diff > 36 {
				mono = false
				break
			}
		}
	}
	return logoMeta{ok: true, w: w, h: h, mono: mono, samples: samples}
}

func logoMeanContrast(samples []s.Color, bg s.Color) float64 {
	if len(samples) == 0 {
		return 0
	}
	total := 0.0
	for _, c := range samples {
		total += contrast(c, bg)
	}
	return total / float64(len(samples))
}

func logoDarkInk(hue float64, hasHue bool) s.Color {
	if !hasHue {
		return s.Hex("#1B2A52")
	}
	return hsl(hue, 0.50, 0.21)
}

func tintBitmap(img image.Image, tint s.Color, maxSide int) *ui.Bitmap {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	// Downscale large logos before tinting to keep pixel work small.
	dstW, dstH := w, h
	if maxSide > 0 && max(w, h) > maxSide {
		scale := float64(maxSide) / float64(max(w, h))
		dstW = max(1, int(math.Round(float64(w)*scale)))
		dstH = max(1, int(math.Round(float64(h)*scale)))
	}
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(src, src.Bounds(), img, b.Min, draw.Src)
	out := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	for y := range dstH {
		sy := y * h / dstH
		for x := range dstW {
			sx := x * w / dstW
			a := src.NRGBAAt(sx, sy).A
			if a == 0 {
				continue
			}
			i := out.PixOffset(x, y)
			out.Pix[i+0] = tint.R
			out.Pix[i+1] = tint.G
			out.Pix[i+2] = tint.B
			out.Pix[i+3] = a
		}
	}
	return ui.NewBitmap(out)
}

func logoDisplaySize(w, h int, small bool) (dw, dh float32, tall bool) {
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}
	fw, fh := float32(w), float32(h)
	var maxW, maxH float32
	switch {
	case fw/fh > 2:
		maxW, maxH = 400, 120
	case fh > fw:
		maxW, maxH, tall = 110, 250, true
	default:
		maxW, maxH = 230, 170
	}
	if small {
		maxW *= 0.7
		maxH *= 0.7
	}
	scale := min(float32(1), min(maxW/fw, maxH/fh))
	return float32(math.Round(float64(fw * scale))), float32(math.Round(float64(fh * scale))), tall
}

type heroMetrics struct {
	small      bool
	winW       float32
	areaW      float32
	heroH      float32
	imgW       float32
	imgH       float32
	textBottom float32
	coverW     float32
	coverH     float32
	coverRight float32
	coverTop   float32
	coverLeft  float32
}

func (d *desk) edgePeek() float32 { return d.side.Peek() + 24 }

func (d *desk) roomPeek() float32 {
	side := float32(sideWidth)
	if d.prefs.Peek().SidebarHidden {
		side = railWidth
	}
	return d.c.Size().Peek().Width - (side + 24) - edge
}

func computeHeroMetrics(winW, sideW, w float32) heroMetrics {
	areaW := max(320, winW-sideW)
	small := w < 900
	imgW := float32(math.Round(float64(areaW * 0.82)))
	imgH := float32(math.Round(float64(imgW * 9 / 16)))
	heroH := min(max(imgH+80, 458), 645)
	// Linearly interpolate textBottom from 374 (at H=458) to 555 (at H=645).
	t := (heroH - 458) / (645 - 458)
	textBottom := float32(math.Round(float64(374 + t*(555-374))))
	cw, ch, cr, ct := float32(313), float32(469), float32(110), float32(68)
	if small || w < 1020 {
		cw, ch, cr, ct = 204, 306, 46, 60
	}
	return heroMetrics{
		small: small, winW: winW, areaW: areaW, heroH: heroH,
		imgW: imgW, imgH: imgH, textBottom: textBottom,
		coverW: cw, coverH: ch, coverRight: cr, coverTop: ct, coverLeft: winW - cr - cw,
	}
}

func (d *desk) heroMetrics() heroMetrics {
	return computeHeroMetrics(d.c.Size().Get().Width, d.side.Get(), d.room())
}

func (d *desk) heroMetricsPeek() heroMetrics {
	return computeHeroMetrics(d.c.Size().Peek().Width, d.side.Peek(), d.roomPeek())
}

func washLeftStops(c s.Color, end float32) []ui.GradientStop {
	out := make([]ui.GradientStop, len(heroEaseStops))
	for i, a := range heroEaseStops {
		out[i] = ui.GradientStop{Color: c.Alpha(a), At: end * float32(i) / float32(len(heroEaseStops)-1)}
	}
	return out
}

func groundBottomStops(c s.Color, solidAt float32) []ui.GradientStop {
	out := make([]ui.GradientStop, len(heroEaseStops)+1)
	n := len(heroEaseStops)
	for i := range n {
		a := heroEaseStops[n-1-i]
		out[i] = ui.GradientStop{Color: c.Alpha(a), At: solidAt * float32(i) / float32(n-1)}
	}
	out[n] = ui.GradientStop{Color: c, At: 1}
	return out
}

func washTopStops(c s.Color) []ui.GradientStop {
	out := make([]ui.GradientStop, len(heroTopAlphas))
	for i, a := range heroTopAlphas {
		out[i] = ui.GradientStop{Color: c.Alpha(a), At: float32(i) / float32(len(heroTopAlphas)-1)}
	}
	return out
}

// resolveBackdropLook reads the cached backdrop analysis or computes it off the main thread.
func (d *desk) resolveBackdropLook(file string, fallback tone, out *ui.Signal[backdropLook], alive func() bool) {
	if file == "" {
		l, dk := washColors(0, 0, false, fallback)
		out.Set(backdropLook{hue: unread, light: l, dark: dk})
		return
	}
	if cached, ok := d.artCache.backdrops[file]; ok {
		out.Set(cached)
		return
	}
	d.run(func(context.Context) func() {
		look := analyzeBackdropFile(file, fallback)
		return func() {
			d.artCache.backdrops[file] = look
			if alive() {
				out.Set(look)
			}
		}
	})
}

// resolveCoverLook reads the cached cover gradient analysis or computes it off the main thread.
func (d *desk) resolveCoverLook(file string, fallback tone, out *ui.Signal[coverLook], alive func() bool) {
	if file == "" {
		out.Set(defaultCoverLook(fallback))
		return
	}
	if cached, ok := d.artCache.covers[file]; ok {
		out.Set(cached)
		return
	}
	d.run(func(context.Context) func() {
		look := analyzeCoverFile(file, fallback)
		return func() {
			d.artCache.covers[file] = look
			if alive() {
				out.Set(look)
			}
		}
	})
}

// resolveLogo picks the first usable logo for the current hero wash and prepares its bitmap off the main thread.
func (d *desk) resolveLogo(logos []string, darkHero bool, washColor s.Color, hue float64, hasHue bool, scale float32, out *ui.Signal[*chosenLogo], alive func() bool) {
	if len(logos) == 0 {
		out.Set(nil)
		return
	}
	maxSide := int(math.Ceil(float64(400 * max(scale, 1))))
	tint := white
	if !darkHero {
		tint = logoDarkInk(hue, hasHue)
	}
	// Fast path when all candidates are already cached.
	allCached := true
	for _, file := range logos {
		meta, ok := d.artCache.logos[file]
		if !ok {
			allCached = false
			break
		}
		if !meta.ok {
			continue
		}
		if !meta.mono && logoMeanContrast(meta.samples, washColor) < 3.0 {
			continue
		}
		key := logoKey{file: file, tinted: meta.mono, maxSide: maxSide}
		if meta.mono {
			key.tint = tint
		}
		if bmp := d.artCache.bitmaps[key]; bmp != nil {
			out.Set(&chosenLogo{file: file, bitmap: bmp, w: meta.w, h: meta.h})
			return
		}
		allCached = false
		break
	}
	if allCached {
		out.Set(nil)
		return
	}
	candidates := append([]string(nil), logos...)
	d.run(func(context.Context) func() {
		metas := make(map[string]logoMeta, len(candidates))
		var pick *chosenLogo
		var pickKey logoKey
		for _, file := range candidates {
			data, err := os.ReadFile(file)
			if err != nil {
				metas[file] = logoMeta{}
				continue
			}
			img, _, err := image.Decode(bytes.NewReader(data))
			if err != nil {
				metas[file] = logoMeta{}
				continue
			}
			meta := analyzeLogoImage(img)
			metas[file] = meta
			if !meta.ok {
				continue
			}
			if meta.mono {
				bmp := tintBitmap(img, tint, maxSide)
				if bmp != nil {
					pick = &chosenLogo{file: file, bitmap: bmp, w: meta.w, h: meta.h}
					pickKey = logoKey{file: file, tint: tint, tinted: true, maxSide: maxSide}
					break
				}
				continue
			}
			if logoMeanContrast(meta.samples, washColor) < 3.0 {
				continue
			}
			bmp, err := ui.DecodeBitmapScaled(data, maxSide)
			if err != nil {
				continue
			}
			pick = &chosenLogo{file: file, bitmap: bmp, w: meta.w, h: meta.h}
			pickKey = logoKey{file: file, tinted: false, maxSide: maxSide}
			break
		}
		return func() {
			for k, m := range metas {
				d.artCache.logos[k] = m
			}
			if pick != nil && pick.bitmap != nil {
				d.artCache.bitmaps[pickKey] = pick.bitmap
			}
			if alive() {
				out.Set(pick)
			}
		}
	})
}

func (d *desk) seriesHeroBackdrop(r route, art *ui.Signal[*domain.Artwork], lateBackdrop *ui.Signal[bool], bpLook *ui.Signal[backdropLook], cvLook *ui.Signal[coverLook], coverFile func() string) {
	c := ui.Current()
	t := toneOf(r.series)
	ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Right(0),
		s.Left(func() s.Length {
			// A dark picture would stain the glass of the light sidebar.
			if !c.Theme().Dark && d.darkHero.Get() == r.series {
				return s.Px(d.side.Get())
			}
			return s.Px(0)
		}),
		s.Height(func() s.Length { return s.Px(d.heroMetrics().heroH) }), s.Overflow(s.Clip), carry(heroKey{r.series}, false)).Children(func() {
		// Layer 1: wash color across hero height.
		ui.Box().PassThrough(true).Style(cover, s.Background(func() s.Color {
			windowDark := c.Theme().Dark
			if art.Get().Backdrop != "" {
				lk := bpLook.Get()
				if windowDark || lk.darkLeft {
					return lk.dark
				}
				return lk.light
			}
			ck := cvLook.Get()
			if windowDark {
				return ck.darkWash
			}
			return ck.lightWash
		}))

		// Layer 2: backdrop image (states A & N) OR cover gradient (state M).
		ui.DynamicOn(func() string { return art.Get().Backdrop }, func(backdrop string) {
			if backdrop != "" {
				ui.Box().PassThrough(true).Style(
					s.Position(s.Absolute), s.Top(0), s.Right(0),
					s.Width(func() s.Length { return s.Px(d.heroMetrics().imgW) }),
					s.Height(func() s.Length { return s.Px(d.heroMetrics().imgH) }),
					s.Overflow(s.Clip),
				).Children(func() {
					ui.DynamicOn(func() int {
						m := d.heroMetrics()
						px := int(math.Ceil(float64(m.imgW * c.Scale().Get())))
						// Bucket decode size so resizing or folding the sidebar does not re-decode every frame.
						return max(512, ((px+255)/256)*256)
					}, func(px int) {
						img := d.gallery.hold(picture{backdrop, px})
						ui.Show(func() bool { return img.Get() != nil }, func() {
							el := ui.Image(func() ui.ImageSource { return img.Get() }).Fit(ui.Cover).AccessHidden(true).Style(cover, s.Width(s.Fill), s.Height(s.Fill))
							if lateBackdrop.Peek() {
								el.Style(fade)
							} else {
								el.Style(
									ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: openTime, Ease: glide}}),
									s.Enter(s.Opacity(0), s.Scale(1.03)),
								)
							}
						})
					})
				})
				return
			}
			// State M: vertical gradient from cover's top and bottom colors.
			live(ui.Box().PassThrough(true).Style(
				s.Position(s.Absolute), s.Top(0), s.Right(0),
				s.Width(func() s.Length { return s.Px(d.heroMetrics().imgW) }),
				s.Height(func() s.Length { return s.Px(d.heroMetrics().heroH) }),
			), func() { cvLook.Get(); c.Theme() }, func(p *ui.Painter, rect ui.Rect) {
				ck := cvLook.Peek()
				top, bot := ck.lightTop, ck.lightBot
				if p.Theme().Dark {
					top, bot = ck.darkTop, ck.darkBot
				}
				p.FillGradient(rect, ui.LinearGradient{Angle: 180, From: top, To: bot}, 0)
			})
		})

		// Layer 3: left wash gradient.
		live(ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)), func() {
			d.heroMetrics()
			art.Get()
			bpLook.Get()
			cvLook.Get()
			c.Theme()
		}, func(p *ui.Painter, rect ui.Rect) {
			m := d.heroMetricsPeek()
			windowDark := p.Theme().Dark
			hasBackdrop := art.Peek().Backdrop != ""
			var w s.Color
			if hasBackdrop {
				lk := bpLook.Peek()
				if windowDark || lk.darkLeft {
					w = lk.dark
				} else {
					w = lk.light
				}
				imgLeft := rect.W - m.imgW
				gradW := float32(math.Round(float64(m.imgW * 0.62)))
				p.FillGradient(ui.Rect{X: rect.X + imgLeft, Y: rect.Y, W: gradW, H: m.imgH}, ui.LinearGradient{Angle: 90, Stops: washLeftStops(w, 1)}, 0)
				if windowDark {
					p.Fill(rect, s.RGBA(8, 10, 20, 0.14), 0)
				}
			} else {
				ck := cvLook.Peek()
				if windowDark {
					w = ck.darkWash
				} else {
					w = ck.lightWash
				}
				imgLeft := rect.W - m.imgW
				p.FillGradient(ui.Rect{X: rect.X + imgLeft, Y: rect.Y, W: m.imgW, H: m.heroH}, ui.LinearGradient{Angle: 90, Stops: washLeftStops(w, 0.88)}, 0)
			}

			// Bottom gradient into window ground.
			gnd := p.Theme().Resolve(ground)
			if hasBackdrop && !windowDark && bpLook.Peek().darkLeft {
				botH := float32(math.Round(float64(139 * m.heroH / 645)))
				botY := m.heroH - botH + 2
				p.FillGradient(ui.Rect{X: rect.X, Y: rect.Y + botY, W: rect.W, H: botH}, ui.LinearGradient{Angle: 180, Stops: groundBottomStops(gnd, (m.imgH-botY)/botH)}, 0)
			} else {
				botY := float32(math.Round(float64(m.imgH * 0.52)))
				botH := m.heroH - botY + 2
				solid := float32(0.86)
				if hasBackdrop {
					solid = (m.imgH - botY) / botH // or the picture ends in an edge
				}
				p.FillGradient(ui.Rect{X: rect.X, Y: rect.Y + botY, W: rect.W, H: botH}, ui.LinearGradient{Angle: 180, Stops: groundBottomStops(gnd, solid)}, 0)
			}

			// Top gradient 90 high wash .55 -> 0.
			p.FillGradient(ui.Rect{X: rect.X, Y: rect.Y, W: rect.W, H: 90}, ui.LinearGradient{Angle: 180, Stops: washTopStops(w)}, 0)
		})

		// Cover at right in state M (keeps carry so it flies from the poster wall).
		ui.Show(func() bool { return art.Get().Backdrop == "" }, func() {
			ui.DynamicOn(func() struct {
				file string
				w, h float32
			} {
				m := d.heroMetrics()
				return struct {
					file string
					w, h float32
				}{coverFile(), m.coverW, m.coverH}
			}, func(cv struct {
				file string
				w, h float32
			}) {
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Top(func() s.Length { return s.Px(d.heroMetrics().coverTop) }),
					s.Right(func() s.Length { return s.Px(d.heroMetrics().coverRight) }),
					s.Width(cv.w), s.Height(cv.h), s.Radius(14),
					s.Shadow(s.BoxShadow{Y: 14, Blur: 40, Color: s.RGBA(4, 8, 24, 0.38)}),
				).Children(func() {
					d.art(t, cv.file, cv.w, cv.h).Style(cover, s.Radius(14), carry(coverKey{r.series, r.shelf}, true))
				})
			})
		})
	})
}

func (d *desk) seriesHeroText(v *detail, stateA bool, hasBackdrop bool, darkHero bool, windowDark bool, logo *chosenLogo, expanded *ui.Signal[bool], clamped *ui.Signal[bool], tab *ui.Signal[int], dlg *editDialog, choose func()) {
	c := ui.Current()
	m := d.heroMetricsPeek()
	room := d.roomPeek()
	edgePos := d.edgePeek()
	series := v.card.Series
	sub := v.meta.Subject
	// Widths: A is 400 (small 330); N and M allow title 560, summary 440 (small 330).
	titleW := float32(560)
	sumW := float32(440)
	if stateA {
		titleW, sumW = 400, 400
	}
	if m.small {
		titleW, sumW = 330, 330
	}
	if !hasBackdrop {
		// Never collide with the floating cover in state M.
		roomBeforeCover := m.coverLeft - edgePos - 24
		if roomBeforeCover > 200 {
			titleW = min(titleW, roomBeforeCover)
			sumW = min(sumW, roomBeforeCover)
		}
	}
	titleW = min(titleW, room)
	sumW = min(sumW, room)

	maxLines := 3
	if m.small {
		maxLines = 2
	}
	summary := sub.Summary
	var collapsedH, extraFull float32
	var truncated bool
	if summary != "" {
		sumStyle := s.Of(s.FontSize(14), s.FixedLineHeight(22))
		fullLayout := c.ShapeText(summary, sumStyle, sumW)
		cutLayout := c.ShapeText(summary, s.Of(sumStyle, s.MaxLines(maxLines)), sumW)
		truncated = cutLayout.Truncated || fullLayout.Height > cutLayout.Height+1
		collapsedH = cutLayout.Height
		if collapsedH <= 0 {
			collapsedH = fullLayout.Height
		}
		extraFull = max(0, fullLayout.Height-collapsedH)
	}
	animExtra := ui.AnimateTo(func() float32 {
		if expanded.Get() {
			return extraFull
		}
		return 0
	}, ui.Animation{Duration: enterTime, Ease: glide})

	var clampTimer func()
	ui.OnCleanup(func() {
		if clampTimer != nil {
			clampTimer()
		}
	})
	toggleExpand := func() {
		if clampTimer != nil {
			clampTimer()
			clampTimer = nil
		}
		if expanded.Peek() {
			expanded.Set(false)
			clampTimer = c.After(enterTime, func() {
				if !expanded.Peek() {
					clamped.Set(true)
				}
			})
		} else {
			clamped.Set(false)
			expanded.Set(true)
		}
	}

	buildBody := func() {
		ui.Column().Style(s.Align(s.Start), s.Gap(16), s.Width(s.Fill)).Children(func() {
			// Logo or text title + info line.
			infoText := heroInfoLine(v)
			if hasBackdrop && logo != nil && logo.bitmap != nil {
				dw, dh, tall := logoDisplaySize(logo.w, logo.h, m.small)
				origName := cmp.Or(series.OriginalTitle, sub.Original, series.Title)
				cnTitle := func() {
					size, lh := float32(20), float32(28)
					if utf8.RuneCountInString(series.Title) > 16 {
						size, lh = 18, 26
					}
					ui.Text(series.Title).Role(ui.RoleHeading).Style(
						s.FontSize(size), s.FixedLineHeight(lh), s.FontWeight(s.Semibold), s.TextColor(ink), s.MaxLines(2),
					)
					if infoText != "" {
						ui.Text(infoText).Style(s.FontSize(14), s.FixedLineHeight(22), s.FontWeight(s.Medium), s.TextColor(soft), s.MaxLines(1))
					}
				}
				if tall {
					ui.Row().Style(s.Gap(22), s.Align(s.End), s.MaxWidth(titleW+dw+22)).Children(func() {
						ui.Image(logo.bitmap).Fit(ui.Contain).Label(origName).Style(s.Width(dw), s.Height(dh), s.NoShrink(true))
						ui.Column().Style(s.Gap(6), s.PaddingBottom(4), s.Grow(1), s.MinWidth(0)).Children(cnTitle)
					})
				} else {
					ui.Image(logo.bitmap).Fit(ui.Contain).Label(origName).Style(s.Width(dw), s.Height(dh), s.NoShrink(true))
					ui.Column().Style(s.Gap(6), s.MaxWidth(titleW)).Children(cnTitle)
				}
			} else {
				// Text title (no logo or state M).
				size, lh := float32(46), float32(58)
				if utf8.RuneCountInString(series.Title) > 16 {
					size, lh = 32, 40
				} else if m.small {
					size, lh = 34, 42
				}
				ui.Column().Style(s.Gap(8), s.MaxWidth(titleW)).Children(func() {
					ui.Text(series.Title).Role(ui.RoleHeading).Style(
						s.FontSize(size), s.FixedLineHeight(lh), s.FontWeight(s.Bold), s.TextColor(ink), s.LetterSpacing(0.5), s.MaxLines(2),
					)
					if orig := cmp.Or(series.OriginalTitle, sub.Original); orig != "" && orig != series.Title {
						ui.Text(orig).Style(s.FontSize(15), s.FixedLineHeight(22), s.FontWeight(s.Medium), s.TextColor(soft), s.MaxLines(1))
					}
				})
				if infoText != "" {
					ui.Text(infoText).Style(s.FontSize(14), s.FixedLineHeight(22), s.FontWeight(s.Medium), s.TextColor(soft), s.MaxLines(1))
				}
			}

			// Summary with smooth downward expand/collapse.
			if summary != "" {
				ui.Column().Style(s.Align(s.Start), s.Gap(2), s.Width(sumW)).Children(func() {
					ui.Box().Style(s.Width(sumW), s.Overflow(s.Clip), s.Height(func() s.Length {
						return s.Px(collapsedH + animExtra.Get())
					})).Children(func() {
						ui.Text(summary).Selectable().Style(
							s.Width(sumW), s.FontSize(14), s.FixedLineHeight(22), s.TextColor(soft),
							s.MaxLines(func() int {
								if clamped.Get() && !expanded.Get() {
									return maxLines
								}
								return 0
							}),
						)
					})
					if truncated {
						ui.ButtonBase().OnClick(toggleExpand).Style(
							s.Height(26), s.Padding(0, 8), s.MarginLeft(-8), s.Radius(9),
							s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(accent),
							fadeColors, s.Hover(s.Background(wash)), s.Pressed(s.Background(washDown)),
						).Children(func() {
							ui.Text(func() string {
								if expanded.Get() {
									return "收起"
								}
								return "展开"
							})
						})
					}
				})
			}

			// Action buttons row (never wraps).
			d.heroButtons(v, m, hasBackdrop, tab, dlg, choose)

			// Progress and follow status line.
			d.heroStatusLine(v, m, darkHero)

			if v.failed {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text("获取资料失败").Style(small, s.TextColor(soft))
					button("重试", dressing{dress: link}, v.retry)
				})
			}

			// Missing metadata & offline notices (kept from existing page).
			if v.meta.SeriesID != 0 && v.meta.Subject.ID == 0 && v.meta.Origin != domain.OriginManual {
				ui.Show(func() bool { return d.prefs.Get().Metadata }, func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text("未找到对应资料").Style(small, s.TextColor(soft))
						button("选择条目", dressing{dress: link}, choose)
					})
				})
			}
			if v.card.Playable == 0 && v.card.Episodes > 0 {
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.TextColor(soft)).Children(func() {
					glyph(iconUnplugged, 16)
					ui.Text(d.missingWord() + "，无法播放").Style(s.FontSize(13))
				})
			}
		})
	}

	wrapper := ui.Column().Style(
		s.MinHeight(func() s.Length { return s.Px(d.heroMetrics().textBottom + animExtra.Get()) }),
		s.Justify(s.End),
		s.PaddingTop(pageTop+12),
		s.PaddingBottom(func() float32 {
			// The ground comes up through the last of a dark picture, too light for white text.
			if darkHero && !windowDark {
				return d.heroMetrics().textBottom * 44 / 555
			}
			return 0
		}),
		s.PaddingLeft(d.edge),
		s.PaddingRight(edge),
		s.Align(s.Start),
	)
	if darkHero && !windowDark {
		wrapper.Children(func() {
			ui.Themed(func() *ui.Theme { return themeOf(true, d.shades.Get()) }).Style(s.Background(s.Transparent), s.Width(s.Fill), s.Align(s.Start)).Children(buildBody)
		})
	} else {
		wrapper.Children(buildBody)
	}
}

// knownEpisodes counts the episodes of the seasons at hand, and tells whether
// Bangumi knows each of them, so that the count is the whole.
func knownEpisodes(v *detail) (n int, whole bool) {
	for _, sn := range v.seasons {
		if sn.Number == 0 {
			continue
		}
		listed := 0
		for _, sub := range sn.Subjects {
			listed += sub.Episodes
		}
		whole = (n == 0 || whole) && listed > 0
		n += max(listed, len(sn.Episodes))
	}
	return max(n, v.card.Episodes), whole
}

func heroInfoLine(v *detail) string {
	c, sub := v.card, v.meta.Subject
	var parts []string
	if c.Series.Year > 0 {
		parts = append(parts, fmt.Sprintf("%d 年", c.Series.Year))
	} else if len(sub.AirDate) >= 4 {
		parts = append(parts, sub.AirDate[:4]+" 年")
	}
	if kind := seriesKindWord(cmp.Or(c.Series.Kind, sub.Kind)); kind != "" {
		parts = append(parts, kind)
	}
	total, whole := knownEpisodes(v)
	switch {
	case whole:
		parts = append(parts, fmt.Sprintf("全 %d 集", total))
	case total > 0:
		parts = append(parts, fmt.Sprintf("%d 集", total))
	}
	if c.Episodes > 0 {
		parts = append(parts, seen(c.Watched, total))
	}
	if v.entry != nil && v.entry.Weekday != noWeekday {
		parts = append(parts, weekdays[v.entry.Weekday]+"播出")
	}
	if sub.Score > 0 {
		parts = append(parts, fmt.Sprintf("Bangumi %.1f", sub.Score))
	}
	return strings.Join(parts, "　")
}

func seriesKindWord(k domain.SeriesKind) string {
	switch k {
	case domain.SeriesTV:
		return "TV"
	case domain.SeriesMovie:
		return "剧场版"
	case domain.SeriesOVA:
		return "OVA"
	}
	return ""
}

func (d *desk) heroButtons(v *detail, m heroMetrics, hasBackdrop bool, tab *ui.Signal[int], dlg *editDialog, choose func()) {
	c := v.card
	sub := v.meta.Subject
	if sub.ID > 0 {
		if sub.Title == "" {
			sub.Title = c.Series.Title
		}
		if sub.Original == "" {
			sub.Original = c.Series.OriginalTitle
		}
		if len(sub.Aliases) == 0 {
			sub.Aliases = c.Series.Aliases
		}
	}
	showDownload := sub.ID > 0 && d.App.DownloadsAvailable()
	showFollow := showDownload && d.App.FollowsAvailable() && canFollow(sub)

	playLabel := "播放"
	switch next := c.Next; {
	case next == nil && c.Watched > 0:
		playLabel = "重看"
	case next != nil && resume(v, next.ID) > 0:
		playLabel = "继续" + episodeName(*next)
	case next != nil:
		playLabel = "播放" + episodeName(*next)
	case v.entry != nil && showDownload:
		playLabel = "下载"
	case v.entry != nil:
		playLabel = "在 Bangumi 查看"
	}

	// Estimate row width so the row never wraps; collapse follow to icon when tight.
	playW := ui.Current().ShapeText(playLabel, s.Of(s.FontSize(15), s.FontWeight(s.Semibold)), 0).Width + 62
	iconCount := 2 // heart or external link, and more
	if v.entry == nil && showDownload {
		iconCount++
	}
	neededWithLabel := playW + 8 + 106 + float32(iconCount)*48
	avail := d.roomPeek()
	if !hasBackdrop {
		if clearance := m.coverLeft - d.edgePeek() - 16; clearance > 0 {
			avail = min(avail, clearance)
		}
	}
	if m.small && hasBackdrop {
		// Beyond the text column the picture is too bright for icons.
		avail = min(avail, 330)
	}
	compactFollow := neededWithLabel > avail

	ui.Row().Style(s.Gap(4), s.Height(44), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		if v.entry != nil {
			onBangumi := func() { d.visitSubject(sub.URL) }
			more := func() {
				iconButton("更多", iconMore, 44, nil).PopoverMenuButton(func(menu *ui.Menu) { d.collectionItems(menu, sub) })
			}
			if !showDownload {
				heroButton(playLabel, iconExternal, false, onBangumi).Disabled(!ui.SafeToOpen(sub.URL))
				more()
				return
			}
			heroButton(playLabel, iconDownload, false, func() { d.showReleases(sub) })
			ui.Box().Style(s.Width(8), s.NoShrink(true))
			if showFollow {
				d.heroFollowButton(sub, compactFollow)
			}
			iconButton("在 Bangumi 查看", iconExternal, 44, onBangumi).Disabled(!ui.SafeToOpen(sub.URL))
			more()
			return
		}
		heroButton(playLabel, iconPlay, false, func() {
			d.play(app.PlayRequest{SeriesID: c.Series.ID, StartOver: c.Next == nil}, heroKey{c.Series.ID})
		}).Disabled(c.Playable == 0)
		ui.Box().Style(s.Width(8), s.NoShrink(true))
		if showFollow {
			d.heroFollowButton(sub, compactFollow)
		}
		d.heart(c.Series)
		if showDownload {
			iconButton("下载", iconDownload, 44, func() { d.showReleases(sub) })
		}
		all := c.Episodes > 0 && c.Watched >= c.Episodes
		watchLabel := "全部标记为看过"
		if all {
			watchLabel = "全部标记为未看"
		}
		iconButton("更多", iconMore, 44, nil).PopoverMenuButton(func(menu *ui.Menu) {
			d.seasonCollectionMenu(menu, v, tab.Peek())
			menu.Item(watchLabel).Disabled(c.Episodes == 0).OnClick(func() { d.watchAll(c.Series.ID, !all) })
			menu.Item("从第 1 集重看").Disabled(c.Playable == 0).OnClick(func() { d.playFirst(v) })
			for _, e := range v.eps {
				if a := local(e); a != nil {
					menu.Item("在访达中显示").OnClick(func() { d.Reveal(a.Path) })
					break
				}
			}
			d.metadataMenu(menu, v, choose)
			menu.Separator()
			menu.Item("重命名…").OnClick(func() { dlg.openRename(c.Series) })
			menu.Item("合并到其他番剧…").Disabled(d.mergeUnavailable()).OnClick(func() { dlg.openMerge(c) })
		})
	})
}

func (d *desk) heroFollowButton(sub domain.Subject, compact bool) {
	ui.DynamicOn(func() bool {
		_, ok := d.follows.list.Get().byID[sub.ID]
		return ok
	}, func(on bool) {
		label, icon := "追更", iconFollow
		if on {
			label, icon = "追更中", iconFollowed
		}
		if compact {
			iconButton(label, icon, 44, func() { d.showFollow(sub) })
			return
		}
		button(label, dressing{dress: ghost, size: large44, icon: icon}, func() { d.showFollow(sub) }).Label(label).Tooltip(label)
	})
}

func (d *desk) heroStatusLine(v *detail, m heroMetrics, darkHero bool) {
	// In-progress episode info.
	var progRatio float64
	var remText string
	if next := v.card.Next; next != nil && !m.small {
		for _, e := range v.eps {
			if e.Episode.ID == next.ID {
				if k := started(e); k > 0 {
					if a := local(e); a != nil && a.Progress != nil {
						total := duration(*a)
						if total > a.Progress.Position {
							progRatio = k
							remText = "还剩" + spaced(total-a.Progress.Position)
						}
					}
				}
				break
			}
		}
	}

	subID := v.meta.Subject.ID
	type statusKey struct {
		hasFollow bool
		text      string
		problem   bool
		hasOffer  bool
	}
	readFollow := func() statusKey {
		if subID <= 0 || !d.App.FollowsAvailable() {
			return statusKey{}
		}
		f, ok := d.follows.list.Get().byID[subID]
		if !ok {
			return statusKey{}
		}
		st := d.followStatus(f, d.shelf.Get())
		return statusKey{hasFollow: true, text: st.text, problem: st.problem, hasOffer: st.offer != nil}
	}

	ui.DynamicOn(readFollow, func(fk statusKey) {
		showFollowStatus := fk.hasFollow && fk.text != "" && (!m.small || fk.problem || fk.hasOffer)
		showProgress := progRatio > 0 && remText != "" && !m.small
		if !showProgress && !showFollowStatus {
			return
		}
		ui.Row().Style(s.Gap(10), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if showProgress {
				done(progRatio, 3, darkHero).Style(s.Width(160))
				ui.Text(remText).Style(s.FontSize(12), s.FixedLineHeight(18), s.FontWeight(s.Medium), s.TextColor(soft), s.NoWrap(true))
			}
			if showFollowStatus {
				if showProgress {
					ui.Text("·").Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(soft))
				}
				switch {
				case fk.hasOffer:
					button(fk.text, dressing{dress: link}, func() {
						if f, ok := d.follows.list.Peek().byID[subID]; ok {
							if cur := d.followStatus(f, d.shelf.Peek()); cur.offer != nil {
								d.showFollowOffer(f, *cur.offer)
							}
						}
					}).Style(s.FontSize(12), s.Height(22), s.Padding(0, 6), s.MarginLeft(-6))
				case fk.problem:
					ui.Text(fk.text).Style(s.FontSize(12), s.FixedLineHeight(18), s.FontWeight(s.Medium), s.TextColor(danger), s.NoWrap(true))
				default:
					ui.Text(fk.text).Style(s.FontSize(12), s.FixedLineHeight(18), s.FontWeight(s.Medium), s.TextColor(soft), s.NoWrap(true))
				}
			}
		})
	})
}
