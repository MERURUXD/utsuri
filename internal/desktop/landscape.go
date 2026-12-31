package desktop

import (
	"math"
	"math/rand/v2"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A print fills a missing picture, on the shelf as well as on the stage.
// Draw the same view at any aspect ratio by extending the horizon, keeping
// the landmark in the middle of a poster and clear of the words on stage.
type sky struct{ high, middle, low, light, near s.Color }

var skies = [...]sky{
	{s.Hex("#111336"), s.Hex("#474aab"), s.Hex("#f198ad"), s.Hex("#fff5d7"), s.Hex("#101433")},
	{s.Hex("#4e458a"), s.Hex("#ee7489"), s.Hex("#ffcb8a"), s.Hex("#fff2bd"), s.Hex("#292342")},
	{s.Hex("#136fa1"), s.Hex("#69c4d3"), s.Hex("#ffedbe"), s.Hex("#fff9e8"), s.Hex("#0d4055")},
	{s.Hex("#1c356b"), s.Hex("#637fc5"), s.Hex("#ffc399"), s.Hex("#fff2c8"), s.Hex("#142440")},
	{s.Hex("#39225c"), s.Hex("#b65e93"), s.Hex("#ffbb90"), s.Hex("#fff4c9"), s.Hex("#201332")},
	{s.Hex("#14485c"), s.Hex("#44a799"), s.Hex("#f3dc94"), s.Hex("#fff7cc"), s.Hex("#102d38")},
	{s.Hex("#293771"), s.Hex("#869cdd"), s.Hex("#fbd4d4"), s.Hex("#fffbf0"), s.Hex("#181e44")},
	{s.Hex("#431f50"), s.Hex("#c34a67"), s.Hex("#ff9d62"), s.Hex("#ffe9a6"), s.Hex("#30172e")},
}

type printView struct {
	*ui.Painter
	sky
	x, y, unit  float32
	left, right float32
	random      *rand.Rand
}

// A few fixed crops keep a resize or a long scroll from filling the
// window's path mask atlas. The whole print is rasterized off the UI
// thread once and reused, just like a local picture.
type landscape struct {
	tone   tone
	w, h   int
	anchor float32 // horizontal position of the landmark, from zero to one
}

func posterPrint(t tone, h float32) landscape {
	if h > 280 {
		return landscape{t, 640, 960, .5}
	}
	return landscape{t, 360, 540, .5}
}

func stillPrint(t tone) landscape { return landscape{t, 448, 252, .5} }
func stagePrint(t tone) landscape { return landscape{t, 2400, 1080, .73} }

// Use a single tier per display density, independent of the exact
// window or cell size. On a 1x display a full Retina bitmap costs 4x.
func (l landscape) at(scale float32) landscape {
	if scale <= 1 {
		l.w, l.h = l.w/2, l.h/2
	}
	return l
}

func (l landscape) estimate() int { return 4 * l.w * l.h }

func (l landscape) decode() *ui.Bitmap {
	img := ui.RenderDraw(l.w, l.h, 1, func(p *ui.Painter, r ui.Rect) {
		x, scale := r.W*l.anchor, r.H/360
		v := printView{p, skies[int(l.tone)%len(skies)], r.X + x, r.Y, scale, -x / scale, (r.W - x) / scale, rand.New(rand.NewPCG(uint64(l.tone), 17))}
		p.Clip(r, 0, func() { v.landscape(r, l.tone) })
	})
	return ui.NewBitmap(img)
}

func (g *gallery) scenery(l landscape) ui.Element {
	c := ui.Current()
	return ui.Box().AccessHidden(true).PassThrough(true).Style(cover).Children(func() {
		ui.DynamicOn(func() landscape { return l.at(c.Scale().Get()) }, func(k landscape) {
			showImage(g.hold(k), k.anchor, fade)
		})
	})
}

func (v printView) rect(x, y, w, h float32) ui.Rect {
	return ui.Rect{X: v.x + x*v.unit, Y: v.y + y*v.unit, W: w * v.unit, H: h * v.unit}
}

func (v printView) dot(c s.Color, x, y, r float32) { v.Fill(v.rect(x-r, y-r, 2*r, 2*r), c, r*v.unit) }

func (v printView) box(c s.Color, x, y, w, h float32) { v.Fill(v.rect(x, y, w, h), c, 0) }

func (v printView) line(c s.Color, x, y, x2, y2, w float32) {
	v.Line(v.x+x*v.unit, v.y+y*v.unit, v.x+x2*v.unit, v.y+y2*v.unit, w*v.unit, c)
}

func (v printView) path(points ...float32) *ui.Path {
	p := new(ui.Path).MoveTo(v.x+points[0]*v.unit, v.y+points[1]*v.unit)
	for i := 2; i < len(points); i += 2 {
		p.LineTo(v.x+points[i]*v.unit, v.y+points[i+1]*v.unit)
	}
	return p
}

func (v printView) shape(c s.Color, points ...float32) { v.FillPath(v.path(points...).Close(), c) }

func (v printView) between(lo, hi float32) float32 { return lo + (hi-lo)*v.random.Float32() }

func (v printView) landscape(r ui.Rect, t tone) {
	motif := (int(t) + int(t)/len(skies)*3) % 8
	v.FillGradient(r, ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
		{Color: v.high, At: 0}, {Color: v.middle, At: 0.37}, {Color: v.low, At: 0.64}, {Color: v.near, At: 1},
	}}, 0)
	sun := v.between(-68, -32)
	if motif == 0 || motif == 6 {
		sun = v.between(20, 68)
	}
	height := v.between(121, 170)
	radius := v.between(25, 39)
	if motif == 0 {
		height = 110
		radius = 19
	}
	if motif == 2 || motif == 5 {
		radius = 23
	}
	v.FillRadialGradient(r, ui.RadialGradient{Center: ui.Point{X: (v.x + sun*v.unit - r.X) / r.W, Y: height / 360}, Radius: radius * 3.8 * v.unit, Stops: []ui.GradientStop{
		{Color: v.light.Alpha(.64), At: 0}, {Color: v.light.Alpha(.22), At: .38}, {Color: v.light.Alpha(0), At: 1},
	}}, 0)
	v.dot(v.light, sun, height, radius)
	// Thin cloud banks catch the light at their lower edges.
	for range 20 {
		x, y := v.between(-380, 380), v.between(68, 205)
		w, h := v.between(37, 140), v.between(2, 9)
		v.shape(v.light.Alpha(v.between(.12, .34)), x-w, y+h, x-w*.33, y, x-w*.17, y-h*.5, x, y-h*.25, x+w*.7, y-h, x+w, y-h*.82, x+w*.34, y, x+w*.4, y+h*.18, x, y+h*.54)
	}
	if motif == 0 || motif == 4 || motif == 7 {
		for range 50 {
			v.dot(v.light.Alpha(v.between(.3, .95)), v.between(-300, 300), v.between(0, 118), v.between(.35, 1))
		}
		for _, x := range []float32{-84, 8} {
			y := v.between(52, 108)
			v.FillPathGradient(v.path(x, y, x+85, y-43, x+1, y+1).Close(), ui.LinearGradient{Angle: 62, From: v.light, To: v.light.Alpha(0)})
		}
	}
	v.ridge(201, 38, v.low.Mix(v.middle, .42))
	if motif == 6 || motif == 0 {
		v.summit()
	}
	v.ridge(229, 36, v.near.Mix(v.middle, .79))
	if motif == 4 || motif == 7 {
		v.city()
	}
	v.water(sun)
	switch motif {
	case 1:
		v.railway()
	case 2:
		v.balloon(26, 86, 34)
		v.balloon(-55, 155, 15)
	case 3:
		v.beacon()
	case 4:
		v.tower()
	case 5:
		v.boat()
	case 7:
		v.wires()
	}
	if motif == 0 || motif == 2 || motif == 6 {
		v.ridge(343, 44, v.near.Mix(v.middle, .25))
		for i := range 64 {
			x := float32(i-32)*10 + v.between(-7, 7)
			h := v.between(23, 72) + min(72, float32(math.Abs(float64(x)))*.34)
			if x >= v.left-25 && x <= v.right+25 {
				v.pine(x, 365, h, v.near.Mix(v.middle, float32(i%4)*.04))
			}
		}
	}
	if motif == 3 || motif == 5 || motif == 6 {
		for i := range 6 {
			x, y, w := v.between(-80, 55), v.between(95, 152), v.between(3, 8)
			if i == 0 {
				w = 11
			}
			v.shape(v.near, x-w, y-3, x-2, y-2, x, y, x+w*.45, y-4, x+w, y-5, x+w*.55, y-3, x, y+2, x-w*.43, y-1)
		}
	}
}

