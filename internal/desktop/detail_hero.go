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
	backdrops        map[string]backdropLook
	readingBackdrops map[string][]func(backdropLook)
	covers           map[string]coverLook
	readingCovers    map[string][]func(coverLook)
	logos            map[string]logoMeta
	bitmaps          map[logoKey]*ui.Bitmap
}

func newArtAnalysisCache() *artAnalysisCache {
	return &artAnalysisCache{
		backdrops:        map[string]backdropLook{},
		readingBackdrops: map[string][]func(backdropLook){},
		covers:           map[string]coverLook{},
		readingCovers:    map[string][]func(coverLook){},
		logos:            map[string]logoMeta{},
		bitmaps:          map[logoKey]*ui.Bitmap{},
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
		hasHue:    false, // the fallback wash is not a measured hue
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
		side = railSpan(d.c.TitleBar().Peek())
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

// A result posted to the window can outlive the Watch input or home
// card that requested it, or arrive after the window starts closing.
func (d *desk) heroRequest() func() bool {
	current := true
	ui.OnCleanup(func() { current = false })
	return func() bool { return current && d.ctx.Err() == nil }
}

// The header, artwork and accent may ask for the same picture in one
// frame. Decode once, then let each view check its own lifetime on delivery.
func analyzeOnce[T any](d *desk, file string, fallback tone, known map[string]T, pending map[string][]func(T), read func(string, tone) T, done func(T)) {
	if cached, ok := known[file]; ok {
		done(cached)
		return
	}
	pending[file] = append(pending[file], done)
	if len(pending[file]) > 1 {
		return
	}
	d.run(func(context.Context) func() {
		look := read(file, fallback)
		return func() {
			known[file] = look
			callbacks := pending[file]
			delete(pending, file)
			for _, receive := range callbacks {
				receive(look)
			}
		}
	})
}

func (d *desk) backdropLook(file string, fallback tone, done func(backdropLook)) {
	analyzeOnce(d, file, fallback, d.artCache.backdrops, d.artCache.readingBackdrops, analyzeBackdropFile, done)
}

func (d *desk) coverLook(file string, fallback tone, done func(coverLook)) {
	analyzeOnce(d, file, fallback, d.artCache.covers, d.artCache.readingCovers, analyzeCoverFile, done)
}

func (d *desk) resolveBackdropLook(file string, fallback tone, out *ui.Signal[backdropLook], alive func() bool) {
	if file == "" {
		l, dk := washColors(0, 0, false, fallback)
		out.Set(backdropLook{hue: unread, light: l, dark: dk})
		return
	}
	d.backdropLook(file, fallback, func(look backdropLook) {
		if alive() {
			out.Set(look)
		}
	})
}

func (d *desk) resolveCoverLook(file string, fallback tone, out *ui.Signal[coverLook], alive func() bool) {
	if file == "" {
		out.Set(defaultCoverLook(fallback))
		return
	}
	d.coverLook(file, fallback, func(look coverLook) {
		// Home and history can ask while building a card. Publish
		// a change outside the component body, even on a cache hit.
		if out.Peek() != look && alive() {
			d.c.Post(func() {
				if d.ctx.Err() == nil && alive() {
					out.Set(look)
				}
			})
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
	night := func() bool { return !c.Theme().Dark && art.Get().Backdrop != "" && bpLook.Get().darkLeft }
	plain := func() bool { return art.Get().Backdrop == "" && coverFile() == "" }
	wash := ui.NewMemo(func() s.Color {
		th := c.Theme()
		if art.Get().Backdrop != "" {
			lk := bpLook.Get()
			if th.Dark || lk.darkLeft {
				return lk.dark
			}
			return lk.light
		}
		if plain() {
			return th.Resolve(ground).Mix(th.Resolve(t.color()), 0.6)
		}
		ck := cvLook.Get()
		if th.Dark {
			return ck.darkWash
		}
		return ck.lightWash
	})
	ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Background(wash),
		s.Dynamic(func() s.Attr {
			// Keep the dark wash under the entire synopsis, but off the light sidebar.
			if night() {
				return s.Of(s.Left(d.side.Get()), s.Bottom(-28))
			}
			m := d.heroMetrics()
			if art.Get().Backdrop == "" {
				return s.Of(s.Left(0), s.Height(m.coverTop+m.coverH+76))
			}
			return s.Of(s.Left(0), s.Height(m.heroH))
		}), s.Overflow(s.Clip)).Children(func() {
		playerTarget(heroKey{r.series}, 0)
		ui.DynamicOn(func() string { return art.Get().Backdrop }, func(backdrop string) {
			if backdrop != "" {
				// At minimum width the last characters of the left column
				// reach 42% into the image. Let the wash carry the contrast
				// there, including for white art in a dark window.
				readableEdge := ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
					{At: 0, Color: white.Alpha(0.32)}, {At: 0.42, Color: white.Alpha(0.32)},
					{At: 0.64, Color: white}, {At: 1, Color: white},
				}}
				ui.Box().PassThrough(true).Mask(ui.Mask{Image: readableEdge}).Style(
					s.Position(s.Absolute), s.Top(0), s.Right(0),
					s.Width(func() s.Length { return s.Px(d.heroMetrics().imgW) }),
					s.Height(func() s.Length { return s.Px(d.heroMetrics().imgH) }),
					s.Overflow(s.Clip),
				).Children(func() {
					ui.DynamicOn(func() int {
						return wideSide(d.heroMetrics(), c.Scale().Get())
					}, func(px int) {
						img := d.gallery.hold(picture{backdrop, px})
						ui.Show(func() bool { return img.Get() != nil }, func() {
							el := ui.Image(func() ui.ImageSource { return img.Get() }).Fit(ui.Cover).AccessHidden(true).Style(cover, s.Width(s.Fill), s.Height(s.Fill))
							if lateBackdrop.Peek() {
								el.Style(fade)
							} else {
								el.Style(settleIn)
							}
						})
					})
				})
				return
			}
			ui.Show(func() bool { return !plain() }, func() {
				live(ui.Box().PassThrough(true).Style(
					s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0),
					s.Width(func() s.Length { return s.Px(d.heroMetrics().imgW) }),
				), func() { cvLook.Get(); c.Theme() }, func(p *ui.Painter, rect ui.Rect) {
					p.FillGradient(rect, cvLook.Peek().gradient(p.Theme().Dark, 180), 0)
				})
			})
		})

		// Keep the last paint inputs for the exit animation, which can
		// still draw the hero after the page's memos are gone.
		var metrics heroMetrics
		var color s.Color
		var pictured, dark, empty bool
		live(ui.Box().PassThrough(true).Style(cover), func() {
			metrics, color = d.heroMetrics(), wash.Get()
			pictured, dark, empty = art.Get().Backdrop != "", night(), plain()
		}, func(p *ui.Painter, rect ui.Rect) {
			m := metrics
			m.heroH = rect.H
			paintScene(p, rect, m, color, pictured, dark, empty)
		})

		// The cover and its placeholder share a frame, including during the flight.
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
					s.Width(cv.w), s.Height(cv.h), s.Radius(16), s.Shadow(lift),
				).Children(func() {
					d.art(t, cv.file, cv.w, cv.h).Style(cover, s.Radius(16), carry(coverKey{r.series, r.shelf}, true))
				})
			})
		})
	})
}

