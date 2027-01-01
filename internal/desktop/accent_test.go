package desktop

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
	"utsuri/internal/schedule"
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

func TestUnreadableCoverDoesNotClaimAnAccent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "broken.png")
	if err := os.WriteFile(file, []byte("not a cover"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", file, file + ".missing"} {
		if got := analyzeCoverFile(path, toneOf(1)); got.hasHue || got.lightWash.A == 0 || got.darkWash.A == 0 {
			t.Fatalf("invalid cover should have a fallback wash but no measured hue: %+v", got)
		}
	}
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
	if err := w.Click("跟随番剧取色"); err != nil {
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
		if look := analyzeCoverFile(file, 0); !look.hasHue || look.hue < 165 || look.hue > 185 {
			t.Errorf("%s has hue %.0f, %v", name, look.hue, look.hasHue)
		}
	}
}

func TestCalendarUsesTheSelectedDayForAccent(t *testing.T) {
	r := newRig(t, "Home")
	r.see("Home")
	d := r.desk
	d.set(func(p *settings.Settings) { p.AccentFromCover, p.Accent = true, "#4b9f4a" })
	var w schedule.Week
	dir := t.TempDir()
	_, today := weekOf(time.Now())
	for k, v := range []struct {
		name  string
		color color.NRGBA
	}{
		{"海岸", color.NRGBA{B: 220, A: 255}},
		{"日落", color.NRGBA{R: 220, A: 255}},
		{"黑白", color.NRGBA{R: 100, G: 100, B: 100, A: 255}},
	} {
		wd := time.Weekday((today + k + 1) % 7)
		file := writeSolidPNG(t, dir, v.name+".png", 40, 60, v.color)
		d.calendarCover(v.name).Set(calendarCover{file: file})
		w.Days[wd] = []schedule.Entry{{ID: 100 + k, Title: v.name, Cover: v.name, Weekday: wd}}
	}
	openWeek(t, r, w, nil)
	check := func(label string, want shades) {
		t.Helper()
		r.until(label, func() bool { return d.accentSource.Peek() == label && d.shades.Peek() == want })
	}
	check("海岸 · 封面", coverShades(240, 1))
	r.press(dayLabel((today + 1) % 7))
	check("日落 · 封面", coverShades(0, 1))
	r.press(dayLabel((today + 2) % 7))
	check("使用所选强调色", shadesOf(s.Hex("#4b9f4a")))
	r.press(dayLabel(today))
	r.press("观看历史")
	check("使用所选强调色", shadesOf(s.Hex("#4b9f4a")))
	r.rest()
	if got := d.accentSource.Peek(); got != "使用所选强调色" {
		t.Fatalf("a late cover recolored history: %q", got)
	}
}

func TestExploreAccentTracksFirstResultAndStopsWhenDisabled(t *testing.T) {
	r := newExploreRig(t, func(searched) (int, []searchHit, int) { return 0, nil, 200 })
	r.SetReduceMotion(true)
	d := r.desk
	d.set(func(p *settings.Settings) { p.AccentFromCover = true })
	var w schedule.Week
	dir := t.TempDir()
	for i, name := range []string{"晴空", "落日"} {
		c := color.NRGBA{R: uint8(200 * i), B: uint8(200 * (1 - i)), A: 255}
		file := writeSolidPNG(t, dir, name+".png", 40, 60, c)
		d.calendarCover(name).Set(calendarCover{file: file})
		w.Days[0] = append(w.Days[0], schedule.Entry{ID: 100 + i, Title: name, Cover: name, Doing: 100 - i, Score: float64(7 + i), Votes: 100})
	}
	r.open(w)
	r.until("blue leading cover", func() bool {
		return d.accentSource.Peek() == "晴空 · 封面" && d.shades.Peek() == coverShades(240, 1)
	})
	r.press("评分")
	r.until("red leading cover", func() bool {
		return d.accentSource.Peek() == "落日 · 封面" && d.shades.Peek() == coverShades(0, 1)
	})
	d.set(func(p *settings.Settings) { p.AccentFromCover = false })
	r.rest()
	if d.shades.Peek() != standard || d.accentSource.Peek() != "" {
		t.Fatal("the cover overrides a manual choice")
	}
	d.set(func(p *settings.Settings) { p.AccentFromCover = true })
	r.until("accent restored", func() bool { return d.accentSource.Peek() == "落日 · 封面" })
	d.set(func(p *settings.Settings) { p.Explore = false })
	r.until("detached wall", func() bool {
		return d.wallColor.Peek().look == nil && d.accentSource.Peek() == "使用所选强调色" && d.shades.Peek() == standard
	})
	checkHeroBindings(t, r.Tester)
}