func (v printView) ridge(y, h float32, c s.Color) {
	p := v.path(v.left, 360)
	// The same samples survive a change of width. Otherwise the shore
	// and everything seeded after it would flicker while the sidebar moves.
	for x := float32(math.Floor(float64(v.left/6))) * 6; x < v.right+7; x += 6 {
		u := float64(x + y)
		slope := float32(math.Sin(u*.027) + .37*math.Sin(u*.053) + .13*math.Sin(u*.12) + .11*math.Sin(u*.57))
		level := y - h*(.5+.34*slope)
		p.LineTo(v.x+x*v.unit, v.y+level*v.unit)
	}
	p.LineTo(v.x+v.right*v.unit, v.y+360*v.unit)
	v.FillPathGradient(p.Close(), ui.LinearGradient{Angle: 180, From: c, To: c.Mix(v.low, .5)})
}

func (v printView) summit() {
	c := v.middle.Mix(v.near, .25)
	v.shape(c, -197, 228, -109, 180, -81, 156, -64, 151, -29, 109, -19, 116, 2, 143, 16, 148, 40, 167, 83, 185, 178, 236)
	v.shape(v.light.Mix(v.middle, .18), -96, 169, -64, 151, -29, 109, -19, 116, 2, 143, 16, 148, 40, 167, 11, 154, -9, 145, -4, 154, -21, 139, -34, 131, -56, 154, -48, 140)
	v.shape(v.near.Alpha(.32), -28, 111, -20, 116, 2, 143, 16, 148, 40, 167, 83, 185, 127, 219, 22, 213, -5, 179, -24, 156, -16, 154, -32, 137, -21, 139)
}

