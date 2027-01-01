package desktop

import (
	"bytes"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/playback"
	"utsuri/internal/settings"
	"utsuri/internal/watch"
)

type mediaHost struct {
	holds, releases  int
	listens, removes int
	clears, sets     int
	command          func(mygo.MediaCommand, time.Duration)
	info             mygo.NowPlayingInfo
}

func listen(r *rig) *mediaHost {
	h := &mediaHost{}
	r.desk.KeepAwake = func() func() {
		if h.holds != h.releases {
			r.Error("two display holds")
		}
		h.holds++
		n := h.holds
		return func() {
			h.releases++
			if n != h.releases {
				r.Errorf("released hold %d out of order", n)
			}
		}
	}
	r.desk.NowPlaying = func(v mygo.NowPlayingInfo) { h.info = v; h.sets++ }
	r.desk.ClearPlaying = func() { h.info = mygo.NowPlayingInfo{}; h.clears++ }
	r.desk.OnMediaCommand = func(fn func(mygo.MediaCommand, time.Duration)) func() {
		if h.command != nil {
			r.Error("two media listeners")
		}
		h.listens++
		h.command = fn
		return func() { h.command = nil; h.removes++ }
	}
	return h
}

func (h *mediaHost) check(t *testing.T, holds, releases, listens, closed int) {
	t.Helper()
	if h.holds != holds || h.releases != releases || h.listens != listens || h.removes != closed || h.clears != closed || (h.command == nil) != (listens == closed) {
		t.Fatalf("holds %d/%d, listeners %d/%d, clears %d", h.holds, h.releases, h.listens, h.removes, h.clears)
	}
}

func startMedia(r *rig, h *mediaHost) (*player, *playback.Mock) {
	r.Helper()
	r.see("开始播放")
	r.press("开始播放")
	r.until("playing the first episode", func() bool { return h.info.State == mygo.PlaybackPlaying && h.info.Artist == "第 1 集" })
	return r.desk.player.Peek(), <-r.mocks
}

func TestMediaExit(t *testing.T) {
	for _, path := range []string{"back", "restart", "end", "error", "engine closed", "window", "quit", "quit during back"} {
		t.Run(path, func(t *testing.T) {
			r := newRig(t, "海雾与口琴")
			h := listen(r)
			p, m := startMedia(r, h)
			h.check(t, 1, 0, 1, 0)
			switch path {
			case "back", "quit during back":
				p.c.Post(p.back)
				r.Advance(0)
				h.check(t, 1, 1, 1, 1)
				if path == "back" {
					r.rest()
					r.until("engine closed", func() bool { return m.State().Closed })
				}
			case "restart":
				p.c.Post(func() { p.restart(app.PlayRequest{Path: filepath.Join(r.dir, "待确认.mkv")}) })
				r.until("playing a pending file", func() bool { return h.info.Title == "待确认.mkv" && h.info.State == mygo.PlaybackPlaying })
				if h.info.Artist != "" || h.info.Commands&(mygo.MediaNext|mygo.MediaPrevious) != 0 {
					t.Fatalf("stale episode: %+v", h.info)
				}
				h.check(t, 2, 1, 2, 1)
			case "end", "error":
				event := playback.Event{Generation: p.snap.Peek().Generation, Kind: playback.EventEnded, Outcome: playback.OutcomeEOF}
				if path == "error" {
					event.Kind = playback.EventShutdown
				}
				if err := m.Emit(t.Context(), event); err != nil {
					t.Fatal(err)
				}
				r.until("stopped", func() bool { return h.info.State == mygo.PlaybackStopped })
				h.check(t, 1, 1, 1, 0)
			case "engine closed":
				if err := p.open.Peek().Player.Close(); err != nil {
					t.Fatal(err)
				}
				r.until("media cleared", func() bool { return h.clears == 1 })
			case "window":
				r.Tester.Close()
				h.check(t, 1, 1, 1, 1)
			case "quit":
				done := make(chan struct{})
				go func() { r.desk.Close(); close(done) }()
				<-done
				r.Advance(0)
				h.check(t, 1, 1, 1, 1)
			}
			r.Tester.Close()
			r.desk.Close()
			if !m.State().Closed {
				t.Fatal("engine still open")
			}
			n := 1
			if path == "restart" {
				n = 2
			}
			h.check(t, n, n, n, n)
		})
	}
}

