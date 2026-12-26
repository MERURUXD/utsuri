//go:build mpv && !windows

package mpv

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"utsuri/internal/domain"
	"utsuri/internal/playback"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func clip(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	srt := filepath.Join(dir, "embedded.srt")
	ass := filepath.Join(dir, "external.ass")
	path := filepath.Join(dir, "-映画 01.mkv")
	must(t, os.WriteFile(srt, []byte("1\n00:00:00,000 --> 00:00:01,800\nHello\n"), 0600))
	must(t, os.WriteFile(ass, []byte(`[Script Info]
ScriptType: v4.00+
PlayResX: 320
PlayResY: 240
[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:01.50,Default,,0,0,0,,Hello
`), 0600))
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		ffmpeg = "/opt/homebrew/bin/ffmpeg"
	}
	out, err := exec.CommandContext(t.Context(), ffmpeg, "-nostdin", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=160x90:rate=25:duration=2",
		"-f", "lavfi", "-i", "sine=duration=2",
		"-f", "lavfi", "-i", "sine=frequency=880:duration=2",
		"-i", srt, "-map", "0:v", "-map", "1:a", "-map", "2:a", "-map", "3:s",
		"-c:v", "mpeg4", "-g", "5", "-c:a", "pcm_s16le", "-c:s", "srt",
		"-metadata:s:a:1", "language=jpn", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %s: %v", out, err)
	}
	return path, ass
}

func newEngine(t *testing.T) *Backend {
	t.Helper()
	b, err := Open(Options{Video: VideoNull, Audio: AudioNull})
	must(t, err)
	t.Cleanup(func() { must(t, b.Close()) })
	return b
}

func wait(t *testing.T, b *Backend, g playback.Generation, k playback.EventKind) playback.Event {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case e, ok := <-b.Events():
			if !ok || e.Kind == playback.EventShutdown {
				t.Fatalf("unexpected shutdown: %+v", e)
			}
			if e.Generation != g {
				continue
			}
			if e.Kind == k {
				return e
			}
			if e.Kind == playback.EventEnded {
				t.Fatalf("early end: %+v", e)
			}
		case <-timer.C:
			t.Fatalf("missing event %d for %d", k, g)
		}
	}
}

func TestBinding(t *testing.T) {
	if unsafe.Sizeof(event{}) != 24 || unsafe.Sizeof(property{}) != 24 || unsafe.Sizeof(node{}) != 16 || unsafe.Sizeof(endFile{}) != 32 {
		t.Fatal("incorrect ABI")
	}
	info, err := Probe("")
	must(t, err)
	if info.APIVersion>>16 != 2 || info.Version == "" || info.Path == "" {
		t.Fatal(info)
	}
	for _, path := range []string{filepath.Join(t.TempDir(), "missing"), os.Args[0]} {
		_, err := Probe(path)
		if domain.CodeOf(err) != domain.CodeBackendUnavailable || !strings.Contains(err.Error(), path) {
			t.Fatal(err)
		}
	}
}

func TestPlayback(t *testing.T) {
	path, ass := clip(t)
	t.Chdir(filepath.Dir(path))
	b := newEngine(t)
	c := t.Context()
	must(t, b.Open(c, playback.OpenRequest{Path: filepath.Base(path), Generation: 1, Start: time.Second, Paused: true}))
	e := wait(t, b, 1, playback.EventLoaded)
	if e.Duration != 2*time.Second {
		t.Fatal(e)
	}
	pos := wait(t, b, 1, playback.EventPosition).Position
	if pos < 950*time.Millisecond || pos > 1050*time.Millisecond {
		t.Fatal(pos)
	}
	must(t, b.SetVolume(c, 37))
	must(t, b.SetMuted(c, true))
	must(t, b.SetSpeed(c, 1.5))
	must(t, b.SetSubtitleDelay(c, -time.Second))
	must(t, b.with(c, func() error {
		if b.str("pause") != "yes" || b.number("volume") != 37 || b.str("mute") != "yes" || b.number("speed") != 1.5 || b.number("sub-delay") != -1 {
			t.Error("incorrect settings")
		}
		return nil
	}))
	st, err := b.Stats(c)
	must(t, err)
	if st.Width != 160 || st.Height != 90 || st.FPS != 25 || st.VideoCodec == "" || st.AudioCodec == "" {
		t.Fatal(st)
	}
	ts, err := b.Tracks(c)
	must(t, err)
	if len(ts) != 4 || ts[1].Kind != playback.TrackAudio || ts[2].Kind != playback.TrackAudio || ts[3].Kind != playback.TrackSubtitle {
		t.Fatal(ts)
	}
	must(t, b.SelectTrack(c, playback.TrackAudio, ts[2].ID))
	must(t, b.SelectTrack(c, playback.TrackSubtitle, ""))
	must(t, b.AddSubtitle(c, ass, "External", "eng", true))
	after, err := b.Tracks(c)
	must(t, err)
	if !after[2].Selected || !slices.ContainsFunc(after, func(tr playback.Track) bool {
		return tr.Kind == playback.TrackSubtitle && tr.Selected && tr.External && tr.Title == "External"
	}) {
		t.Fatal(after)
	}
	for i := range 100 {
		target := time.Duration(1+i%19) * 100 * time.Millisecond
		must(t, b.Seek(c, target, playback.SeekExact))
		seek := wait(t, b, 1, playback.EventSeeked)
		if d := seek.Position - target; d > 60*time.Millisecond || d < -60*time.Millisecond {
			t.Fatalf("seek %d want %v got %v", i, target, seek.Position)
		}
	}
	must(t, b.SetPaused(c, false))
	if e := wait(t, b, 1, playback.EventEnded); e.Outcome != playback.OutcomeEOF {
		t.Fatal(e)
	}
	must(t, b.Open(c, playback.OpenRequest{Generation: 2, Path: path}))
	wait(t, b, 2, playback.EventLoaded)
	if err = b.SelectTrack(c, playback.TrackAudio, ts[2].ID); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatal(err)
	}
	if e := wait(t, b, 2, playback.EventPosition); e.Position >= time.Second {
		t.Fatal(e)
	}
	must(t, b.Stop(c))
	if e := wait(t, b, 2, playback.EventEnded); e.Outcome != playback.OutcomeStopped {
		t.Fatal(e)
	}
}