// Fit the actual shaped title. A short English name can have more characters
// than a two-line Chinese one, and a logo already carries the largest type.
func detailTitle(title string, width float32, small, withLogo bool) {
	size, minimum, weight := float32(48), float32(32), s.Bold
	if small {
		size, minimum = 36, 28
	}
	if withLogo {
		size, minimum, weight = 24, 20, s.Semibold
	}
	style := func(lines int) s.Attr {
		return s.Of(s.FontSize(size), s.FixedLineHeight(size+8), s.FontWeight(weight),
			s.TextColor(ink), s.Balance(true), s.MaxLines(lines))
	}
	for size > minimum && ui.Current().ShapeText(title, style(2), width).Truncated {
		size -= 4
	}
	ui.Text(title).Role(ui.RoleHeading).Style(style(3), s.Width(width), s.MinWidth(0)).TooltipTruncated()
}

type introLayout struct {
	titleW, summaryW float32
	lines            int
	collapsed, extra float32
	truncated        bool
}

func measureIntro(c *ui.Context, v *detail, hasBackdrop, small, compact bool, sumStyle s.Attr) introLayout {
	if v == nil {
		return introLayout{}
	}
	// These measures fit the narrowest page in each size class. Keep the
	// synopsis at whole Chinese characters and off the bright half of a scene.
	titleW, sumW := float32(576), float32(504)
	switch {
	case hasBackdrop && small:
		titleW, sumW = 336, 336
	case hasBackdrop:
		titleW, sumW = 448, 420
	case compact:
		titleW, sumW = 376, 364
	case small:
		titleW, sumW = 496, 448
	}
	maxLines := 3
	if small {
		maxLines = 2
	}

	summary := v.meta.Subject.Summary
	var collapsedH, extraFull float32
	var truncated bool
	if summary != "" {
		fullLayout := c.ShapeText(summary, sumStyle, sumW)
		cutLayout := c.ShapeText(summary, s.Of(sumStyle, s.MaxLines(maxLines)), sumW)
		truncated = cutLayout.Truncated || fullLayout.Height > cutLayout.Height+1
		collapsedH = cutLayout.Height
		if collapsedH <= 0 {
			collapsedH = fullLayout.Height
		}
		extraFull = max(0, fullLayout.Height-collapsedH)
	}

	return introLayout{titleW, sumW, maxLines, collapsedH, extraFull, truncated}
}

