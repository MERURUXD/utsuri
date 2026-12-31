package desktop

import (
	"context"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
)

func checkHeroBindings(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("component writes: %q", writes)
	}
	if reads := tt.DisposedMemos(); len(reads) > 0 {
		t.Errorf("disposed memos: %q", reads)
	}
	if reads, effects := tt.Untracked(), tt.StaticEffects(); len(reads)+len(effects) > 0 {
		t.Errorf("untracked reads %q, static effects %q", reads, effects)
	}
}

func TestHeroCachedCoverOnPlayerReturn(t *testing.T) {
	r := newRig(t, "纸船")
	r.see("开始播放")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	file := writeSolidPNG(t, r.dir, "cover.png", 64, 96, color.NRGBA{34, 80, 209, 255})
	m := domain.Metadata{SeriesID: id, Origin: domain.OriginManual, Subject: domain.Subject{ID: 723, Title: "纸船"}}
	if ok, err := r.app.SaveMetadata(t.Context(), m, file, nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
	r.reload()
	r.until("home cover colors", func() bool {
		look, ok := r.desk.artCache.covers[file]
		return ok && r.desk.sceneLook(id).cover.Peek() == look
	})
	for range 2 {
		r.press("开始播放")
		player := nextMock(r)
		r.until("player covering home", r.desk.under.Peek)
		r.press("返回")
		r.until("back on home", func() bool { return player.State().Closed && r.shows("开始播放") })
		r.rest()
		if r.desk.sceneLook(id).cover.Peek() != r.desk.artCache.covers[file] {
			t.Fatal("lost the cached cover colors on return")
		}
	}
	checkHeroBindings(t, r.Tester)
}

func TestHeroPaintOnDetailExit(t *testing.T) {
	r := newRig(t, "纸船")
	r.see("开始播放")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	r.press("追番")
	r.rest()
	r.desk.openSeries(id, "")
	r.see("播放第 1 集")
	r.rest()
	r.press("返回")
	r.Resize(1180, 760)
	r.rest()
	checkHeroBindings(t, r.Tester)
}

func TestHeroIgnoresObsoleteArtwork(t *testing.T) {
	dir := t.TempDir()
	file := writeSolidPNG(t, dir, "wide.png", 160, 90, color.NRGBA{150, 195, 220, 255})
	logo := writeSolidPNG(t, dir, "logo.png", 64, 32, color.NRGBA{245, 245, 245, 255})
	for _, stop := range []string{"replace", "unmount", "close"} {
		t.Run(stop, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			d := &desk{
				ctx: ctx, front: newFront(), artCache: newArtAnalysisCache(),
				pictures: map[domain.SeriesID]*ui.Signal[*domain.Artwork]{},
			}
			const id = 1
			pictures, look := d.picturesOf(id), d.sceneLook(id)
			d.artCache.backdrops[file] = analyzeBackdropFile(file, toneOf(id))
			d.artCache.covers[file] = analyzeCoverFile(file, toneOf(id))
			show := ui.NewSignal(false)
			tt := ui.NewTester(func() {
				d.c = ui.Current()
				ui.Show(show.Get, func() { d.followLook(lead{key: leadKey{series: id}, cover: file}) })
			}, 320, 180)
			defer tt.Close()

			// Hold the queued results until the artwork changes or its owner goes.
			art := &domain.Artwork{Backdrop: file, Logos: []string{logo}}
			show.Set(true)
			pictures.Set(art)
			d.requests.Wait()
			switch stop {
			case "replace":
				pictures.Set(&domain.Artwork{Logos: []string{logo}})
			case "unmount":
				show.Set(false)
			case "close":
				cancel()
			}
			tt.Frame()
			if look.logo.Peek() != nil {
				t.Error("obsolete logo reached the hero")
			}
			if stop == "replace" {
				if look.cover.Peek() != d.artCache.covers[file] {
					t.Error("lost the current cover")
				}
				pictures.Set(art)
				d.requests.Wait()
				tt.Frame()
				if got := look.logo.Peek(); got == nil || got.file != logo {
					t.Error("the current logo did not return")
				}
			} else if look.cover.Peek() != defaultCoverLook(toneOf(id)) {
				t.Error("cover colors changed after exit")
			}
			checkHeroBindings(t, tt)
		})
	}
}
