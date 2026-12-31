package desktop

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The same series keeps its view as the wall is resized or a file becomes
// unreadable. Never flash that view before a local poster finishes decoding.
func TestPosterFallback(t *testing.T) {
	const w, h = 120, 180
	picture := func(id tone, path string) (start, rest *image.RGBA) {
		var read func(context.Context) func()
		d := desk{gallery: newGallery(func(f func(context.Context) func()) { read = f })}
		window := ui.NewTester(func() {
			d.art(id, path, w, h).Style(s.Width(w), s.Height(h), s.Radius(12))
		}, w, h)
		defer window.Close()
		start = window.Image()
		for read != nil {
			next := read
			read = nil
			if post := next(t.Context()); post != nil {
				post()
			}
			window.Frame()
		}
		window.Advance(time.Second)
		rest = window.Image()
		window.Resize(108, 162)
		window.Resize(w, h)
		window.Advance(time.Second)
		if !bytes.Equal(rest.Pix, window.Image().Pix) {
			t.Fatal("a resize changed the same poster")
		}
		return
	}
	_, plain := picture(3, "")
	_, other := picture(4, "")
	if bytes.Equal(plain.Pix, other.Pix) {
		t.Fatal("neighbouring titles share a poster")
	}
	_, unreadable := picture(3, filepath.Join(t.TempDir(), "gone.png"))
	if !bytes.Equal(plain.Pix, unreadable.Pix) {
		t.Fatal("missing and unreadable covers should show the same fallback")
	}
	want := color.NRGBA{R: 137, G: 187, B: 209, A: 255}
	start, local := picture(3, writeSolidPNG(t, t.TempDir(), "cover.png", w, h, want))
	if start.RGBAAt(10, 18) != start.RGBAAt(10, 140) || bytes.Equal(start.Pix, plain.Pix) {
		t.Fatal("a local poster first flashed an illustration")
	}
	if c := color.NRGBAModel.Convert(local.At(w/2, h/2)); c != want {
		t.Fatalf("local poster obscured: %v, want %v", c, want)
	}
	// Even a very small cover should have both sky and foreground, and its
	// silhouette should stop at the rounded corners.
	if plain.At(w/2, 12) == plain.At(w/2, h-12) || plain.At(0, 0) != local.At(0, 0) {
		t.Fatal("flat or unclipped fallback")
	}
}

// A pair of equal prints should cost one decoding job. Changing display
// density may require one more, but resizing or moving back should not.
func TestLandscapeFollowsDisplayAndGalleryBudget(t *testing.T) {
	var jobs int
	g := newGallery(func(func(context.Context) func()) { jobs++ })
	key := stagePrint(4)
	w := ui.NewTester(func() {
		g.scenery(key)
		g.scenery(key)
	}, 700, 400)
	defer w.Close()
	w.Resize(800, 420)
	w.SetScale(2)
	w.Resize(820, 440)
	w.SetScale(1)
	if jobs != 2 || g.used != key.estimate()+key.at(1).estimate() {
		t.Fatalf("%d decodes, %d bytes after resize", jobs, g.used)
	}
	g.budget = 0
	g.trim()
	if len(g.items) != 1 || g.used != key.at(1).estimate() || g.items[key.at(1)].refs != 2 {
		t.Errorf("active artwork not retained separately from idle: %d, %d", len(g.items), g.used)
	}
}

// A bad file can be replaced in place. It may finish failing before or
// after the last visible reference disappears.
func TestPosterRetriesRepairedFile(t *testing.T) {
	for _, late := range []bool{false, true} {
		var jobs []func(context.Context) func()
		g := newGallery(func(job func(context.Context) func()) { jobs = append(jobs, job) })
		active := ui.NewSignal(true)
		name := filepath.Join(t.TempDir(), "poster.png")
		k := picture{name, 180}
		var current *ui.Signal[ui.ImageSource]
		win := ui.NewTester(func() {
			ui.Show(active.Get, func() { current = g.hold(k) })
		}, 120, 180)
		failed := jobs[0](t.Context())
		if !late {
			failed()
		}
		active.Set(false)
		win.Frame()
		if late {
			failed()
		}
		if len(g.items) != 0 || g.used != 0 || g.idle.Len() != 0 {
			t.Fatal("failed file retained after unmount")
		}
		writeSolidPNG(t, filepath.Dir(name), filepath.Base(name), 120, 180, color.NRGBA{3, 4, 5, 255})
		active.Set(true)
		win.Frame()
		if len(jobs) != 2 {
			t.Fatal("failed file was not retried")
		}
		jobs[1](t.Context())()
		if current.Peek() == nil {
			t.Fatal("no picture after repair")
		}
		win.Close()
	}
}

func TestImmediatePosterFailure(t *testing.T) {
	g := newGallery(func(job func(context.Context) func()) { job(t.Context())() })
	k := picture{filepath.Join(t.TempDir(), "missing.png"), 96}
	win := ui.NewTester(func() { g.hold(k) }, 64, 96)
	if g.items[k] == nil || g.items[k].refs != 1 {
		t.Error("an immediate failure discarded a mounted poster")
	}
	win.Close()
	if len(g.items) != 0 || g.used != 0 {
		t.Error("an unmounted failure still takes space")
	}
}