func (d *desk) seriesHeroText(view *ui.Signal[*detail], art *ui.Signal[*domain.Artwork], bp *ui.Signal[backdropLook], wordmark *ui.Signal[*chosenLogo], tab *ui.Signal[int], dlg *editDialog, choose func()) {
	c := ui.Current()
	sources := d.seasonDanmakuMenu(view, tab)
	initial := view.Peek()
	listed := initial != nil && initial.entry != nil
	expanded, clamped := ui.NewSignal(false), ui.NewSignal(true)
	pictured := ui.NewMemo(func() bool { return art.Get().Backdrop != "" }).Get
	dark := ui.NewMemo(func() bool { return c.Theme().Dark || pictured() && bp.Get().darkLeft }).Get
	smallPage := ui.NewMemo(func() bool { return d.room() < 900 }).Get
	compact := ui.NewMemo(func() bool { return d.room() < 800 }).Get
	const lineHeight = 24
	sumStyle := s.Of(s.FontSize(14), s.FixedLineHeight(lineHeight), s.TextColor(soft))
	layout := ui.NewMemo(func() introLayout {
		return measureIntro(c, view.Get(), pictured(), smallPage(), compact(), sumStyle)
	})
	animExtra := ui.AnimateTo(func() float32 {
		if expanded.Get() {
			return layout.Get().extra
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

	// Keep the primary action and any open menu mounted while the synopsis,
	// cover, episode list and wide picture arrive independently.
	ui.Themed(func() *ui.Theme { return d.pageTheme(dark(), d.shades.Get()) }).Style(
		s.Background(s.Transparent), s.Width(s.Fill), s.Direction(s.Vertical), s.Align(s.Start), s.Gap(16),
		s.MinHeight(func() s.Length {
			m := d.heroMetrics()
			bottom := m.textBottom
			cover := m.coverTop + m.coverH + 12
			if listed {
				bottom = max(bottom, cover)
			} else if view.Get() != nil && !pictured() {
				bottom = cover
			}
			return s.Px(bottom + animExtra.Get())
		}),
		s.Justify(s.Center), s.When(func() bool { return listed || pictured() }, s.Justify(s.End)),
		s.PaddingTop(pageTop+8), s.When(func() bool { return listed || dark() && !c.Theme().Dark }, s.PaddingBottom(48)),
		s.PaddingLeft(d.edge), s.PaddingRight(edge),
	).Children(func() {
		type words struct {
			introLayout
			v             *detail
			logo          *chosenLogo
			small, resume bool
		}
		ui.DynamicOn(func() words {
			var logo *chosenLogo
			if pictured() {
				logo = wordmark.Get()
			}
			return words{layout.Get(), view.Get(), logo, smallPage(), d.prefs.Get().Resume}
		}, func(k words) {
			v := k.v
			if v == nil {
				return
			}
			titleW, sumW, summary := k.titleW, k.summaryW, v.meta.Subject.Summary
			ui.Column().Style(s.Align(s.Start), s.Gap(16), s.Width(titleW)).Children(func() {
				introTitle(v, k.logo, titleW, k.small, d.nextResume(v).at > 0)

				// Summary with smooth downward expand/collapse.
				if summary != "" {
					ui.Column().Style(s.Align(s.Start), s.Width(sumW)).Children(func() {
						ui.Box().Style(s.Width(sumW), s.Overflow(s.Clip), s.Height(func() s.Length {
							return s.Px(k.collapsed + animExtra.Get())
						})).Children(func() {
							ui.Text(summary).Selectable().Style(
								s.Width(sumW), sumStyle,
								s.MaxLines(func() int {
									if clamped.Get() && !expanded.Get() {
										return k.lines
									}
									return 0
								}),
							)
						})
						if k.truncated {
							button(func() string {
								if expanded.Get() {
									return "收起"
								}
								return "展开"
							}, dressing{dress: link, size: small32}, toggleExpand).Style(s.MarginLeft(-10))
						}
					})
				}

				if summary == "" && v.entry != nil && v.waiting {
					// Reserve the collapsed synopsis and its expansion link. A fast
					// reply never shows loading bars.
					ui.Column().AccessHidden(true).Style(s.Width(sumW), s.Height(float32(lineHeight*k.lines+linkHeight)), s.PaddingTop(6), s.Gap(12)).Children(func() {
						d.waiting(func() {
							for i := 0; i < k.lines; i++ {
								w := float32(94)
								if i == k.lines-1 {
									w = 62
								}
								showBar(s.Percent(w), 12)
							}
						})
					})
				}
				if v.failed {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Text("获取资料失败").Style(small, s.TextColor(soft))
						button("重试", dressing{dress: link}, v.retry)
					})
				}

			})
		})
		actionWidth := func() s.Length { return s.Px(layout.Get().titleW) }
		if listed {
			ui.DynamicOn(smallPage, func(compact bool) { d.listedActions(view, compact, actionWidth, sources) })
			return
		}
		type actions struct {
			v                   *detail
			small, dark, resume bool
		}
		ui.DynamicOn(func() actions { return actions{view.Get(), smallPage(), dark(), d.prefs.Get().Resume} }, func(k actions) {
			v := k.v
			if v == nil {
				return
			}
			resume := d.nextResume(v)
			ui.Column().Style(s.Gap(12), s.Align(s.Start), s.Width(actionWidth)).Children(func() {
				d.heroButtons(v, resume.at > 0, k.small, tab, dlg, choose, sources)
				d.heroStatusLine(v, resume, k.small, k.dark)
			})

			if v.meta.SeriesID != 0 && v.meta.Subject.ID == 0 && v.meta.Origin != domain.OriginManual {
				ui.Show(func() bool { return d.prefs.Get().Metadata }, func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Text("未找到对应资料").Style(small, s.TextColor(soft))
						button("选择条目", dressing{dress: link}, choose)
					})
				})
			}
			if v.card.Playable == 0 && v.card.Episodes > 0 {
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.TextColor(soft)).Children(func() {
					glyph(iconUnplugged, 16)
					ui.Text(d.shelf.Peek().missingSeries(v.card.Series.ID) + "，无法播放").Style(s.FontSize(13))
				})
			}
		})
	})
}

