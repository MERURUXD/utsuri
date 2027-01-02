package desktop

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
	"utsuri/internal/settings"
)

const (
	scrollTime = 8 * time.Second
	fixedTime  = 4 * time.Second
	// Measure once at 1080p. The painter scales the same type with the picture.
	commentSize = 32
	laneHeight  = 46
)

type comment struct {
	at    time.Duration
	mode  string
	text  string
	width float32
	color uint32
}

type comments struct {
	all, merged, scroll []comment
	raw                 app.Danmaku // comments only, so changing keywords never fetches again
	keywords            string
}

func commentStyle() s.Attr {
	return s.Of(s.FontSize(commentSize), s.FontWeight(s.Semibold), s.SingleLine(true))
}

// Hide before merging: a hidden top comment must not swallow a scrolling one.
func prepareComments(ctx context.Context, data app.Danmaku, keywords string) *comments {
	if ctx.Err() != nil {
		return nil
	}
	out := &comments{raw: app.Danmaku{Comments: data.Comments}, keywords: keywords}
	if keywords != "" {
		filter := app.DanmakuOptions{}.Filter
		filter.Block = strings.Split(keywords, ",")
		data.Comments = filter.Apply(data.Comments)
	}
	style := commentStyle()
	measure := func(v app.Danmaku) []comment {
		list := make([]comment, 0, len(v.Comments))
		for _, c := range v.Comments {
			if ctx.Err() != nil {
				return nil
			}
			text := c.Text
			if strings.ContainsAny(text, "\r\n\t") {
				text = strings.Join(strings.Fields(text), " ")
			}
			if c.Count > 1 {
				text += " ×" + strconv.Itoa(c.Count)
			}
			w := ui.ShapeText(text, style, 0).Width
			list = append(list, comment{c.Time, string(c.Mode), text, w, c.Color})
		}
		return list
	}
	all := measure(data)
	out.all, out.merged, out.scroll = all, all, all
	if len(all) == 0 {
		return out
	}
	f := app.DanmakuOptions{}.Filter
	f.Merge = 10 * time.Second
	v := app.Danmaku{Comments: f.Apply(data.Comments)}
	if len(v.Comments) == len(all) {
		return out
	}
	out.merged = measure(v)
	out.scroll = out.merged
	for _, c := range all {
		if c.mode != "scroll" {
			f.Hide = append(f.Hide, "top", "bottom")
			out.scroll = measure(app.Danmaku{Comments: f.Apply(data.Comments)})
			break
		}
	}
	return out
}

// Reapply from the original comments, including when an edit raced a load.
// Filter changes do not cancel an in-flight manual source selection.
func (p *player) watchDanmakuKeywords() {
	type input struct {
		list     *comments
		keywords string
	}
	ui.Watch(func() input {
		return input{p.danmaku.list.Get(), p.prefs.Get().DanmakuKeywords}
	}, func(v, _ input) {
		if v.list == nil || v.list.keywords == v.keywords {
			return
		}
		ctx, cancel := context.WithCancel(p.ctx)
		ui.OnCleanup(cancel)
		p.jobs.Go(func() {
			next := prepareComments(ctx, v.list.raw, v.keywords)
			p.c.Post(func() {
				if ctx.Err() == nil && !p.leaving && p.danmaku.list.Peek() == v.list && p.prefs.Peek().DanmakuKeywords == v.keywords {
					p.danmaku.list.Set(next)
				}
			})
		})
	})
}

type danmakuStatus uint8

const (
	danmakuIdle danmakuStatus = iota
	danmakuLoading
	danmakuReady
	danmakuFailed
)

type danmakuState struct {
	list       ui.Signal[*comments]
	source     ui.Signal[app.DanmakuSource]
	title      ui.Signal[string]
	origin     ui.Signal[domain.Origin]
	total      ui.Signal[int]
	candidates ui.Signal[[]app.DanmakuEpisode]
	service    ui.Signal[domain.DanmakuService]
	unlisted   ui.Signal[bool]
	status     ui.Signal[danmakuStatus]
	err        ui.Signal[error]
	picker     ui.Signal[bool]

	seq    uint64
	path   string
	cancel context.CancelFunc
	clock  commentClock
}

func (d *danmakuState) close() {
	d.seq++
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	d.picker.Set(false)
}

func (d *danmakuState) reset() {
	d.list.Set(nil)
	d.source.Set(app.DanmakuNone)
	d.title.Set("")
	d.origin.Set("")
	d.total.Set(0)
	d.candidates.Set(nil)
	d.service.Set("")
	d.unlisted.Set(false)
	d.err.Set(nil)
}

func (p *player) updateDanmaku(u playback.Update) {
	s, old := u.Snapshot, p.snap.Peek()
	changed := s.Generation != old.Generation || s.Item.Path != old.Item.Path
	d := &p.danmaku
	d.clock.sync(p.c.Now(), s, u.Kind, changed)
	if !changed {
		return
	}
	d.close()
	d.path = s.Item.Path
	d.reset()
	if s.Item.Path == "" {
		d.status.Set(danmakuIdle)
		return
	}
	p.loadDanmaku(false, nil)
}