func TestBadFile(t *testing.T) {
	b := newEngine(t)
	path := filepath.Join(t.TempDir(), "corrupt.mkv")
	must(t, os.WriteFile(path, []byte("invalid media file"), 0600))
	for i, p := range []string{path, "https://invalid.example/movie.mkv"} {
		g := playback.Generation(i + 1)
		must(t, b.Open(t.Context(), playback.OpenRequest{Generation: g, Path: p}))
		e := wait(t, b, g, playback.EventEnded)
		if e.Outcome != playback.OutcomeError || domain.CodeOf(e.Err) != domain.CodeOpenFailed {
			t.Fatal(e)
		}
	}
}

func TestRapid(t *testing.T) {
	path, _ := clip(t)
	for range 50 {
		b := newEngine(t)
		must(t, b.Open(t.Context(), playback.OpenRequest{Generation: 1, Path: path}))
		var wg sync.WaitGroup
		wg.Go(func() { b.Close() })
		must(t, b.Close())
		wg.Wait()
		if err := b.Stop(t.Context()); domain.CodeOf(err) != domain.CodeClosed {
			t.Fatal(err)
		}
		for range b.Events() {
		}
	}
	b := newEngine(t)
	for i := 1; i <= 30; i++ {
		must(t, b.Open(t.Context(), playback.OpenRequest{Generation: playback.Generation(i), Path: path, Paused: true}))
	}
	wait(t, b, 30, playback.EventLoaded)
	must(t, b.SetPaused(t.Context(), false))
	if e := wait(t, b, 30, playback.EventEnded); e.Outcome != playback.OutcomeEOF {
		t.Fatal(e)
	}
}

func TestAutoAdvance(t *testing.T) {
	path, _ := clip(t)
	p := playback.New(newEngine(t), playback.Options{AutoAdvance: true})
	defer p.Close()
	ch, cancel := p.Subscribe()
	defer cancel()
	must(t, p.SetSpeed(context.Background(), 3))
	must(t, p.Load(t.Context(), []playback.Item{{Path: path}, {Path: path}}, 0))
	timeout := time.After(8 * time.Second)
	for i := 0; i < 2; {
		select {
		case u := <-ch:
			if u.Kind != playback.UpdateItemEnded {
				continue
			}
			if u.Snapshot.State != playback.StateEnded || u.Snapshot.Index != i || u.Snapshot.Position != 2*time.Second || u.Outcome != playback.OutcomeEOF {
				t.Fatal(u)
			}
			i++
		case <-timeout:
			t.Fatal(p.Snapshot())
		}
	}
}

func TestUnreadEventsAndClose(t *testing.T) {
	path, _ := clip(t)
	b := newEngine(t)
	c := t.Context()
	must(t, b.Open(c, playback.OpenRequest{Generation: 1, Path: path, Paused: true}))
	wait(t, b, 1, playback.EventLoaded)
	for i := range 180 {
		must(t, b.SetPaused(c, i%2 == 0))
	}
	canceled, cancel := context.WithCancel(c)
	cancel()
	if _, err := b.Stats(canceled); domain.CodeOf(err) != domain.CodeCanceled {
		t.Fatal(err)
	}
	must(t, b.Close())
	if _, err := b.Tracks(c); domain.CodeOf(err) != domain.CodeClosed {
		t.Fatal(err)
	}
}

