package mpv

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"utsuri/internal/domain"
	"utsuri/internal/playback"
)

type Video int

const (
	VideoWindow Video = iota
	VideoNull
	// VideoSurface renders into buffers that the host draws. See Backend.Surface.
	VideoSurface
)

type Audio int

const (
	AudioDefault Audio = iota
	AudioNull
)

type Options struct {
	LibraryPath      string
	Video            Video
	Audio            Audio
	HardwareDecoding bool
	// SubtitleScale sizes subtitles, 1 for as their file says; 0 means 1.
	SubtitleScale float64
	// LogFunc runs on the event loop and must return promptly without calling Close.
	LogFunc func(string)
}

type Info struct {
	Path, Version string
	APIVersion    uint32
}

type entry struct {
	generation playback.Generation
	fonts      string
}

type Backend struct {
	a       *api
	h       uintptr
	info    Info
	options Options
	fontDir bool
	// gate covers native calls and entry attribution. wait_event alone runs
	// outside it, so a START_FILE cannot outrun the command's returned ID.
	gate                        chan struct{}
	entries                     map[int64]entry
	current, latest             playback.Generation
	started, requested, seeking bool
	events, in                  chan playback.Event
	closing                     chan struct{}
	upscale                     playback.Upscale // guarded by gate, like shaders
	shaders                     string
	wg                          sync.WaitGroup
	once                        sync.Once
	surface                     *Surface
	closeErr                    error
}

// Surface is nil unless the engine was opened with VideoSurface.
func (b *Backend) Surface() *Surface { return b.surface }

var _ playback.Backend = (*Backend)(nil)

// Probe initializes a headless client. An explicit path is authoritative.
func Probe(path string) (Info, error) {
	b, err := Open(Options{LibraryPath: path, Video: VideoNull, Audio: AudioNull})
	if err != nil {
		return Info{}, err
	}
	return b.info, b.Close()
}

