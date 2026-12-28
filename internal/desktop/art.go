package desktop

import (
	"container/list"
	"context"
	"math"
	"os"
	"runtime"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
)

// tone is the plain color that stands for something without a picture. Series
// that follow each other get different ones.
type tone uint8

var tones = [...]s.Color{
	s.LightDark(s.Hex("#DBE4F4"), s.Hex("#2C2E30")), // slate
	s.LightDark(s.Hex("#EFDFE4"), s.Hex("#3B2A28")), // rose
	s.LightDark(s.Hex("#D4E7E7"), s.Hex("#213230")), // teal
	s.LightDark(s.Hex("#EFE6D4"), s.Hex("#353024")), // sand
	s.LightDark(s.Hex("#E4DEF1"), s.Hex("#3A2C23")), // plum
	s.LightDark(s.Hex("#DAE8DC"), s.Hex("#263228")), // moss
}

func (t tone) color() s.Color { return tones[int(t)%len(tones)] }

func toneOf(id domain.SeriesID) tone { return tone(max(id, -id) % domain.SeriesID(len(tones))) }

// sleeve is what shows without a picture: a plain color and a quiet mark. A nil
// mark is the icon of a film.
func sleeve(t tone, w, h float32, mark func()) ui.Element {
	return ui.Box().Style(s.Overflow(s.Clip), s.Background(t.color()), s.BorderWidth(1), s.BorderColor(hairline)).Children(func() {
		if mark == nil {
			mark = duo(duoFilm, min(max(min(w, h)*0.26, 18), 56))
		}
		ui.Row().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Height(h*0.84), center).Children(mark)
	})
}

// numeral marks the still of an episode, which has no picture of its own.
func numeral(e *domain.Episode) func() {
	if e == nil || e.Number == nil || e.Kind.Extra() {
		return nil
	}
	return func() {
		ui.Text(number(*e.Number)).Style(s.FontSize(22), s.FontWeight(s.Semibold), s.TextColor(quiet), s.FontFeatures("tnum"), s.MarginTop(9))
	}
}

// art shows a cover in a box of w by h DIPs, over the sleeve that stands in
// until it is read, or for good when there is none.
func (d *desk) art(t tone, file string, w, h float32) ui.Element {
	return d.artAt(t, file, w, h, max(w, h))
}

// artAt reads the cover for a longer side of side DIPs, for one that shows in
// several sizes: it is there at once in each.
func (d *desk) artAt(t tone, file string, w, h, side float32) ui.Element {
	c := ui.Current()
	el := sleeve(t, w, h, nil)
	if file == "" {
		return el
	}
	return el.Style(s.BorderWidth(0)).Children(func() {
		ui.DynamicOn(c.Scale().Get, func(scale float32) {
			img := d.gallery.hold(picture{file, int(math.Ceil(float64(side * scale)))})
			ready := img.Peek() != nil
			ui.Show(func() bool { return img.Get() != nil }, func() {
				in := ui.Image(func() ui.ImageSource { return img.Get() }).Fit(ui.Cover).AccessHidden(true).Style(cover, s.Width(s.Fill), s.Height(s.Fill))
				if !ready {
					in.Style(fade)
				}
			})
		})
	})
}

// picture names a cover file at the length of its longer side in pixels.
type picture struct {
	file string
	size int
}

// gallery reads covers off the main thread and keeps those on screen, and as
// many others as fit its budget. Its methods run on the main thread.
type gallery struct {
	run    func(func(context.Context) func())
	slots  chan struct{}
	budget int
	used   int
	items  map[picture]*frame
	idle   *list.List // of picture, oldest first
}

type frame struct {
	image *ui.Signal[ui.ImageSource] // nil until read, and for good if that fails
	bytes int
	refs  int
	idle  *list.Element
}

func newGallery(run func(func(context.Context) func())) *gallery {
	return &gallery{
		run: run, budget: 192 << 20, items: map[picture]*frame{}, idle: list.New(),
		slots: make(chan struct{}, max(1, min(4, runtime.NumCPU()-1))),
	}
}

// hold returns the picture for as long as the component calling it lasts.
func (g *gallery) hold(k picture) *ui.Signal[ui.ImageSource] {
	f := g.items[k]
	if f == nil {
		f = &frame{image: ui.NewSignal[ui.ImageSource](nil), bytes: 4 * k.size * k.size * 2 / 3}
		g.items[k] = f
		g.used += f.bytes
		g.run(func(ctx context.Context) func() {
			select {
			case g.slots <- struct{}{}:
				defer func() { <-g.slots }()
			case <-ctx.Done():
				return nil
			}
			data, err := os.ReadFile(k.file)
			if err != nil {
				return nil
			}
			b, err := ui.DecodeBitmapScaled(data, k.size)
			if err != nil {
				return nil
			}
			return func() { f.image.Set(b) }
		})
	} else if f.idle != nil {
		g.idle.Remove(f.idle)
		f.idle = nil
	}
	f.refs++
	ui.OnCleanup(func() {
		if f.refs--; f.refs == 0 {
			f.idle = g.idle.PushBack(k)
			g.trim()
		}
	})
	g.trim()
	return f.image
}

func (g *gallery) trim() {
	for g.used > g.budget && g.idle.Len() > 0 {
		k := g.idle.Remove(g.idle.Front()).(picture)
		g.used -= g.items[k].bytes
		delete(g.items, k)
	}
}

// guard serializes background reloads: while one runs, further requests
// collapse into one more.
type guard struct {
	mu           sync.Mutex
	busy, queued bool
}

func (g *guard) begin() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.busy {
		g.queued = true
		return false
	}
	g.busy = true
	return true
}

func (g *guard) again() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.queued {
		g.queued = false
		return true
	}
	g.busy = false
	return false
}