func introTitle(v *detail, logo *chosenLogo, titleW float32, small, resuming bool) {
	series := v.card.Series
	ui.Column().Style(s.Align(s.Start), s.Gap(8), s.Width(s.Fill)).Children(func() {
		if facts := heroFacts(v, resuming); len(facts) > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.GapX(16), s.GapY(4)).Children(func() {
				for _, fact := range facts {
					ui.Text(fact).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.FixedLineHeight(20),
						s.TextColor(soft), s.FontFeatures("tnum"), s.NoWrap(true), s.NoShrink(true))
				}
			})
		}
		orig := cmp.Or(series.OriginalTitle, v.meta.Subject.Original)
		if logo != nil && logo.bitmap != nil {
			dw, dh, tall := logoDisplaySize(logo.w, logo.h, small)
			picture := func() {
				ui.Image(logo.bitmap).Fit(ui.Contain).Label(cmp.Or(orig, series.Title)).Style(s.Width(dw), s.Height(dh), s.NoShrink(true))
			}
			if tall {
				ui.Row().Style(s.Gap(20), s.Align(s.End)).Children(func() {
					picture()
					detailTitle(series.Title, titleW-dw-20, small, true)
				})
			} else {
				picture()
				detailTitle(series.Title, titleW, small, true)
			}
			return
		}
		ui.Column().Style(s.Gap(4), s.Width(s.Fill)).Children(func() {
			detailTitle(series.Title, titleW, small, false)
			if orig != "" && orig != series.Title {
				ui.Text(orig).Style(s.FontSize(15), s.FixedLineHeight(20), s.TextColor(soft), cut).TooltipTruncated()
			}
		})
	})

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