func yes(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// Open constructs an idle engine. The caller owns Close until transferring
// ownership to playback.New.
func Open(o Options) (*Backend, error) {
	if o.Video < VideoWindow || o.Video > VideoSurface || o.Audio != AudioNull && o.Audio != AudioDefault {
		return nil, domain.E(domain.CodeInvalidArgument, "output", nil)
	}
	a, path, err := lookup(o.LibraryPath)
	if err != nil {
		return nil, err
	}
	b := &Backend{
		a:       a,
		info:    Info{Path: path, APIVersion: a.version()},
		options: o,
		upscale: playback.UpscaleOff,
		gate:    make(chan struct{}, 1),
		entries: make(map[int64]entry),
		events:  make(chan playback.Event, 64),
		in:      make(chan playback.Event),
		closing: make(chan struct{}),
	}
	if err = b.init(); err != nil {
		b.stopSurface()
		if b.h != 0 {
			a.destroy(b.h)
		}
		return nil, domain.E(domain.CodeBackendUnavailable, path, err)
	}
	b.wg.Go(b.forward)
	b.wg.Go(b.loop)
	return b, nil
}

func (b *Backend) init() error {
	if err := numericLocale(); err != nil {
		return err
	}
	a := b.a
	b.h = a.create()
	if b.h == 0 {
		return errors.New("mpv_create failed")
	}
	window := b.options.Video == VideoWindow
	opts := map[string]string{
		"config": "no", "load-scripts": "no", "ytdl": "no", "terminal": "no",
		"input-default-bindings": yes(window), "idle": "yes", "keep-open": "no", "osc": yes(window),
		"watch-later-directory": os.DevNull, "access-references": "no",
		"resume-playback": "no", "save-position-on-quit": "no", "sub-auto": "no", "audio-file-auto": "no", "hwdec": "no",
	}
	switch b.options.Video {
	case VideoNull:
		opts["vo"] = "null"
	case VideoSurface:
		opts["vo"] = "libmpv"
	}
	if b.options.Audio == AudioNull {
		opts["ao"] = "null"
	}
	if b.options.HardwareDecoding {
		opts["hwdec"] = "auto-safe"
	}
	if b.options.SubtitleScale > 0 {
		opts["sub-scale"] = decimal(b.options.SubtitleScale)
	}
	for name, value := range opts {
		if err := b.check(a.option(b.h, name, value), name); err != nil {
			return err
		}
	}
	if window && runtime.GOOS == "darwin" {
		// The default timer waits without a limit for a display refresh. None
		// arrives while the screen is locked or asleep, which froze playback and
		// Close. Builds without Vulkan lack the option, and the problem with it.
		a.option(b.h, "macos-render-timer", "system")
	}
	if err := b.check(a.initialize(b.h), "initialize"); err != nil {
		return err
	}
	b.info.Version = b.str("mpv-version")
	b.fontDir = b.str("option-info/sub-fonts-dir/type") != ""
	if b.options.Video == VideoSurface {
		if err := b.startSurface(); err != nil {
			return err
		}
	}
	if b.options.LogFunc != nil {
		if err := b.check(a.log(b.h, "warn"), "logging"); err != nil {
			return err
		}
	}
	for i, p := range []struct {
		name   string
		format int32
	}{{"time-pos", formatDouble}, {"pause", formatFlag}, {"paused-for-cache", formatFlag}, {"track-list", 0}} {
		if err := b.check(a.observe(b.h, uint64(i+1), p.name, p.format), p.name); err != nil {
			return err
		}
	}
	return nil
}

func (b *Backend) Close() error {
	b.once.Do(func() {
		close(b.closing)
		b.a.wake(b.h)
		b.wg.Wait()
		b.gate <- struct{}{}
		defer func() { <-b.gate }()
		// The render context must go before the player it draws for.
		b.stopSurface()
		// The library stays loaded: it registers Objective-C classes and starts
		// framework threads that cannot survive being unmapped.
		b.a.destroy(b.h)
		for id := range b.entries {
			b.releaseEntry(id)
		}
		if b.shaders != "" {
			b.closeErr = errors.Join(b.closeErr, os.RemoveAll(b.shaders))
		}
	})
	return b.closeErr
}

func (b *Backend) stopSurface() {
	if b.surface != nil {
		close(b.surface.stop)
		<-b.surface.done
	}
}

func (b *Backend) with(ctx context.Context, f func() error) error {
	select {
	case b.gate <- struct{}{}:
		defer func() { <-b.gate }()
	case <-ctx.Done():
		return domain.E(domain.CodeCanceled, "engine", ctx.Err())
	case <-b.closing:
		return domain.E(domain.CodeClosed, "engine", nil)
	}
	select {
	case <-b.closing:
		return domain.E(domain.CodeClosed, "engine", nil)
	case <-ctx.Done():
		return domain.E(domain.CodeCanceled, "engine", ctx.Err())
	default:
		return f()
	}
}

func (b *Backend) Events() <-chan playback.Event { return b.events }
func (b *Backend) Capabilities() playback.Capabilities {
	c := playback.Capabilities{Engine: "libmpv", EngineVersion: b.info.Version, HardwareDecoding: b.options.HardwareDecoding, ExternalSubtitles: true}
	if b.options.Video == VideoWindow {
		c.RenderSurfaceKinds = []string{"window"}
		c.Shaders = true
	}
	if b.options.Video == VideoSurface {
		c.RenderSurfaceKinds = []string{"surface"}
		c.Shaders = true
	}
	return c
}

func local(path string) (string, error) {
	if path == "" || strings.ContainsRune(path, 0) {
		return "", domain.E(domain.CodeInvalidArgument, "path", nil)
	}
	p, err := filepath.Abs(path)
	if err != nil {
		return "", domain.E(domain.CodeInvalidArgument, "path", err)
	}
	return p, nil
}

func decimal(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// indexed reports whether loadfile takes an index before its options. That
// follows the player release, not the API version; assume unknown ones are new.
func indexed(version string) bool {
	var major, minor int
	_, err := fmt.Sscanf(strings.TrimPrefix(strings.TrimPrefix(version, "mpv "), "v"), "%d.%d", &major, &minor)
	return err != nil || major > 0 || minor >= 38
}

// releaseEntry runs under the gate after the decoder has released the file.
func (b *Backend) releaseEntry(id int64) {
	if dir := b.entries[id].fonts; dir != "" {
		if err := os.RemoveAll(dir); err != nil {
			b.closeErr = errors.Join(b.closeErr, err)
		}
	}
	delete(b.entries, id)
}

func (b *Backend) Open(ctx context.Context, r playback.OpenRequest) error {
	path, err := local(r.Path)
	if err != nil {
		return err
	}
	// File I/O must not hold up event attribution for the previous entry.
	var fonts string
	if b.fontDir && ctx.Err() == nil {
		select {
		case <-b.closing:
			return domain.E(domain.CodeClosed, "engine", nil)
		default:
			fonts = stageFonts(ctx, path)
		}
	}
	defer func() {
		if fonts != "" {
			os.RemoveAll(fonts)
		}
	}()
	return b.with(ctx, func() error {
		args := []string{"loadfile", path, "replace"}
		if indexed(b.info.Version) {
			args = append(args, "-1")
		}
		// Options given here are local to the file: mpv discards later changes to
		// them when it ends, so choices made for one episode never reach the next.
		opts := "start=" + decimal(max(0, r.Start.Seconds())) + ",pause=" + yes(r.Paused) + ",vid=auto,aid=auto,sid=auto,sub-delay=0"
		if fonts != "" {
			// mpv length quoting keeps punctuation in temporary paths literal.
			opts += fmt.Sprintf(",sub-fonts-dir=%%%d%%%s", len(fonts), fonts)
		}
		args = append(args, opts)
		n, err := b.command(args...)
		if err != nil {
			return err
		}
		if n.Format != formatInt64 {
			return domain.E(domain.CodeOpenFailed, "loadfile", fmt.Errorf("expected entry id, got format %d", n.Format))
		}
		b.entries[n.Value] = entry{generation: r.Generation, fonts: fonts}
		fonts = ""
		b.latest = r.Generation
		return nil
	})
}

func (b *Backend) Stop(ctx context.Context) error {
	return b.with(ctx, func() error { _, err := b.command("stop"); return err })
}

func (b *Backend) Seek(ctx context.Context, v time.Duration, m playback.SeekMode) error {
	return b.with(ctx, func() error {
		mode := "absolute+exact"
		if m == playback.SeekKeyframe {
			mode = "absolute+keyframes"
		} else if m != playback.SeekExact {
			return domain.E(domain.CodeInvalidArgument, "seek", nil)
		}
		// mpv accepts and then silently drops a seek it cannot perform.
		if b.str("seekable") != "yes" {
			return domain.E(domain.CodeUnsupported, "seek", nil)
		}
		// Events from an earlier internal seek may still be queued. Only those
		// behind this command's reply belong to it.
		b.requested, b.seeking = false, false
		return b.commandAsync(uint64(b.current), "seek", decimal(max(0, v.Seconds())), mode)
	})
}

func (b *Backend) set(ctx context.Context, key, value string) error {
	return b.with(ctx, func() error { return b.check(b.a.set(b.h, key, value), key) })
}

func (b *Backend) Paused(ctx context.Context) (bool, error) {
	var flag int32
	err := b.with(ctx, func() error {
		return b.check(b.a.get(b.h, "pause", formatFlag, unsafe.Pointer(&flag)), "pause")
	})
	return flag != 0, err
}

func (b *Backend) SetPaused(ctx context.Context, v bool) error { return b.set(ctx, "pause", yes(v)) }
func (b *Backend) SetVolume(ctx context.Context, v float64) error {
	if !(v >= 0 && v <= 100) {
		return domain.E(domain.CodeInvalidArgument, "volume", nil)
	}
	return b.set(ctx, "volume", decimal(v))
}

func (b *Backend) SetMuted(ctx context.Context, v bool) error { return b.set(ctx, "mute", yes(v)) }
func (b *Backend) SetSpeed(ctx context.Context, v float64) error {
	if !(v > 0) || math.IsInf(v, 0) {
		return domain.E(domain.CodeInvalidArgument, "speed", nil)
	}
	return b.set(ctx, "speed", decimal(v))
}

func (b *Backend) SetSubtitleDelay(ctx context.Context, v time.Duration) error {
	return b.set(ctx, "sub-delay", decimal(v.Seconds()))
}

func (b *Backend) AddSubtitle(ctx context.Context, path, title, lang string, selected bool) error {
	return b.with(ctx, func() error {
		p, err := local(path)
		if err != nil {
			return err
		}
		flag := "auto"
		if selected {
			flag = "select"
		}
		_, err = b.command("sub-add", p, flag, title, lang)
		return err
	})
}

func trackID(gen playback.Generation, k playback.TrackKind, id string) playback.TrackID {
	return playback.TrackID(base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d/%s/%s", gen, k, id))))
}

func (b *Backend) Tracks(ctx context.Context) (tracks []playback.Track, err error) {
	err = b.with(ctx, func() error {
		n := int(b.number("track-list/count"))
		for i := 0; i < n; i++ {
			prefix := fmt.Sprintf("track-list/%d/", i)
			get := func(k string) string { return b.str(prefix + k) }
			k := playback.TrackKind(get("type"))
			if k == "sub" {
				k = playback.TrackSubtitle
			}
			tracks = append(tracks, playback.Track{
				ID:       trackID(b.current, k, get("id")),
				Kind:     k,
				Title:    get("title"),
				Language: get("lang"),
				Codec:    get("codec"),
				External: get("external") == "yes",
				Default:  get("default") == "yes",
				Selected: get("selected") == "yes",
			})
		}
		return nil
	})
	return
}

func (b *Backend) SelectTrack(ctx context.Context, k playback.TrackKind, id playback.TrackID) error {
	return b.with(ctx, func() error {
		key := map[playback.TrackKind]string{playback.TrackAudio: "aid", playback.TrackVideo: "vid", playback.TrackSubtitle: "sid"}[k]
		if key == "" {
			return domain.E(domain.CodeInvalidArgument, "track kind", nil)
		}
		value := "no"
		if id != "" {
			raw, err := base64.RawURLEncoding.DecodeString(string(id))
			parts := strings.Split(string(raw), "/")
			if err != nil || len(parts) != 3 || trackID(b.current, k, parts[2]) != id || b.current != b.latest {
				return domain.E(domain.CodeInvalidArgument, "track id", err)
			}
			if _, err = strconv.ParseUint(parts[2], 10, 63); err != nil {
				return domain.E(domain.CodeInvalidArgument, "track id", err)
			}
			value = parts[2]
		}
		return b.check(b.a.set(b.h, key, value), key)
	})
}

func seconds(v float64) time.Duration { return time.Duration(v * float64(time.Second)) }
func (b *Backend) Stats(ctx context.Context) (v playback.Stats, err error) {
	err = b.with(ctx, func() error {
		v = playback.Stats{
			Width:           int(b.number("width")),
			Height:          int(b.number("height")),
			FPS:             b.number("container-fps"),
			VideoCodec:      b.str("video-format"),
			AudioCodec:      b.str("audio-codec-name"),
			HardwareDecoder: b.str("hwdec-current"),
			DroppedFrames:   int64(b.number("frame-drop-count")),
			DecoderDrops:    int64(b.number("decoder-frame-drop-count")),
			AVSync:          seconds(b.number("avsync")),
			CacheDuration:   seconds(b.number("demuxer-cache-duration")),
		}
		return nil
	})
	return
}