func (v printView) pine(x, y, h float32, c s.Color) {
	w := h * .18
	v.shape(c, x, y-h, x+w*.62, y-h*.53, x+w*.27, y-h*.59, x+w*.92, y-h*.24, x+w*.55, y-h*.32, x+w, y, x-w, y, x-w*.55, y-h*.32, x-w*.89, y-h*.24, x-w*.25, y-h*.57, x-w*.54, y-h*.51)
}

func (v printView) water(x float32) {
	v.FillGradient(v.rect(v.left, 237, v.right-v.left, 123), ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{{At: 0, Color: v.low.Mix(v.middle, .22)}, {At: .25, Color: v.middle.Mix(v.near, .32)}, {At: 1, Color: v.near}}}, 0)
	for range 55 {
		y := v.between(239, 337)
		w := v.between(1, 19) * (1 + (y-240)*.008)
		dx := (y-238)*.25 + 17
		v.box(v.light.Alpha(v.between(.24, .9)), x+v.between(-dx, dx)-w/2, y, w, v.between(.5, 1.7))
	}
	for range 34 {
		v.box(v.light.Alpha(.23), v.between(-350, 350), v.between(241, 322), v.between(6, 36), 1)
	}
}

func (v printView) beacon() {
	v.shape(v.near, -85, 360, -67, 345, -32, 331, -16, 298, 8, 291, 22, 249, 54, 237, 98, 246, 123, 260, v.right, 271, v.right, 360)
	v.shape(v.middle.Mix(v.near, .59), -32, 331, -16, 298, 8, 291, 22, 249, 54, 237, 34, 255, 20, 287, 21, 293, 2, 303, -6, 316)
	tower := v.light.Mix(v.low, .44)
	v.shape(tower, 35, 241, 42, 145, 57, 145, 65, 241)
	v.shape(v.high, 50, 147, 57, 145, 65, 241, 54, 241)
	v.box(v.near, 36, 143, 27, 5)
	v.FillPathGradient(v.path(46, 131, -155, 111, -155, 156, 46, 135).Close(), ui.LinearGradient{Angle: 90, From: v.light.Alpha(0), To: v.light.Alpha(.62)})
	v.box(v.near, 40, 126, 19, 17)
	v.box(v.light, 42, 128, 9, 14)
	v.box(v.light, 53, 128, 4, 14)
	v.shape(v.near, 35, 126, 50, 116, 64, 126)
	v.line(v.near, 50, 107, 50, 119, 1.6)
	v.box(v.near, 45, 167, 3, 7)
	v.box(v.near, 44, 192, 4, 7)
	v.box(v.near, 43, 217, 4, 7)
	v.box(v.low, 63, 216, 30, 26)
	v.shape(v.near, 57, 218, 77, 204, 99, 218)
	v.box(v.near, 79, 227, 5, 15)
	v.line(v.near, 13, 242, 104, 242, 3)
	for x := float32(15); x < 103; x += 8 {
		v.line(v.near, x, 231, x, 243, 1)
	}
	v.line(v.near, 15, 232, 104, 232, 1)
}