func TestMediaCommands(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	h := listen(r)
	p, m := startMedia(r, h)
	base := mygo.MediaPlay | mygo.MediaPause | mygo.MediaSeek
	if h.info.Title != "海雾与口琴" || h.info.Duration != m.Duration || h.info.Rate != 1 || h.info.Commands != base|mygo.MediaNext {
		t.Fatalf("first episode: %+v", h.info)
	}
	sets := h.sets
	if err := m.Emit(t.Context(), playback.Event{Generation: p.snap.Peek().Generation, Kind: playback.EventPosition, Position: time.Minute}); err != nil {
		t.Fatal(err)
	}
	r.until("position", func() bool { return p.snap.Peek().Position == time.Minute })
	if h.sets != sets {
		t.Fatal("published a position tick")
	}
	p.c.Post(func() {
		h.command(mygo.MediaPause, 0)
		h.command(mygo.MediaPause, 0)
		h.command(mygo.MediaSeek, 2*time.Minute)
	})
	r.until("seek while paused", func() bool { return h.info.Position == 2*time.Minute })
	if h.info.State != mygo.PlaybackPaused || !m.State().Paused || h.sets != sets+2 {
		t.Fatalf("pause twice and seek: %+v, %d updates", h.info, h.sets-sets)
	}
	h.check(t, 1, 1, 1, 0)
	p.c.Post(func() {
		h.command(mygo.MediaPause, 0)
		h.command(mygo.MediaPlay, 0)
		h.command(mygo.MediaPlay, 0)
		p.speed(1.5)
	})
	r.until("playing faster", func() bool { return h.info.Rate == 1.5 })
	if h.info.State != mygo.PlaybackPlaying || h.sets != sets+4 {
		t.Fatalf("play twice and change speed: %+v, %d updates", h.info, h.sets-sets)
	}
	h.check(t, 2, 1, 1, 0)
	for _, step := range []struct {
		cmd   mygo.MediaCommand
		name  string
		other mygo.MediaCommand
	}{
		{mygo.MediaNext, "第 2 集", mygo.MediaNext | mygo.MediaPrevious},
		{mygo.MediaNext, "第 3 集", mygo.MediaPrevious},
		{mygo.MediaPrevious, "第 2 集", mygo.MediaNext | mygo.MediaPrevious},
	} {
		p.c.Post(func() { h.command(step.cmd, 0) })
		r.until(step.name, func() bool { return h.info.Artist == step.name && h.info.State == mygo.PlaybackPlaying })
		if h.info.Commands != base|step.other || h.info.Position != 0 {
			t.Fatalf("after change: %+v", h.info)
		}
	}
	h.check(t, 5, 4, 1, 0)
}

func TestMediaArtwork(t *testing.T) {
	r := newRig(t, "Alpha")
	r.see("Alpha")
	img := painted(color.White)
	var data bytes.Buffer
	path := filepath.Join(r.dir, "media", "Alpha (2024)", "cover.png")
	write := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(gif.Encode(&data, img, nil))
	if artwork(t.Context(), path) != nil {
		t.Fatal("GIF with a PNG extension accepted")
	}
	data.Reset()
	write(jpeg.Encode(&data, img, nil))
	if !bytes.Equal(artwork(t.Context(), path), data.Bytes()) {
		t.Fatal("JPEG missing")
	}
	if err := os.Truncate(path, 10<<20+1); err != nil {
		t.Fatal(err)
	}
	if artwork(t.Context(), path) != nil {
		t.Fatal("oversized cover accepted")
	}
	data.Reset()
	write(png.Encode(&data, img))
	r.until("a cover", func() bool {
		r.desk.Rescan()
		return r.desk.shelf.Peek().cards[0].Series.CoverPath != ""
	})
	h := listen(r)
	p, _ := startMedia(r, h)
	r.until("PNG artwork", func() bool { return bytes.Equal(h.info.Artwork, data.Bytes()) })
	p.c.Post(func() { p.restart(app.PlayRequest{Path: filepath.Join(r.dir, "片段.mkv")}) })
	r.until("pending file", func() bool { return h.info.Title == "片段.mkv" })
	if h.info.Artwork != nil {
		t.Fatal("pending file inherited a cover")
	}
}