type commentClock struct {
	at         time.Time
	pos, drift time.Duration
	speed      float64
}

func (c commentClock) position(now time.Time) time.Duration {
	elapsed := time.Duration(float64(max(now.Sub(c.at), 0)) * c.speed)
	// Pay back small errors over subsequent frames, never moving backwards.
	return c.pos + elapsed + min(max(c.drift, -elapsed/8), elapsed/8)
}

func (c *commentClock) sync(now time.Time, s playback.Snapshot, kind playback.UpdateKind, changed bool) {
	speed := 0.0
	if s.State == playback.StatePlaying && !s.Seeking && !s.Buffering {
		speed = s.Speed
	}
	// State and speed changes carry the last sample, which may be old.
	jump := changed || kind == playback.UpdateSeeked || c.at.IsZero()
	if !jump && kind != playback.UpdatePosition && c.speed == speed {
		return
	}
	pos := c.position(now)
	var diff time.Duration
	if kind == playback.UpdatePosition {
		diff = s.Position - pos
	}
	if jump || diff.Abs() >= 500*time.Millisecond {
		pos, diff = s.Position, 0
	}
	*c = commentClock{now, pos, diff, speed}
}

type placement struct {
	*comment
	y      float32
	moving bool
}

func (a placement) fits(b placement, width float32) bool {
	if a.comment == nil {
		return true
	}
	gap := b.at - a.at
	if !a.moving {
		return gap >= fixedTime
	}
	if !b.moving {
		return gap >= scrollTime
	}
	// Separation is linear. At entry it depends on the leader's width,
	// at exit on the follower's. The wider gives the stricter bound.
	w := max(a.width, b.width)
	return float64(gap)*float64(width+w) >= float64(scrollTime)*float64(w+commentSize/2)
}

type commentArea struct {
	w, h         float32
	area         int
	fixed, still bool
}

type commentPlan []placement

// Lay out in time order once. Looking up a frame never changes a lane.
func (r commentArea) arrange(list []comment) commentPlan {
	const top = 12
	rows := make([]placement, max(0, int((r.h-top)/laneHeight)))
	limit := min(len(rows), int((r.h*float32(r.area)/100-top)/laneHeight))
	bottom := int((r.h*0.9 - top) / laneHeight)
	var plan commentPlan
	for i := range list {
		c := &list[i]
		if c.mode != "scroll" && !r.fixed {
			continue
		}
		b := placement{comment: c, moving: c.mode == "scroll" && !r.still}
		start, step, count := 0, 1, limit
		if c.mode == "bottom" {
			start, step, count = bottom-1, -1, bottom
		}
		for j := range count {
			k := start + j*step
			if rows[k].fits(b, r.w) {
				b.y = top + float32(k)*laneHeight
				rows[k] = b
				plan = append(plan, b)
				break
			}
		}
	}
	return plan
}

// visible returns the time until the picture changes, or -1 after the last line.
func (plan commentPlan) visible(at time.Duration, width float32, draw func(placement, float32)) time.Duration {
	next := time.Duration(-1)
	first := sort.Search(len(plan), func(i int) bool { return plan[i].at > at-scrollTime })
	for _, a := range plan[first:] {
		elapsed := at - a.at
		if elapsed < 0 {
			if next < 0 || -elapsed < next {
				next = -elapsed
			}
			break
		}
		if a.moving {
			next = 0
			draw(a, width-(width+a.width)*float32(elapsed)/float32(scrollTime))
		} else if elapsed < fixedTime {
			if next < 0 || fixedTime-elapsed < next {
				next = fixedTime - elapsed
			}
			draw(a, (width-a.width)/2)
		}
	}
	return next
}

func commentColor(rgb uint32) s.Color {
	c := s.RGB(uint8(rgb>>16), uint8(rgb>>8), uint8(rgb))
	if luminance(c) < 0.08 {
		return c.Mix(white, 0.7)
	}
	return c
}

