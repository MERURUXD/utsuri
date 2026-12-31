package desktop

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/settings"
)

// Any color a user can pick has to read as text, and carry text, in both
// themes, also while it is hovered.
func TestAccentsStayReadable(t *testing.T) {
	check := func(name string, v shades) {
		t.Helper()
		for _, dark := range []bool{false, true} {
			th := themeOf(dark, v)
			for what, pair := range map[string][2]s.Color{
				"on the page":     {th.Accent, th.Background},
				"on a card":       {th.Accent, th.Surface},
				"on a raised tab": {th.Accent, th.SurfaceHover},
				"under its text":  {th.AccentText, th.Accent},
				"hovered":         {th.AccentText, th.AccentHover},
				"pressed":         {th.AccentText, th.AccentPressed},
			} {
				if got := contrast(pair[0], pair[1]); got < 4.4 {
					t.Errorf("%s, dark %v, %s: contrast %.2f", name, dark, what, got)
				}
			}
		}
	}
	check("standard", standard)
	for _, v := range presets {
		check(v.name, shadesOf(s.Hex(v.color)))
	}
	for h := 0.0; h < 360; h += 15 {
		for _, sat := range []float64{0, 0.5, 1} {
			for _, l := range []float64{0, 0.25, 0.5, 0.75, 1} {
				check("picked", shadesOf(hsl(h, sat, l)))
			}
			check("cover", coverShades(h, sat))
		}
	}
	for i := range tones {
		if v, ok := toneShades(tone(i)); ok {
			check("tone", v)
		}
	}
}

func TestDarkThemeIsNeutral(t *testing.T) {
	for name, c := range map[string]s.Color{
		"ground": ground, "surface": surface, "border": border, "raised": raised, "raisedUp": raisedUp, "ink": ink, "muted": muted,
		"soft": soft, "field": field, "heroInk": heroInk, "toggleOff": toggleOff, "quiet": quiet,
	} {
		if _, v, _ := c.Pair(); v.R != v.G || v.G != v.B {
			t.Errorf("%s is %v in the dark", name, v)
		}
	}
}

func painted(c color.Color) image.Image {
	m := image.NewRGBA(image.Rect(0, 0, 60, 90))
	for i := range 60 * 90 {
		m.Set(i%60, i/60, c)
	}
	return m
}

func TestMainHue(t *testing.T) {
	m := painted(color.RGBA{90, 90, 90, 255}).(*image.RGBA)
	if _, _, ok := mainHue(m); ok {
		t.Error("a gray picture has a hue")
	}
	for i := range 60 * 30 {
		m.Set(i%60, i/60, color.RGBA{220, 40, 40, 255})
	}
	if hue, _, ok := mainHue(m); !ok || hue > 10 && hue < 350 {
		t.Errorf("hue %v, %v, want red", hue, ok)
	}
	if _, _, ok := mainHue(image.NewRGBA(image.Rectangle{})); ok {
		t.Error("an empty picture has a hue")
	}
}

func TestAccentFollowsTheCover(t *testing.T) {
	r := newRig(t, "Alpha")
	r.see("Alpha")
	f, err := os.Create(filepath.Join(r.dir, "media", "Alpha (2024)", "cover.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, painted(color.RGBA{30, 160, 60, 255})); err != nil {
		t.Fatal(err)
	}
	f.Close()
	d := r.desk.desk
	if d.shades.Peek() != standard {
		t.Fatalf("starts with %v", d.shades.Peek())
	}
	r.until("a cover", func() bool {
		r.desk.Rescan() // ignored while the scan at launch still runs
		return d.shelf.Peek().cards[0].Series.CoverPath != ""
	})
	d.c.Post(func() { d.set(func(p *settings.Settings) { p.AccentFromCover = true }) })
	r.until("a green accent", func() bool {
		h, _, _ := toHSL(d.shades.Peek().dark)
		return h > 120 && h < 150
	})
	if got := d.c.Theme().Accent; got != d.shades.Peek().dark && got != d.shades.Peek().light {
		t.Errorf("the window shows %v", got)
	}
	d.c.Post(func() {
		d.set(func(p *settings.Settings) { p.Accent, p.AccentFromCover = "#dc4f58", false })
	})
	r.until("the chosen accent", func() bool { return d.shades.Peek() == shadesOf(s.Hex("#dc4f58")) })
}

func TestSettingsChooseTheAccent(t *testing.T) {
	r := newRig(t)
	w := ui.NewTester(r.desk.SettingsView, 600, 560)
	defer w.Close()
	w.Advance(time.Second)
	if err := w.Click("绿"); err != nil {
		t.Fatal(err)
	}
	w.Advance(time.Second)
	if got := r.prefs.Get(); got.Accent != "#4b9f4a" || got.AccentFromCover {
		t.Errorf("saved %q, %v", got.Accent, got.AccentFromCover)
	}
	if err := w.Click("从封面取色"); err != nil {
		t.Fatal(err)
	}
	w.Advance(time.Second)
	if got := r.prefs.Get(); got.Accent != "#4b9f4a" || !got.AccentFromCover {
		t.Errorf("saved %q, %v", got.Accent, got.AccentFromCover)
	}
	if err := w.Click("自定义"); err != nil {
		t.Fatal(err)
	}
	w.Advance(time.Second)
	if err := w.Click("色值"); err != nil {
		t.Fatal(err)
	}
	w.Key(ui.Cmd, ui.KeyA)
	w.Type("12F")
	w.Advance(time.Second)
	if got := r.prefs.Get().Accent; got != "#4b9f4a" {
		t.Errorf("half a code saved %q", got)
	}
	w.Type("0a0")
	if got := r.desk.shades.Peek(); got != shadesOf(s.Hex("#12f0a0")) {
		t.Errorf("shows %v at once", got)
	}
	w.Advance(time.Second)
	if got := r.prefs.Get(); got.Accent != "#12f0a0" || got.AccentFromCover {
		t.Errorf("saved %q, %v", got.Accent, got.AccentFromCover)
	}
	at, ok := w.AccessByRole(ui.RoleSlider, "色相")
	if !ok {
		t.Fatal("no slider of hues")
	}
	w.ClickAt(ui.Point{X: at.Bounds.X + at.Bounds.W - 2, Y: at.Bounds.Y + at.Bounds.H/2})
	w.Advance(time.Second)
	if h, _, _ := toHSL(s.Hex(r.prefs.Get().Accent)); h < 350 {
		t.Errorf("the end of the hues saved %q", r.prefs.Get().Accent)
	}
}

// A cover the scanner accepts has to show, and to give its color.
func TestWebPCovers(t *testing.T) {
	for _, name := range []string{"lossy", "lossless", "alpha"} {
		file := filepath.Join("testdata", name+".webp")
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		b, err := ui.DecodeBitmapScaled(data, 32)
		if err != nil {
			t.Errorf("%s does not show: %v", name, err)
		} else if w, h := b.Size(); w <= 0 || h <= w {
			t.Errorf("%s shows as %d by %d", name, w, h)
		}
		if hue, _, ok := readHue(file); !ok || hue < 165 || hue > 185 {
			t.Errorf("%s has hue %.0f, %v", name, hue, ok)
		}
	}
}