func heroFacts(v *detail, resuming bool) []string {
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
	if c.Watched == 0 && resuming {
		parts = append(parts, "在看")
	} else if c.Episodes > 0 {
		parts = append(parts, seen(c.Watched, total))
	}
	if v.entry != nil && v.entry.Weekday != noWeekday {
		parts = append(parts, weekdays[v.entry.Weekday]+"播出")
	}
	if sub.Score > 0 {
		parts = append(parts, fmt.Sprintf("Bangumi %.1f", sub.Score))
	}
	return parts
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

// The subject ID stays the same for the page. Read its latest title and
// aliases when the user acts, even if the control predates the response.
func (d *desk) listedActions(view *ui.Signal[*detail], compact bool, actionWidth func() s.Length, sources func(*ui.Menu)) {
	current := func() domain.Subject { return view.Peek().meta.Subject }
	open := func() { d.visitSubject(current().URL) }
	unavailable := func() bool { return !ui.SafeToOpen(view.Get().meta.Subject.URL) }
	ui.Column().Style(s.Gap(12), s.Align(s.Start), s.Width(actionWidth)).Children(func() {
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if d.App.DownloadsAvailable() {
				heroButton("下载", iconDownload, !compact, func() {
					d.showDownloadChoices(view.Peek().downloadPart(current()), 0)
				}).Style(s.MarginRight(8))
				if d.App.FollowsAvailable() {
					ui.Show(func() bool { return canFollow(view.Get().meta.Subject) }, func() { d.heroFollowButton(current, compact) })
				}
				iconButton("在 Bangumi 查看", iconExternal, 44, open).Disabled(unavailable)
			} else {
				heroButton("在 Bangumi 查看", iconExternal, !compact, open).Disabled(unavailable).Style(s.MarginRight(8))
			}
			iconButton("更多", iconMore, barHeight, nil).Menu(func(menu *ui.Menu) {
				d.collectionItems(menu, current)
				menu.Separator()
				sources(menu)
			})
		})
		d.heroStatusLine(view.Peek(), episodeResume{}, compact, false)
	})
}