func (v printView) railway() {
	// Viaduct and power lines.
	v.box(v.near, v.left, 253, v.right-v.left, 7)
	for x := float32(-340); x < v.right; x += 92 {
		v.shape(v.near, x-18, 258, x+18, 258, x+6, 275, x+6, 360, x-6, 360, x-6, 275)
	}
	for x := float32(-430); x < v.right; x += 154 {
		v.box(v.near, x, 163, 3, 90)
		v.box(v.near, x-6, 174, 18, 2)
		q := v.path(x, 176).QuadTo(v.x+(x+77)*v.unit, v.y+194*v.unit, v.x+(x+154)*v.unit, v.y+176*v.unit)
		v.StrokePath(q, v.unit, v.near)
	}
	v.box(v.near, v.left, 201, v.right-v.left, 1)
	for x := float32(46); x > v.left-90; x -= 90 {
		v.Fill(v.rect(x, 222, 88, 28), v.near, 4*v.unit)
		v.box(v.near.Mix(v.middle, .37), x+2, 224, 84, 2)
		v.box(v.middle, x+2, 242, 84, 2)
		for i := range 7 {
			v.box(v.light.Alpha(v.between(.66, 1)), x+5+float32(i)*11.6, 230, 8, 9)
		}
		v.box(v.near, x+8, 249, 72, 4)
	}
	v.box(v.near, v.left, 248, v.right-v.left, 1)
	v.shape(v.near, v.left, 313, -124, 311, -87, 321, -52, 340, 23, 358, 65, 339, 96, 338, 145, 319, v.right, 297, v.right, 360, v.left, 360)
}

func (v printView) city() {
	for depth := range 2 {
		x := float32(-420)
		c := v.near.Mix(v.middle, float32(1-depth)*.38)
		for x < v.right {
			w := v.between(10, 31)
			y := v.between(176, 217) + float32(depth)*13
			v.box(c, x, y, w, 238-y)
			v.box(c, x+2, y-4, w*.45, 5)
			if depth == 1 {
				for range 3 {
					v.box(v.light.Alpha(.76), x+v.between(1, w-4), v.between(y+1, 235), 3, 1.7)
				}
			}
			x += w
		}
	}
}