func TestOpeningCommands(t *testing.T) {
	path, _ := clip(t)
	b := newEngine(t)
	p := playback.New(b, playback.Options{})
	defer p.Close()
	ch, off := p.Subscribe()
	defer off()
	c := t.Context()
	must(t, p.Load(c, []playback.Item{{Path: path, Start: time.Second}}, 0))
	must(t, p.Pause(c))
	must(t, p.SeekTo(c, 400*time.Millisecond, playback.SeekExact))
	timeout := time.After(4 * time.Second)
	for {
		select {
		case u := <-ch:
			if u.Kind == playback.UpdateItemEnded {
				t.Fatal(u)
			}
			if u.Kind == playback.UpdateSeeked {
				if u.Snapshot.Position < 350*time.Millisecond || u.Snapshot.Position > 450*time.Millisecond {
					t.Fatal(u)
				}
				must(t, b.with(c, func() error {
					if b.str("pause") != "yes" {
						t.Error("not paused")
					}
					return nil
				}))
				return
			}
		case <-timeout:
			t.Fatal(p.Snapshot())
		}
	}
}

func TestFileLocalChoices(t *testing.T) {
	path, _ := clip(t)
	b := newEngine(t)
	c := t.Context()
	state := func() (v [3]string) {
		must(t, b.with(c, func() error { v = [3]string{b.str("aid"), b.str("sid"), b.str("sub-delay")}; return nil }))
		return v
	}
	must(t, b.Open(c, playback.OpenRequest{Generation: 1, Path: path, Paused: true}))
	wait(t, b, 1, playback.EventLoaded)
	initial := state()
	tracks, err := b.Tracks(c)
	must(t, err)
	must(t, b.SetSubtitleDelay(c, 2*time.Second))
	must(t, b.SelectTrack(c, playback.TrackAudio, tracks[2].ID))
	subtitle := playback.TrackID("")
	if initial[1] == "no" {
		subtitle = tracks[3].ID
	}
	must(t, b.SelectTrack(c, playback.TrackSubtitle, subtitle))
	changed := state()
	for i := range initial {
		if initial[i] == changed[i] {
			t.Fatal("nothing to leak", initial, changed)
		}
	}
	must(t, b.Open(c, playback.OpenRequest{Generation: 2, Path: path, Paused: true}))
	wait(t, b, 2, playback.EventLoaded)
	if got := state(); got != initial {
		t.Fatalf("choices leaked into the next file: %v, want %v", got, initial)
	}
}

func TestNativeSeekAndQuit(t *testing.T) {
	path, _ := clip(t)
	b := newEngine(t)
	c := t.Context()
	must(t, b.Open(c, playback.OpenRequest{Generation: 1, Path: path, Paused: true}))
	wait(t, b, 1, playback.EventLoaded)
	wait(t, b, 1, playback.EventPosition)
	native := func(args ...string) {
		must(t, b.with(c, func() error { _, err := b.command(args...); return err }))
	}
	native("seek", "1", "absolute+exact")
	wait(t, b, 1, playback.EventJumped)
	// A request right behind an internal seek must report its own landing.
	for i := range 40 {
		native("seek", "0.2", "absolute+exact")
		target := time.Duration(10+i%8) * 100 * time.Millisecond
		must(t, b.Seek(c, target, playback.SeekExact))
		if e := wait(t, b, 1, playback.EventSeeked); e.Position < target-60*time.Millisecond || e.Position > target+60*time.Millisecond {
			t.Fatalf("seek %d to %v completed at %v", i, target, e.Position)
		}
	}
	native("quit")
	if e := wait(t, b, 1, playback.EventEnded); e.Outcome != playback.OutcomeStopped {
		t.Fatal(e)
	}
}

func TestUnseekable(t *testing.T) {
	path, _ := clip(t)
	data, err := os.ReadFile(path)
	must(t, err)
	// A raw pipe stays in blocking mode, which mpv expects of its descriptors.
	var fds [2]int
	must(t, syscall.Pipe(fds[:]))
	defer syscall.Close(fds[0])
	w := os.NewFile(uintptr(fds[1]), "pipe")
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { _, _ = w.Write(data); w.Close() })
	pipe := fmt.Sprintf("/dev/fd/%d", fds[0])
	p := playback.New(newEngine(t), playback.Options{})
	defer p.Close()
	ch, off := p.Subscribe()
	defer off()
	must(t, p.Load(t.Context(), []playback.Item{{Path: pipe}}, 0))
	timeout := time.After(6 * time.Second)
	asked, refused := false, false
	for {
		select {
		case u := <-ch:
			switch u.Kind {
			case playback.UpdatePosition:
				if !asked {
					asked = true
					must(t, p.SeekTo(t.Context(), time.Second, playback.SeekExact))
				}
			case playback.UpdateSeeked:
				refused = domain.CodeOf(u.Snapshot.Err) == domain.CodeUnsupported
			case playback.UpdateItemEnded:
				if !refused || u.Outcome != playback.OutcomeEOF {
					t.Fatal(asked, refused, u)
				}
				return
			}
		case <-timeout:
			t.Fatal(asked, refused, p.Snapshot())
		}
	}
}