func (p *player) drawDanmaku() {
	var source *comments
	var area commentArea
	var merged bool
	var plan commentPlan
	style := commentStyle()
	layouts := make(map[string]*ui.TextLayout)
	live(ui.Box().PassThrough(true).AccessHidden(true).Style(cover), func() {
		p.danmaku.list.Get()
		p.prefs.Get()
		p.snap.Get()
		p.aim.Get()
		p.started.Get()
		p.end.Get()
		p.err.Get()
		p.c.Preferences()
	}, func(c *ui.Painter, box ui.Rect) {
		data, set := p.danmaku.list.Peek(), p.prefs.Peek()
		if data != source {
			source, plan = nil, nil
			clear(layouts)
		}
		if data == nil || data.keywords != set.DanmakuKeywords || !set.Danmaku || !p.started.Peek() || p.leaving || p.end.Peek() != endNone || p.err.Peek() != nil || box.H <= 0 {
			return
		}
		scale := box.H / 1080 * float32(set.DanmakuScale) / 100
		r := commentArea{box.W / scale, box.H / scale, set.DanmakuArea, set.DanmakuFixed, c.ReduceMotion()}
		if source != data || area != r || merged != set.DanmakuMerge {
			source, area, merged = data, r, set.DanmakuMerge
			list := data.all
			if merged {
				list = data.merged
				if !area.fixed {
					list = data.scroll
				}
			}
			plan = area.arrange(list)
		}
		if len(plan) == 0 {
			return
		}
		at, speed := p.aim.Peek(), 0.0
		if at < 0 {
			at = p.danmaku.clock.position(c.Now())
			speed = p.danmaku.clock.speed
		}
		alpha := float32(set.DanmakuOpacity) / 100
		shadow := s.RGBA(0, 0, 0, alpha)
		var next time.Duration
		c.Transform(ui.Matrix{A: scale, D: scale, X: box.X, Y: box.Y}, func() {
			next = plan.visible(at, area.w, func(a placement, x float32) {
				l := layouts[a.text]
				if l == nil {
					if len(layouts) >= 512 {
						clear(layouts)
					}
					l = c.ShapeText(a.text, style, 0)
					layouts[a.text] = l
				}
				y := a.y + (laneHeight-l.Height)/2
				c.Text(l, x-1.5, y, shadow)
				c.Text(l, x+1.5, y, shadow)
				c.Text(l, x, y-1.5, shadow)
				c.Text(l, x, y+1.5, shadow)
				c.Text(l, x, y, commentColor(a.color).Alpha(alpha))
			})
		})
		if speed > 0 {
			if next == 0 {
				c.AnimationFrame()
			} else if next > 0 {
				c.RepaintAfter(time.Duration(float64(next) / speed))
			}
		}
	})
}

func (p *player) toggleDanmaku() {
	p.set(func(v *settings.Settings) { v.Danmaku = !v.Danmaku })
}

func (d *desk) showDanmaku(style controlStyle) func() {
	return d.flagRow(style, "显示弹幕", "", func(v *settings.Settings) *bool { return &v.Danmaku }, nil)
}

func (d *desk) danmakuOff() bool { return !d.prefs.Get().Danmaku }

func (d *desk) whenDanmaku(row func()) func() {
	return func() { ui.Column().Disabled(d.danmakuOff).Children(row) }
}

func (d *desk) danmakuSliders(style controlStyle, width float32) []func() {
	percent := func(label string, lo, hi float64, get func(*settings.Settings) *int) func() {
		return d.whenDanmaku(line(label, "", func() {
			v := d.prefs.Peek()
			n := ui.NewSignal(float64(*get(&v)))
			ui.Watch(func() int { v := d.prefs.Get(); return *get(&v) }, func(v, _ int) { n.Set(float64(v)) })
			ui.Text(func() string { return strconv.Itoa(int(n.Get())) + "%" }).Style(s.TextColor(muted), s.Width(44), s.TextAlign(s.End), s.FontFeatures("tnum"))
			style.percentSlider(n, lo, hi, label, func() int { v := d.prefs.Peek(); return *get(&v) }, func(value int) {
				d.set(func(v *settings.Settings) { *get(v) = value })
			}).Style(s.Width(width))
		}))
	}
	return []func(){
		percent("字号", 50, 200, func(v *settings.Settings) *int { return &v.DanmakuScale }),
		percent("不透明度", 20, 100, func(v *settings.Settings) *int { return &v.DanmakuOpacity }),
	}
}

func (d *desk) danmakuAreaControl(style controlStyle) func() {
	return func() {
		i := ui.NewSignal(d.prefs.Peek().DanmakuArea/25 - 1)
		ui.Watch(func() int { return d.prefs.Get().DanmakuArea }, func(v, _ int) { i.Set(v/25 - 1) })
		style.area(i, func() int { return d.prefs.Peek().DanmakuArea/25 - 1 }, func(index int) {
			d.set(func(v *settings.Settings) { v.DanmakuArea = (index + 1) * 25 })
		})
	}
}

func (p *player) danmakuMenu() {
	b := p.iconButtonText("弹幕", func() string { return "弹幕" })
	p.menuPanel(b, danmakuWidth, p.danmakuPanel)
}

func (p *player) danmakuPanel(shut func()) {
	playerMenuGroup().Children(func() { p.danmakuSourceSection(shut) })
	p.showDanmaku(playerControls)()
	p.whenDanmaku(line("显示区域", "", p.danmakuAreaControl(playerControls)))()
	for _, row := range p.danmakuSliders(playerControls, 168) {
		row()
	}
	if p.OpenSettings != nil {
		menuAction("弹幕设置…", iconGear, func() {
			shut()
			p.openDanmakuSettings()
		})
	}
}