func (v printView) tower() {
	v.line(v.near, 36, 70, 36, 174, 2.2)
	v.dot(v.light, 36, 69, 1.5)
	v.box(v.near, 32, 97, 8, 19)
	v.box(v.near, 27, 121, 18, 6)
	v.shape(v.near, 10, 237, 30, 166, 34, 116, 38, 116, 42, 166, 64, 237, 56, 237, 43, 216, 29, 216, 15, 237)
	v.box(v.near, 18, 185, 36, 7)
	v.box(v.light, 21, 186, 30, 2)
	v.box(v.light, 29, 123, 14, 1.5)
	for i := range 7 {
		y := float32(i)*8 + 132
		v.box(v.low, 34, y, 4, 2)
	}
	v.shape(v.near, v.left, 360, v.left, 309, -111, 301, -80, 320, -11, 314, 46, 329, 82, 307, v.right, 296, v.right, 360)
}

func (v printView) wires() {
	for i := range 4 {
		y := float32(i*12 + 78)
		q := v.path(v.left, y-131).QuadTo(v.x-110*v.unit, v.y+(y+76)*v.unit, v.x+42*v.unit, v.y+y*v.unit)
		q.QuadTo(v.x+164*v.unit, v.y+(y+88)*v.unit, v.x+v.right*v.unit, v.y+(y-75)*v.unit)
		v.StrokePath(q, 1.3*v.unit, v.near)
		v.box(v.near, 24, y, 36, 2)
		v.box(v.near, 27, y-3, 3, 4)
		v.box(v.near, 52, y-3, 3, 4)
	}
	v.box(v.near, 39, 66, 6, 279)
	v.box(v.near, 29, 126, 11, 20)
	v.shape(v.near, v.left, 360, v.left, 311, -39, 309, -39, 321, 38, 321, 38, 285, v.right, 285, v.right, 360)
	v.line(v.near, v.left, 274, v.right, 274, 2)
	for x := float32(-175); x < v.right; x += 38 {
		v.box(v.near, x, 273, 3, 57)
	}
}

func (v printView) boat() {
	v.shape(v.near, -7, 277, 91, 277, 70, 288, 4, 288)
	v.line(v.near, 39, 141, 39, 278, 2)
	v.shape(v.light, 35, 148, 35, 270, -11, 270)
	v.shape(v.low, 43, 172, 84, 264, 43, 268)
	v.shape(v.near, 39, 141, 56, 145, 39, 149)
	v.shape(v.near.Alpha(.38), 5, 293, 67, 293, 82, 308, 46, 311, 75, 315, 46, 319, 42, 347, 29, 311, -3, 305, 20, 302)
}

func (v printView) balloon(x, y, r float32) {
	c := v.near.Mix(v.middle, .2)
	v.dot(c, x, y, r)
	v.shape(c, x-r*.92, y+r*.4, x+r*.92, y+r*.4, x+r*.16, y+r*1.45, x-r*.16, y+r*1.45)
	v.box(c, x-r*.13, y+r*1.55, r*.26, r*.2)
	p := v.path(x, y-r)
	p.QuadTo(v.x+(x-r*1.14)*v.unit, v.y+(y-r*.62)*v.unit, v.x+(x-r*.2)*v.unit, v.y+(y+1.32*r)*v.unit)
	p.QuadTo(v.x+(x-r*.54)*v.unit, v.y+(y-r*.61)*v.unit, v.x+x*v.unit, v.y+(y-r)*v.unit)
	v.FillPath(p.Close(), v.light)
	q := v.path(x, y-r)
	q.QuadTo(v.x+(x+r*1.14)*v.unit, v.y+(y-r*.62)*v.unit, v.x+(x+r*.2)*v.unit, v.y+(y+1.32*r)*v.unit)
	q.QuadTo(v.x+(x+r*.54)*v.unit, v.y+(y-r*.61)*v.unit, v.x+x*v.unit, v.y+(y-r)*v.unit)
	v.FillPath(q.Close(), v.low)
}