func TestAccentKeepsHomeBackdropOnFirstDetailVisit(t *testing.T) {
	r := newRig(t, "纸船")
	d := r.desk
	file := writeSolidPNG(t, r.dir, "wide.png", 160, 90, color.NRGBA{B: 210, A: 255})
	d.requests.Wait()
	d.calls.artwork = func(context.Context, domain.SeriesID) (domain.Artwork, error) {
		return domain.Artwork{Backdrop: file}, nil
	}
	r.SetReduceMotion(true)
	r.see("开始播放")
	r.reload()
	id := d.shelf.Peek().cards[0].Series.ID
	d.set(func(p *settings.Settings) { p.AccentFromCover = true })
	blue := coverShades(240, 1)
	r.until("home backdrop", func() bool {
		return d.shades.Peek() == blue && d.sceneLook(id).backdrop.Peek().hasHue
	})
	if d.details[id] != nil {
		t.Fatal("detail already cached")
	}
	d.openSeries(id, "")
	r.see("播放第 1 集")
	r.rest()
	if d.shades.Peek() != blue || d.accentSource.Peek() != "纸船 · 横图" {
		t.Fatal(d.shades.Peek(), d.accentSource.Peek())
	}
	checkHeroBindings(t, r.Tester)
}

func TestAccentAndArtworkShareOnePendingAnalysis(t *testing.T) {
	r := newRig(t, "纸船")
	r.see("开始播放")
	d := r.desk
	path := writeSolidPNG(t, r.dir, "wide.png", 160, 90, color.NRGBA{B: 210, A: 255})
	var first, second backdropLook
	d.backdropLook(path, 0, func(v backdropLook) { first = v })
	d.backdropLook(path, 0, func(v backdropLook) { second = v })
	if len(d.artCache.readingBackdrops[path]) != 2 {
		t.Fatal("duplicate reads did not join the pending analysis")
	}
	r.until("shared backdrop", func() bool { return first.hasHue && first == second })
	if len(d.artCache.readingBackdrops[path]) != 0 {
		t.Fatal("retained listeners after delivery")
	}
}

func TestAccentFollowsTheCoverActuallyShownInDetail(t *testing.T) {
	r := newRig(t, "帆船")
	r.see("开始播放")
	d := r.desk
	d.set(func(s *settings.Settings) { s.AccentFromCover = true })
	id := d.shelf.Peek().cards[0].Series.ID
	// The detail read can see the new cover before the shelf is reloaded.
	m := domain.Metadata{SeriesID: id, Subject: domain.Subject{ID: 55, Title: "帆船"}, Origin: domain.OriginManual, Season: 1, CheckedAt: time.Now()}
	path := writeSolidPNG(t, r.dir, "blue.png", 120, 180, color.NRGBA{B: 210, A: 255})
	if ok, err := r.app.SaveMetadata(t.Context(), m, path, nil); err != nil || !ok {
		t.Fatal(ok, err)
	}
	d.openSeries(id, "")
	r.see("播放第 1 集")
	drainDownloads(r)
	r.rest()
	if d.details[id].card.Series.CoverPath != path || d.accentSource.Peek() != "帆船 · 封面" || d.shades.Peek() != coverShades(240, 1) {
		t.Fatal(d.details[id].card.Series.CoverPath, d.accentSource.Peek(), d.shades.Peek())
	}
}
