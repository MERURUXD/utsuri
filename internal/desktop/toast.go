package desktop

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop/glass"
)

const (
	toastH    = 44
	toastLeft = 14 // before the icon
	toastIcon = 20
	toastPad  = 6 // around a button in it

	undoLife = 8 * time.Second
	failLife = 10 * time.Second
	failed   = "error"
)

// say tells that something was done, or what is missing before it can be.
func (d *desk) say(text string) { d.c.AddToast(ui.Toast{ID: text, Title: text}) }

// fail tells that something did not work. It stays longer, with a button to
// close it.
func (d *desk) fail(text string) {
	d.c.AddToast(ui.Toast{ID: text, Title: text, Type: failed, Timeout: failLife})
}

// failAgain is fail with a button to try once more.
func (d *desk) failAgain(text string, retry func()) {
	d.c.AddToast(ui.Toast{ID: text, Title: text, Type: failed, Timeout: failLife, Action: "重试", OnAction: retry})
}

// undo tells that something was done, with a way back.
func (d *desk) undo(text string, back func()) {
	d.c.AddToast(ui.Toast{ID: text, Title: text, Action: "撤销", OnAction: back, Timeout: undoLife})
}

// toastFloor is what the messages stand on: the bottom of the window, or the
// controls of the player.
func (d *desk) toastFloor() float32 {
	if p := d.player.Get(); p != nil && p.controls() {
		return playerBottom(d.c.Size().Get().Height) + panelH + 12
	}
	return 20
}

// toasts shows messages as capsules of glass, in the middle of the page.
func (d *desk) toasts() {
	still := ui.Untrack(d.c.Preferences).ReduceMotion
	ui.ToastViewportBase(func(v ui.Element) {
		v.PassThrough(true).Style(cover, s.Justify(s.End), s.Align(s.Center), s.Gap(8), s.PaddingRight(edge), s.PaddingBottom(d.toastFloor),
			s.PaddingLeft(func() float32 {
				if d.player.Get() != nil {
					return edge
				}
				return d.side.Get() + edge
			}))
	}, func(t ui.ToastParts) {
		bad := t.Type == failed
		box := onGlass(t.Root, glass.Panel).Style(s.Direction(s.Horizontal), s.Align(s.Center), s.MinHeight(toastH), s.MaxWidth(560), s.NoShrink(true),
			s.Padding(toastPad, toastPad, toastPad, toastLeft), s.Gap(4), s.Radius(toastH/2), s.TextColor(ink), s.FontSize(14))
		if bad {
			box.Role(ui.RoleAlert)
		}
		icon, words, show := openToast(box, still)
		box.Children(func() {
			v, tint := iconChecked, accent
			if bad {
				v, tint = iconAlert, danger
			}
			ui.Box().Style(icon, s.MarginRight(4), s.NoShrink(true), s.TextColor(tint)).Children(func() { glyph(v, toastIcon, show) })
			ui.Text(t.Title).Style(words, s.FontWeight(s.Medium), s.MinWidth(0), s.Shrink(1), s.LineHeight(1.45), s.Margin(5, 10, 5, 0))
			if t.Action != "" {
				t.ActionButton().Style(words, s.Height(small32.height()), s.Padding(0, 14), s.Radius(16), s.NoShrink(true), s.FontWeight(s.Semibold), s.TextColor(accent), s.Hover(s.Background(wash)), s.Pressed(s.Background(washDown))).
					Children(func() { ui.Text(t.Action) })
			}
			if bad {
				b := t.CloseButton().Label("关闭提示").Style(words, center, s.Size(s.Px(small32.height())), s.Radius(16), s.NoShrink(true), s.TextColor(muted), s.Hover(s.Background(wash)), s.Pressed(s.Background(washDown)))
				over := hovering(b)
				b.Children(func() { glyph(iconClose, 15, over) })
			}
		})
	})
}

// openToast brings a message in from below as a circle around its icon, which
// then opens to both sides. It leaves the other way. The layout is the final
// one throughout: only what shows of it changes.
func openToast(box ui.Element, still bool) (icon, words s.Attr, show func() bool) {
	begun := ui.NewSignal(false)
	ui.OnFrame(func(ui.Frame) bool {
		begun.Set(true)
		return false
	})
	if still {
		box.Style(ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 150 * time.Millisecond}}), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)))
		return s.Of(), s.Of(), begun.Get
	}
	box.Style(
		ui.Animate(&ui.Transition{Opacity: true, Pose: true, Position: true, Animation: ui.Animation{Duration: 480 * time.Millisecond, Delay: 64 * time.Millisecond, Ease: arrive}, ExitDuration: 320 * time.Millisecond, ExitDelay: -1}),
		s.Enter(s.Opacity(0), s.Scale(0.8), s.TranslatePercent(0, 100)),
		s.Exit(s.Opacity(0), s.Scale(0.8), s.ClipInset(s.Inset{Left: 50, Right: 50, Percent: true, Radius: toastH / 2})),
	)
	size := box.Size()
	open := ui.NewAnimated(0, ui.Animation{Delay: 260 * time.Millisecond, Duration: 400 * time.Millisecond, Ease: ui.EaseOut})
	open.Set(1)
	box.Style(s.ClipInset(func() s.Inset {
		v, shut := size.Get(), 1-open.Get()
		x, y := 50*max(0, 1-toastH/max(v.Width, 1))*shut, 50*max(0, 1-toastH/max(v.Height, 1))*shut
		return s.Inset{Percent: true, Left: x, Right: x, Top: y, Bottom: y, Radius: toastH / 2}
	}))
	slide := s.X(func() float32 { return (size.Get().Width/2 - toastLeft - toastIcon/2) * (1 - open.Get()) })
	return slide, s.Of(slide, s.Opacity(func() float32 { return min(max((open.Get()-0.2)/0.7, 0), 1) })), begun.Get
}
