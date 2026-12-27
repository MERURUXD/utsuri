package playback

import (
	"context"
	"time"

	"utsuri/internal/domain"
)

// Upscale is an enhancement tier. Tiers name an intent; the engine decides how
// to reach it, and does nothing where the picture is not enlarged.
type Upscale string

const (
	UpscaleOff      Upscale = "off"
	UpscaleLight    Upscale = "light"    // cheapest
	UpscaleStandard Upscale = "standard" // closest to the source
	UpscaleRestore  Upscale = "restore"  // also sharpens blurred lines, for old or poor sources
)

// lower is the next cheaper tier.
var lower = map[Upscale]Upscale{UpscaleRestore: UpscaleStandard, UpscaleStandard: UpscaleLight, UpscaleLight: UpscaleOff}

func (u Upscale) Valid() bool { return u == UpscaleOff || lower[u] != "" }

const (
	sampleEvery = time.Second
	// One bad second can be a shader compiling or another app starting.
	badSamples = 3
	badRatio   = 0.1
	// Faster playback drops frames on an ordinary display whatever the tier.
	maxJudgedFPS = 61
)

// load watches dropped frames while a tier is active.
type load struct {
	timer   *time.Timer
	pending bool // a sample waits for the engine
	epoch   int  // samples of an older epoch are void
	drops   int64
	since   time.Time // zero without a baseline
	bad     int
}

// reset forgets the measurements, because a seek, a pause or a new tier drops
// frames of its own.
func (l *load) reset() {
	l.epoch++
	l.since = time.Time{}
	l.bad = 0
}

func (l *load) stop() {
	l.reset()
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
}

// observe reports whether the tier has proved too expensive.
func (l *load) observe(v Stats, speed float64, now time.Time) bool {
	since, before := l.since, l.drops
	l.since, l.drops = now, v.DroppedFrames
	rate := v.FPS * speed
	if since.IsZero() || v.DroppedFrames < before || rate <= 0 || rate > maxJudgedFPS {
		l.bad = 0
		return false
	}
	if float64(v.DroppedFrames-before) < badRatio*rate*now.Sub(since).Seconds() {
		l.bad = 0
		return false
	}
	l.bad++
	return l.bad >= badSamples
}

// SetUpscale selects a tier for this and later items. When the computer cannot
// keep up, Snapshot.UpscaleActive falls to a cheaper tier and stays there until
// the next call.
func (p *Player) SetUpscale(ctx context.Context, v Upscale) error {
	return p.call(ctx, func(s *session) error {
		if !v.Valid() {
			return badArg()
		}
		if v != UpscaleOff && !p.caps.Shaders {
			return domain.E(domain.CodeUnsupported, "upscale", nil)
		}
		s.Upscale = v
		s.activate(v)
		return nil
	})
}

func (s *session) activate(v Upscale) {
	s.UpscaleActive = v
	s.emit(UpdateSettings)
	if s.active() {
		s.applyUpscale()
	}
}

func (s *session) applyUpscale() {
	v := s.UpscaleActive
	s.load.reset()
	s.enqueue(func(ctx context.Context) error { return s.backend.SetUpscale(ctx, v) }, func(err error) {
		s.UpscaleActive = UpscaleOff
		s.warn(err)
	})
	s.watchLoad()
}

// watchLoad samples only while there is a tier to give up and a picture moving.
func (s *session) watchLoad() {
	if s.UpscaleActive == UpscaleOff || s.State != StatePlaying {
		s.load.stop()
	} else if s.load.timer == nil {
		s.load.timer = time.NewTimer(sampleEvery)
	}
}

func (s *session) sample() {
	s.load.timer = nil
	s.watchLoad()
	if s.Seeking || s.Buffering {
		s.load.reset()
		return
	}
	if s.load.pending {
		return
	}
	s.load.pending = true
	epoch, speed := s.load.epoch, s.Speed
	var v Stats
	s.queue = append(s.queue, job{s.itemCtx, func(ctx context.Context) (err error) {
		v, err = s.backend.Stats(ctx)
		return
	}, func(err error) {
		s.load.pending = false
		if err == nil && epoch == s.load.epoch && s.load.observe(v, speed, time.Now()) {
			s.activate(lower[s.UpscaleActive])
		}
	}})
}