func TestMediaUpscale(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("开始播放")
	w := ui.NewTester(r.desk.SettingsView, 560, 620)
	defer w.Close()
	for _, label := range []string{"播放", "默认超分"} {
		if err := w.Click(label); err != nil {
			t.Fatal(err)
		}
		w.Advance(time.Second)
	}
	if err := w.ChooseMenuItem("标准"); err != nil {
		t.Fatal(err)
	}
	if got := r.prefs.Get().Upscale; got != "standard" {
		t.Fatalf("saved default %q", got)
	}

	// The rig's usual engine has no shaders. Set the capability before OpenPlayer.
	r.desk.requests.Wait()
	r.desk.App = app.New(app.Deps{
		Catalog: r.app.Catalog, Store: r.app.Catalog.(watch.Store), Logger: r.desk.Logger,
		Engine: func() (playback.Backend, error) {
			m := playback.NewMock()
			m.Shaders = true
			r.mocks <- m
			return m, nil
		},
	})
	r.Resize(900, 600)
	h := listen(r)
	p, m := startMedia(r, h)
	r.until("default tier", func() bool { return m.State().Upscale == playback.UpscaleStandard })
	r.Advance(time.Second)
	r.openPopup("超分")
	if row := r.popupItem("标准"); !row.Checked {
		t.Fatal("default not selected", row)
	}
	r.choosePopup("修复线条")
	r.until("new tier", func() bool { return m.State().Upscale == playback.UpscaleRestore })
	p.c.Post(func() { p.speed(0.75) })
	r.until("long speed", func() bool { return h.info.Rate == 0.75 })
	r.Advance(500 * time.Millisecond)
	_, danmaku := r.AccessNamed("弹幕")
	prev := float32(16)
	for _, name := range []string{"静音", "音量", "倍速", "上一集", "后退", "播放或暂停", "前进", "下一集", "超分", "字幕和音轨", "选集", "全屏"} {
		v, ok := r.AccessNamed(name)
		b := v.Bounds
		if !ok || b.W == 0 || b.X < prev || b.X+b.W > 900-16 {
			t.Errorf("control %s at %+v after %v", name, b, prev)
		}
		prev = b.X + b.W
		if name == "下一集" && !danmaku {
			prev += 48 // room for 弹幕 and its gap
		}
	}
	p.c.Post(func() {
		v := p.snap.Peek()
		v.UpscaleActive = playback.UpscaleLight
		p.apply(playback.Update{Kind: playback.UpdateSettings, Snapshot: v})
	})
	r.Frame()
	r.openPopup("超分")
	if item := r.popupItem("修复线条"); !item.Checked || item.Subtitle != "超分已降至省电" {
		t.Fatal("missing reduced tier", item)
	}
	r.closePopup()
	p.c.Post(func() { p.restart(app.PlayRequest{Path: filepath.Join(r.dir, "片段.mkv")}) })
	r.until("second engine", func() bool { return h.info.Title == "片段.mkv" })
	next := <-r.mocks
	r.until("kept the chosen tier", func() bool { return next.State().Upscale == playback.UpscaleRestore })
	if got := r.prefs.Get().Upscale; got != "standard" {
		t.Fatalf("playback saved %q", got)
	}
}

func TestMediaWithoutShaders(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.desk.c.Post(func() { r.desk.set(func(v *settings.Settings) { v.Upscale = "standard" }) })
	p, m := startMedia(r, listen(r))
	r.Advance(time.Second)
	if v, ok := r.AccessNamed("超分"); !ok || !v.Disabled || p.err.Peek() != nil || m.State().Upscale != "" {
		t.Fatalf("unsupported upscale: %+v, %v, %q", v, p.err.Peek(), m.State().Upscale)
	}
}
