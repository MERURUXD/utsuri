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
		if read != nil {
			if post := read(t.Context()); post != nil {
				post()
			}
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
