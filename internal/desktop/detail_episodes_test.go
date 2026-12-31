package desktop

import (
	"context"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

func TestDetailEpisodeNumberFits(t *testing.T) {
	// At 1324 DIPs the four-column grid gives each episode 256 DIPs.
	for _, n := range []float64{110, 111, 112, 110.5, 999.75} {
		e := domain.EpisodeView{
			Episode: domain.Episode{Number: &n},
			Assets:  []domain.AssetView{{Path: "one"}, {Path: "two"}},
		}
		if n == 999.75 {
			e.Assets = append(e.Assets, make([]domain.AssetView, 10)...)
		}
		e.Watch.Watched = true
		var row ui.Element
		w := ui.NewTester(func() {
			row = ui.Row().Style(s.Width(s.Fill)).Children(func() {
				new(desk).numberCard(app.SeasonEpisode{Number: n, Local: &e, Aired: true}, &detail{}, nil)
			})
		}, 256, 72)
		w.Advance(time.Second)
		if !w.HasExactText(episodeName(e.Episode)) || row.Truncated().Peek() {
			t.Errorf("episode %v lost its full number in the watched, multi-version card", n)
		}
		w.Close()
	}
}

func TestDetailEpisodeControls(t *testing.T) {
	for _, layout := range []string{"number", "still"} {
		t.Run(layout, func(t *testing.T) {
			r := newRig(t, "纸船")
			r.see("最近添加")
			d := r.desk
			eps, err := r.app.Episodes(t.Context(), d.shelf.Peek().cards[0].Series.ID)
			if err != nil {
				t.Fatal(err)
			}
			eps[0].Assets[0].Asset.Release.Group = "云朵组"
			eps[1].Assets[0].Path = ""
			eps[1].Assets[0].Asset.Release.Group = "星河组"
			eps[0].Assets = append(eps[0].Assets, eps[1].Assets[0])
			const title = "在山谷尽头的车站等一班开往明天的列车"
			eps[2].Episode.Title = title
			episodes := []app.SeasonEpisode{
				{Local: &eps[0], Aired: true},
				{Local: &eps[1], Aired: true},
				{Number: 4, Aired: true},
				{Number: 5},
				{Local: &eps[2], Aired: true},
			}
			w := ui.NewTester(func() {
				v := &detail{eps: eps}
				art := ui.NewSignal(&domain.Artwork{})
				ui.Row().Style(s.Width(s.Fill)).Children(func() {
					for _, ep := range episodes {
						if layout == "still" {
							d.stillCard(ep, v, art, 256, nil)
						} else {
							d.numberCard(ep, v, nil)
						}
					}
				})
			}, 1280, 460)
			defer w.Close()
			w.Advance(time.Second)
			for _, name := range []string{"第 4 集", "第 5 集"} {
				if name == "第 5 集" && layout == "still" {
					name += " 尚未播出"
				}
				if a, ok := w.AccessNamed(name); !ok || !a.Disabled || a.Focusable || a.Description == "" {
					t.Errorf("%q must explain unavailability and skip focus: found=%v disabled=%v focusable=%v description=%q", name, ok, a.Disabled, a.Focusable, a.Description)
				}
			}
			if err := w.Click("第 2 集"); err != nil || d.player.Peek() != nil {
				t.Fatalf("offline episode started playback: %v", err)
			}
			if err := w.RightClick("第 2 集"); err != nil || !slices.Contains(w.Menu(), "标记为看过") || !slices.Contains(w.Menu(), "更正识别…") {
				t.Fatalf("offline episode lost its context menu: %v %q", err, w.Menu())
			}
			w.CloseMenu()
			if a, ok := w.AccessNamed("2 个版本"); !ok || !a.Focusable || a.Disabled || a.Description != "第 1 集" {
				t.Errorf("version trigger must be accessible for its episode: found=%v focusable=%v description=%q", ok, a.Focusable, a.Description)
			}
			if err := w.Focus("第 1 集"); err != nil {
				t.Fatal(err)
			}
			w.Key(0, ui.KeyTab)
			if !w.Focused("2 个版本") {
				t.Fatal("Tab skipped the versions")
			}
			w.Key(0, ui.KeyEnter)
			w.Advance(time.Second)
			if !w.HasText("云朵组") || !w.HasText("星河组") {
				t.Fatal("Enter did not open versions")
			}
			if !slices.ContainsFunc(w.AccessAll(), func(a ui.AccessInfo) bool {
				return a.Role == ui.RoleRadio && strings.Contains(a.Name, "星河组") && a.Disabled
			}) {
				t.Error("missing version was not exposed as disabled")
			}
			w.Key(0, ui.KeyEscape)
			w.Advance(time.Second)
			if !w.Focused("2 个版本") {
				t.Error("Escape did not restore version focus")
			}
			w.Key(0, ui.KeyTab)
			if a, ok := w.AccessNamed("第 2 集"); !ok || !a.Focused || !a.Disabled || a.Description != "文件缺失" {
				t.Fatalf("Tab must reach the offline episode with playback disabled: %+v", a)
			}
			w.Key(0, ui.KeyEnter)
			w.Key(ui.Shift, ui.KeyF10)
			for _, label := range []string{"标记为看过", "更正识别…"} {
				if i := slices.Index(w.Menu(), label); i < 0 || !w.SystemMenu().Items[i].Enabled {
					t.Fatalf("Shift+F10 did not offer %q: %q", label, w.Menu())
				}
			}
			if err := w.ChooseMenuItem("从头播放"); err == nil || d.player.Peek() != nil {
				t.Fatal("offline episode allowed keyboard playback")
			}
			w.CloseMenu()
			w.Key(0, ui.KeyTab)
			if !w.Focused("第 3 集 " + title) {
				t.Error("Tab stopped on a read-only episode")
			}
			w.Advance(time.Second)
			if tip, ok := w.AccessByRole(ui.RoleTooltip, ""); !ok || !strings.Contains(tip.Name, title) {
				t.Errorf("focus did not reveal the full title: %q", tip.Name)
			}
			play, _ := w.AccessNamed("第 3 集 " + title)
			w.ClickAt(ui.Point{X: play.Bounds.X + 90, Y: play.Bounds.Y + play.Bounds.H - 26})
			if p := d.player.Peek(); p == nil || p.req.EpisodeID != eps[2].Episode.ID {
				t.Error("clicking the caption did not play the requested episode")
			}
		})
	}
}

func TestStillRowFetchesAfterResize(t *testing.T) {
	sn := app.Season{Number: 1}
	for n := 1; n <= 12; n++ {
		sn.Episodes = append(sn.Episodes, app.SeasonEpisode{
			Online: domain.SubjectEpisode{ID: n, Number: float64(n)}, Aired: true,
		})
	}
	want := color.NRGBA{G: 180, B: 160, A: 255}
	file := writeSolidPNG(t, t.TempDir(), "still.png", 160, 90, want)
	d := &desk{ctx: t.Context(), prefs: ui.NewSignal(settings.Default())}
	d.gallery = newGallery(d.run)
	d.calls.fetchListedStill = func(context.Context, domain.Metadata, int) (domain.Still, error) {
		return domain.Still{File: file, Veiled: file}, nil
	}
	art := ui.NewSignal(&domain.Artwork{})
	rs := ui.NewScrollState()
	w := ui.NewTester(func() {
		d.c = ui.Current()
		d.side = ui.AnimateTo(d.sideTarget, ui.Animation{})
		v := &detail{}
		f := newStillFetcher(d, 1, art, func() bool { return true })
		f.view, f.ctx = ui.NewSignal(v), d.ctx
		d.stillRow(v, sn, art, rs, map[int]bool{}, f, nil)
	}, 900, 260)
	defer w.Close()
	load := func() {
		d.requests.Wait() // fetch
		w.Frame()
		d.requests.Wait() // decode
		w.Advance(time.Second)
	}
	load()
	if art.Peek().Listed[1].File == "" || art.Peek().Listed[6].File != "" {
		t.Fatalf("unexpected initial fetch at 900: %v", art.Peek().Listed)
	}

	w.Resize(2200, 260)
	load()
	card, ok := w.Find("第 6 集")
	next, found := w.Find("第 7 集")
	if !ok || !found || rs.X() != 0 || card.X+card.W > 2200 || next.X >= 2200 {
		t.Fatalf("expected episodes 6 and 7 in view without scrolling: %v %v at x=%v", card, next, rs.X())
	}
	img := w.Image()
	for _, r := range []ui.Rect{card, next} {
		if got := img.RGBAAt(int(r.X)+40, int(r.Y)+40); got != color.RGBA(want) {
			t.Errorf("still at x=%v after resize: got %v, want %v (%d fetched)", r.X, got, want, len(art.Peek().Listed))
		}
	}
	if art.Peek().Listed[12].File != "" {
		t.Error("resizing fetched the rest of the season")
	}
	if len(w.Untracked())+len(w.StaticEffects()) != 0 {
		t.Fatal(w.Untracked(), w.StaticEffects())
	}
}
