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

// A series keeps its color and landscape across pages, including when a
// local cover has not arrived yet.
type tone uint8

var tones = [...]s.Color{
	s.LightDark(s.Hex("#E6E7F6"), s.Hex("#222138")),
	s.LightDark(s.Hex("#F9E8E8"), s.Hex("#37232C")),
	s.LightDark(s.Hex("#DEF0F3"), s.Hex("#172D36")),
	s.LightDark(s.Hex("#E6EDF8"), s.Hex("#1C253B")),
	s.LightDark(s.Hex("#F3E5F2"), s.Hex("#302036")),
	s.LightDark(s.Hex("#E0F1EC"), s.Hex("#192F2E")),
	s.LightDark(s.Hex("#E8EAF6"), s.Hex("#232638")),
	s.LightDark(s.Hex("#F8E7E0"), s.Hex("#35232A")),
}

func (t tone) color() s.Color { return tones[int(t)%len(tones)] }

func toneOf(id domain.SeriesID) tone { return tone(max(id, -id)) }

// A mark, e.g. an episode number, needs a quiet field. For a poster without
// a mark, use the view that identifies the series on the home page.
func (d *desk) sleeve(t tone, h float32, mark func()) ui.Element {
	return ui.Box().Style(s.Overflow(s.Clip), s.Background(t.color())).Children(func() {
		if mark == nil {
			d.gallery.scenery(posterPrint(t, h))
		} else {
			ui.Row().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Height(h*0.84), center).Children(mark)
		}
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
	if file == "" {
		return d.sleeve(t, h, nil)
	}
	return ui.Box().Style(s.Overflow(s.Clip), s.Background(t.color())).Children(func() {
		ui.DynamicOn(c.Scale().Get, func(scale float32) {
			d.gallery.illustrated(picture{file, int(math.Ceil(float64(side * scale)))}, posterPrint(t, h), fade)
		})
	})
}

// picture names a cover file at the length of its longer side in pixels.
type picture struct {
	file string
	size int
}

// Both local covers and built-in landscape prints share the same
// memory limit and workers. Values used as keys must be comparable.
type pictureSource interface {
	decode() *ui.Bitmap
	estimate() int
}

func (k picture) estimate() int { return 4 * k.size * k.size * 2 / 3 }

func (k picture) decode() *ui.Bitmap {
	data, err := os.ReadFile(k.file)
	if err != nil {
		return nil
	}
	b, err := ui.DecodeBitmapScaled(data, k.size)
	if err != nil {
		return nil
	}
	return b
}

// gallery reads covers off the main thread and keeps those on screen, and as
// many others as fit its budget. Its methods run on the main thread.
type gallery struct {
	run    func(func(context.Context) func())
	slots  chan struct{}
	budget int
	used   int
	items  map[pictureSource]*frame
	idle   *list.List // of pictureSource, oldest first
}

type frame struct {
	image  *ui.Signal[ui.ImageSource] // nil until read, and for good if that fails
	failed *ui.Signal[bool]
	bytes  int
	refs   int
	idle   *list.Element
}

func newGallery(run func(func(context.Context) func())) *gallery {
	return &gallery{
		run: run, budget: 192 << 20, items: map[pictureSource]*frame{}, idle: list.New(),
		slots: make(chan struct{}, max(1, min(4, runtime.NumCPU()-1))),
	}
}

// Keep the tone while decoding a real file. Flashing the illustration
// first makes scrolling through a library of local covers distracting.
func (g *gallery) illustrated(k picture, fallback landscape, in s.Attr) {
	f := g.acquire(k)
	ui.Show(f.failed.Get, func() { g.scenery(fallback) })
	showImage(f.image, .5, in)
}

// An image already in the gallery needs no entrance transition.
func showImage(img *ui.Signal[ui.ImageSource], anchor float32, in s.Attr) {
	ready := img.Peek() != nil
	ui.Show(func() bool { return img.Get() != nil }, func() {
		el := ui.Image(func() ui.ImageSource { return img.Get() }).Fit(ui.Cover).ObjectPosition(anchor, .5).AccessHidden(true).Style(cover, s.Width(s.Fill), s.Height(s.Fill))
		if !ready {
			el.Style(in)
		}
	})
}

// hold returns the picture for as long as the component calling it lasts.
func (g *gallery) hold(k pictureSource) *ui.Signal[ui.ImageSource] {
	return g.acquire(k).image
}

func (g *gallery) acquire(k pictureSource) *frame {
	f := g.items[k]
	if f != nil {
		f.refs++
		if f.idle != nil {
			g.idle.Remove(f.idle)
			f.idle = nil
		}
	} else {
		f = &frame{refs: 1, image: ui.NewSignal[ui.ImageSource](nil), failed: ui.NewSignal(false), bytes: k.estimate()}
		g.items[k] = f
		g.used += f.bytes
		g.run(func(ctx context.Context) func() {
			select {
			case g.slots <- struct{}{}:
				defer func() { <-g.slots }()
			case <-ctx.Done():
				return nil
			}
			b := k.decode()
			if b == nil {
				return func() {
					f.failed.Set(true)
					if f.refs == 0 && g.items[k] == f {
						g.discard(k)
					}
				}
			}
			return func() { f.image.Set(b) }
		})
	}
	ui.OnCleanup(func() {
		if f.refs--; f.refs == 0 {
			// A rescan can repair an invalid file at the same path.
			if f.failed.Peek() {
				g.discard(k)
				return
			}
			f.idle = g.idle.PushBack(k)
			g.trim()
		}
	})
	g.trim()
	return f
}

func (g *gallery) trim() {
	for g.used > g.budget && g.idle.Len() > 0 {
		g.discard(g.idle.Front().Value.(pictureSource))
	}
}

func (g *gallery) discard(k pictureSource) {
	f := g.items[k]
	if f.idle != nil {
		g.idle.Remove(f.idle)
	}
	g.used -= f.bytes
	delete(g.items, k)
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