func (d *desk) heroButtons(v *detail, resuming, compact bool, tab *ui.Signal[int], dlg *editDialog, choose func(), sources func(*ui.Menu)) {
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
	showFollow := sub.ID > 0 && d.App.FollowsAvailable() && canFollow(sub)

	playLabel := "播放"
	switch next := v.playEpisode(); {
	case c.Next == nil && c.Watched > 0:
		playLabel = "重看"
	case next != nil && resuming:
		playLabel = "继续" + episodeName(*next)
	case next != nil:
		playLabel = "播放" + episodeName(*next)
	}

	ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		heroButton(playLabel, iconPlay, !compact, func() {
			d.play(app.PlayRequest{SeriesID: c.Series.ID, StartOver: c.Next == nil}, heroKey{c.Series.ID})
		}).Style(s.MarginRight(8)).Disabled(c.Playable == 0)
		if showFollow {
			d.heroFollowButton(func() domain.Subject { return sub }, compact)
		}
		d.heart(c.Series)
		if d.App != nil && d.App.DownloadsAvailable() {
			ui.DynamicOn(tab.Get, func(i int) { d.seasonDownloadButton(v, i) })
		}
		all := c.Episodes > 0 && c.Watched >= c.Episodes
		watchLabel := "全部标记为看过"
		if all {
			watchLabel = "全部标记为未看"
		}
		iconButton("更多", iconMore, barHeight, nil).Menu(func(menu *ui.Menu) {
			d.seasonCollectionMenu(menu, v, tab.Peek())
			menu.Item(watchLabel).Disabled(c.Episodes == 0).OnClick(func() { d.watchAll(c.Series.ID, !all) })
			menu.Item("从第 1 集重看").Disabled(c.Playable == 0).OnClick(func() { d.playFirst(v) })
			for _, e := range v.eps {
				if a := local(e); a != nil {
					menu.Item("在访达中显示").OnClick(func() { d.Reveal(a.Path) })
					break
				}
			}
			sources(menu)
			d.metadataMenu(menu, v, choose)
			menu.Separator()
			menu.Item("重命名…").OnClick(func() { dlg.openRename(c.Series) })
			menu.Item("合并到其他番剧…").Disabled(d.mergeUnavailable()).OnClick(func() { dlg.openMerge(c) })
		})
	})
}

func (d *desk) heroFollowButton(current func() domain.Subject, compact bool) {
	id := current().ID
	ui.DynamicOn(func() bool {
		_, ok := d.follows.list.Get().byID[id]
		return ok
	}, func(on bool) {
		label, icon := "追更", iconFollow
		if on {
			label, icon = "追更中", iconFollowed
		}
		if compact {
			iconButton(label, icon, 44, func() { d.showFollow(current()) }).Style(s.When(on, s.TextColor(accent)))
			return
		}
		button(label, dressing{dress: ghost, size: large44, icon: icon}, func() { d.showFollow(current()) }).Style(s.MinWidth(112), s.When(on, s.TextColor(accent))).Label(label)
	})
}

func (d *desk) heroStatusLine(v *detail, resume episodeResume, compact, darkHero bool) {
	progRatio := resume.ratio()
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
		showFollowStatus := fk.hasFollow && fk.text != ""
		showProgress := progRatio > 0
		if !showProgress && !showFollowStatus {
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.GapX(20), s.GapY(4), s.Wrap(true), s.Align(s.Center)).Children(func() {
			if showProgress {
				ui.Row().Style(s.Gap(12), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					width := float32(164)
					if compact {
						width = 120
					}
					done(progRatio, 4, darkHero).Style(s.Width(width))
					ui.Text("还剩"+spaced(resume.total-resume.at)).Style(small, s.FontFeatures("tnum"), s.FontWeight(s.Medium), s.TextColor(soft), s.NoWrap(true))
				})
			}
			if showFollowStatus {
				switch {
				case fk.hasOffer:
					button(fk.text, dressing{dress: link}, func() {
						if f, ok := d.follows.list.Peek().byID[subID]; ok {
							if cur := d.followStatus(f, d.shelf.Peek()); cur.offer != nil {
								d.showFollowOffer(f, *cur.offer)
							}
						}
					}).Style(s.FontSize(12), s.Padding(0, 8), s.MarginLeft(-8))
				case fk.problem:
					ui.Text(fk.text).Style(s.FontSize(12), s.FixedLineHeight(18), s.FontWeight(s.Medium), s.TextColor(danger), s.NoWrap(true))
				default:
					ui.Text(fk.text).Style(s.FontSize(12), s.FixedLineHeight(18), s.FontWeight(s.Medium), s.TextColor(soft), s.NoWrap(true))
				}
			}
		})
	})
}
