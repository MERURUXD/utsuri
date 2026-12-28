package desktop

import (
	"bytes"
	"context"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/playback"
)

// The window owns the system controls. Its cleanup runs even when a post
// from Desk.Close can no longer reach it.
type media struct {
	release func()
	off     func()
	showing bool
	cover   []byte
}

func (p *player) stopMedia() {
	m := p.media
	p.media = media{}
	if m.release != nil {
		m.release()
	}
	if m.off != nil {
		m.off()
	}
	if m.showing && p.ClearPlaying != nil {
		p.ClearPlaying()
	}
}

func (p *player) updateMedia(u playback.Update, prev playback.Snapshot) {
	v := u.Snapshot
	m := &p.media
	if v.State == playback.StatePlaying {
		if m.release == nil && p.KeepAwake != nil {
			m.release = p.KeepAwake()
		}
	} else if m.release != nil {
		m.release()
		m.release = nil
	}
	if v.Generation != prev.Generation {
		m.cover = nil
	}
	if v.UpscaleActive != prev.UpscaleActive {
		if text := lowered(v); text != "" {
			p.say(text)
		}
	}
	// The system advances the position at the published rate.
	if v.Generation != prev.Generation || v.State != prev.State || v.Speed != prev.Speed || v.Duration != prev.Duration || u.Kind == playback.UpdateSeeked {
		p.showMedia()
	}
}

func (p *player) showMedia() {
	v := p.snap.Peek()
	if !p.media.showing {
		p.media.showing = true
		if p.OnMediaCommand != nil {
			p.media.off = p.OnMediaCommand(p.mediaCommand)
		}
	}
	if p.NowPlaying == nil {
		return
	}
	// The names of the last item stay up until those of this one are known.
	if b := p.bill.Peek(); b == nil || b.key != v.Item.Path {
		return
	}
	title, episode := p.names()
	info := mygo.NowPlayingInfo{
		Title: title, Artist: episode, Artwork: p.media.cover,
		Duration: v.Duration, Position: v.Position, Rate: v.Speed,
		State: mygo.PlaybackStopped, Commands: mygo.MediaPlay | mygo.MediaPause | mygo.MediaSeek,
	}
	switch v.State {
	case playback.StatePlaying:
		info.State = mygo.PlaybackPlaying
	case playback.StatePaused:
		info.State = mygo.PlaybackPaused
	}
	if p.follows() {
		info.Commands |= mygo.MediaNext
	}
	if v.Index > 0 {
		info.Commands |= mygo.MediaPrevious
	}
	p.NowPlaying(info)
}

func (p *player) publishMedia(b *billing) {
	if !p.media.showing || p.NowPlaying == nil {
		return
	}
	p.showMedia()
	if b.series == nil {
		return
	}
	if path := b.series.CoverPath; path != "" {
		p.run(func(ctx context.Context) func() {
			data := artwork(ctx, path)
			return func() {
				if data != nil && p.media.showing && p.bill.Peek() == b {
					p.media.cover = data
					p.showMedia()
				}
			}
		})
	}
}

func artwork(ctx context.Context, path string) []byte {
	const limit = 10 << 20
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit || ctx.Err() != nil {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return nil
	}
	if _, format, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || format != "png" && format != "jpeg" {
		return nil
	}
	return data
}

func (p *player) mediaCommand(cmd mygo.MediaCommand, position time.Duration) {
	if !p.media.showing || p.ctx.Err() != nil {
		return
	}
	switch cmd {
	case mygo.MediaPlay, mygo.MediaPause:
		// Check in queue order, even for two commands in the same frame.
		p.do(func(ctx context.Context, pb *app.Playback) error {
			state := pb.Snapshot().State
			if cmd == mygo.MediaPlay && state == playback.StatePaused {
				return pb.Play(ctx)
			}
			if cmd == mygo.MediaPause && state == playback.StatePlaying {
				return pb.Pause(ctx)
			}
			return nil
		})
		p.wake()
	case mygo.MediaNext:
		p.advance()
	case mygo.MediaPrevious:
		if p.snap.Peek().Index > 0 {
			p.previous()
		}
	case mygo.MediaSeek:
		p.seek(position)
	}
}

func tiers() []string { return []string{"off", "light", "standard", "restore"} }

func tierName(v string) string {
	switch playback.Upscale(v) {
	case playback.UpscaleLight:
		return "省电"
	case playback.UpscaleStandard:
		return "标准"
	case playback.UpscaleRestore:
		return "修复线条"
	default:
		return "关闭"
	}
}

func lowered(v playback.Snapshot) string {
	if v.Upscale == v.UpscaleActive || !v.UpscaleActive.Valid() {
		return ""
	}
	if v.UpscaleActive == playback.UpscaleOff {
		return "超分已自动关闭"
	}
	return "超分已降至" + tierName(string(v.UpscaleActive))
}

func (p *player) upscaleMenu() {
	b := iconButtonText("超分", func() string {
		if v := p.snap.Get().Upscale; v.Valid() && v != playback.UpscaleOff {
			return tierName(string(v))
		}
		return "超分"
	})
	b.Disabled(func() bool { pb := p.open.Get(); return pb == nil || !pb.Capabilities().Shaders })
	p.menu(b, 166, func(shut func()) {
		for _, name := range tiers() {
			v := playback.Upscale(name)
			option(tierName(name), func() bool { return p.snap.Get().Upscale == v }, func() {
				p.playTier = v
				p.do(func(ctx context.Context, pb *app.Playback) error { return pb.SetUpscale(ctx, v) })
				shut()
			}, nil)
		}
		ui.Show(func() bool { return lowered(p.snap.Get()) != "" }, func() {
			ui.Text(func() string { return lowered(p.snap.Get()) }).Style(s.FontSize(12), s.TextColor(muted), s.Padding(6, 10))
		})
	})
}
