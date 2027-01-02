package desktop

import (
	"github.com/egoist/mygo/ffi"
	"github.com/egoist/mygo/plugins/controls"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop/glass"
)

// size is one of the heights controls come in.
type size uint8

const (
	small32  size = iota // in rows and panels
	medium36             // in bars, forms and pages: the usual one
	large44              // the main action of a page
	huge52               // the main action over artwork
)

func (z size) height() float32 { return [...]float32{32, 36, 44, 52}[z] }

// dress is how much a button asks for. A view has one hero or primary button.
type dress uint8

const (
	glassy    dress = iota // stands on glass over what scrolls
	hero                   // starts playing
	primary                // the one step there is to take
	secondary              // anything else that is a button
	ghost                  // shows its shape under the pointer only
	link                   // leads on from a line of text
)

type dressing struct {
	dress
	size
	icon, trail *mark
	open        func() bool // whether its popover shows
}

const linkHeight = 28

// A player transition and the drop hint paint in the page layer. AppKit
// draws above that layer, so its actions must yield along with the page.
var actionCover = ui.NewThemeKey[func() bool]()

func (d *desk) pageCovered() bool { return d.player.Get() != nil || d.drop.Get() }

func (d *desk) pageTheme(dark bool, palette shades) *ui.Theme {
	return actionCover.With(themeOf(dark, palette), d.pageCovered)
}

// Tab can focus MyGo's host before AppKit's view takes first responder.
// Handle activation there too, without repeating a held key.
func activationKey(do func()) func(ui.KeyEvent) bool {
	return func(k ui.KeyEvent) bool {
		if k.Mods != 0 || (k.Key != ui.KeySpace && k.Key != ui.KeyEnter) {
			return false
		}
		if !k.Repeat {
			do()
		}
		return true
	}
}

func systemButton[V ui.StringValue](label V, do func(), options ...controls.ButtonOptions) ui.Element {
	return controls.Button(label, do, options...).OnKey(activationKey(do)).Style(s.NoShrink(true), yieldToOverlay())
}

func yieldToOverlay() s.Attr {
	c := ui.Current()
	return s.When(func() bool {
		covered, _ := actionCover.Lookup(c.Theme())
		return covered != nil && covered()
	}, s.Opacity(0))
}

// Only use a symbol-only button where the host supplies the module.
// The portable fallback would put the entire label in the icon's box.
func systemControlsAvailable() bool {
	_, err := ffi.New("Systemcontrols", nil).Path()
	return err == nil
}

func systemSymbol(icon *mark) string {
	switch icon {
	case iconPlay:
		return "play.fill"
	case iconChevronLeft:
		return "chevron.left"
	case iconChevronRight:
		return "chevron.right"
	case iconSidebar:
		return "sidebar.left"
	case iconQuestion:
		return "questionmark.circle"
	case iconCalendar:
		return "calendar"
	case iconRefresh:
		return "arrow.clockwise"
	case iconExplore:
		return "safari"
	case iconTrash:
		return "trash"
	case iconMore:
		return "ellipsis"
	case iconHeart:
		return "heart"
	case iconHeartFull:
		return "heart.fill"
	case iconFollow:
		return "bookmark"
	case iconFollowed:
		return "bookmark.fill"
	case iconList:
		return "list.bullet"
	case iconPlus:
		return "plus"
	case iconSearch:
		return "magnifyingglass"
	case iconFolder, iconFolders:
		return "folder"
	case iconGrid:
		return "square.grid.2x2"
	case iconExternal:
		return "arrow.up.right.square"
	case iconDownload:
		return "arrow.down.circle"
	case iconNext:
		return "forward.end.fill"
	case iconClose:
		return "xmark"
	}
	return ""
}

// Inline links, menu anchors and warning actions need styling or
// interaction the system button does not expose.
func button[V ui.StringValue](label V, o dressing, do func()) ui.Element {
	if do != nil && o.trail == nil && o.dress != link && o.dress != ghost {
		opt := controls.ButtonOptions{Large: o.size >= large44, Symbol: systemSymbol(o.icon)}
		switch o.dress {
		case primary:
			opt.Look = controls.Prominent
		case hero:
			opt.Look = controls.ProminentGlass
		case glassy:
			opt.Look = controls.Glass
		}
		return systemButton(label, do, opt)
	}
	return drawnButton(label, o, do)
}

func drawnButton[V ui.StringValue](label V, o dressing, do func()) ui.Element {
	h := o.height()
	left, right, gap, text, pic := float32(16), float32(16), float32(7), float32(14), float32(16)
	switch o.size {
	case small32:
		left, right, gap, text, pic = 14, 14, 6, 13, 15
	case large44:
		left, right, gap, text, pic = 20, 20, 8, 15, 18
	case huge52:
		left, right, gap, text, pic = 26, 26, 9, 17, 20
	}
	weight := s.Semibold
	switch o.dress {
	case link:
		h, left, right, gap = linkHeight, 10, 10, 4
	case glassy, ghost:
		weight = s.Medium
	}
	if o.icon != nil { // keeps the content centered to the eye
		left -= 3
	}
	if o.trail != nil {
		right -= 3
	}
	b := ui.ButtonBase()
	over := hovering(b)
	if do != nil {
		b.OnClick(do)
	}
	b.Style(s.Height(h), s.Padding(0, right, 0, left), s.Gap(gap), s.Radius(h/2), s.FontSize(text), s.FontWeight(weight))
	wear(b, o, over, 0.025)
	return b.Children(func() {
		if o.icon != nil {
			glyph(o.icon, pic, over)
		}
		ui.Text(label).Style(s.NoWrap(true))
		if o.trail != nil {
			glyph(o.trail, 15, over).Style(s.Opacity(0.7))
		}
	})
}

// wear gives a button the colors and the answer to a press of its dress.
func wear(b ui.Element, o dressing, over func() bool, squeeze float32) {
	b.Style(s.NoShrink(true), s.Disabled(s.Opacity(0.45)))
	fill := func(idle, hover, down, text s.Color) {
		b.Style(fadeColors, s.TextColor(text), s.Background(idle), s.Hover(s.Background(hover)), s.Pressed(s.Background(down)))
	}
	switch o.dress {
	case glassy:
		b.Material(glassFor(glass.Clear, true)).Style(s.TextColor(ink))
		newElastic(b, over, o.open)
	case hero:
		fill(heroFill, heroOver, heroDown, heroInk)
		b.Style(squeezed(squeeze))
	case primary:
		fill(accent, accentOver, accentDown, onAccent)
		b.Style(squeezed(squeeze))
	case secondary:
		fill(raised, raisedOver, raisedUp, ink)
		b.Style(squeezed(squeeze * 0.8))
	case ghost:
		fill(s.Transparent, wash, washDown, ink)
	case link:
		fill(s.Transparent, wash, washDown, accent)
	}
}

// squeezed gives way to a press. The colors fade along.
func squeezed(by float32) s.Attr {
	return s.Of(ui.Animate(&ui.Transition{Pose: true, Colors: true, Animation: ui.Animation{Duration: hoverTime, Ease: arrive}}), s.Pressed(s.Scale(1-by)))
}

// roundButton shows an icon alone, which v gives: a *mark, a func() *mark for
// one that changes with a state, or a function that draws it. Its label shows as a tooltip.
func roundButton[V ui.StringValue](label V, v any, side float32, o dressing, do func()) ui.Element {
	if icon, ok := v.(*mark); ok && do != nil && side >= 32 && o.open == nil {
		if symbol := systemSymbol(icon); symbol != "" && systemControlsAvailable() {
			opt := controls.ButtonOptions{Look: controls.Glass, Symbol: symbol, IconOnly: true, Large: side >= 44}
			return systemButton(label, do, opt).Style(roundFrame(side))
		}
	}
	return drawnRoundButton(label, v, side, o, do)
}

// NativeViewAbove clips AppKit's rectangular glass bezel only with an explicit radius.
func roundFrame(side float32) s.Attr {
	return s.Of(s.Width(side), s.Height(side), s.Radius(side/2))
}

func drawnRoundButton[V ui.StringValue](label V, v any, side float32, o dressing, do func()) ui.Element {
	b := ui.ButtonBase().Label(label).Tooltip(label)
	over := hovering(b)
	if do != nil {
		b.OnClick(do)
	}
	b.Style(roundFrame(side))
	wear(b, o, over, 0.04)
	pic := max(16, side*0.46)
	if side < 32 {
		pic = 14
	}
	return b.Children(func() {
		var g ui.Element
		switch v := v.(type) {
		case *mark:
			g = glyph(v, pic, over)
		case func() *mark:
			g = glyphOf(v, pic)
		case func(size float32, over func() bool) ui.Element:
			g = v(pic, over)
		}
		if o.dress == ghost {
			g.Style(fadeOpacity, s.Opacity(func() float32 {
				if over() {
					return 1
				}
				return 0.8
			}))
		}
	})
}

// Use one size for the whole action row, including its menu triggers.
func heroAction[V ui.StringValue](label V, icon *mark, primaryAction bool, do func()) ui.Element {
	look := controls.Glass
	if primaryAction {
		look = controls.ProminentGlass
	}
	return systemButton(label, do, controls.ButtonOptions{Look: look, Symbol: systemSymbol(icon), Large: true}).
		Style(s.Height(barHeight), s.Radius(barHeight/2))
}

func heroIcon(label string, icon *mark, do func()) ui.Element {
	return roundButton(label, icon, barHeight, dressing{dress: glassy}, do)
}

func heroMenu(label string, icon *mark, build func(*ui.Menu)) {
	if !systemControlsAvailable() {
		heroIcon(label, icon, nil).Menu(build)
		return
	}
	// AppKit receives the press instead of the MyGo menu anchor.
	open := ui.NewSignal(false)
	heroIcon(label, icon, func() { open.Set(!open.Peek()) }).Label(label).
		PopoverMenuButton(build, ui.PopoverMenuButtonOptions{Open: open})
}

func heroButton[V ui.StringValue](label V, v *mark, big bool, do func()) ui.Element {
	z := large44
	if big {
		z = huge52
	}
	return button(label, dressing{dress: hero, size: z, icon: v}, do)
}

func accentButton[V ui.StringValue](label V, v *mark, do func()) ui.Element {
	return button(label, dressing{dress: primary, size: medium36, icon: v}, do)
}

func plainButton[V ui.StringValue](label V, v *mark, do func()) ui.Element {
	return button(label, dressing{dress: secondary, size: medium36, icon: v}, do)
}

func iconButton[V ui.StringValue](label V, v any, side float32, do func()) ui.Element {
	return roundButton(label, v, side, dressing{dress: ghost}, do)
}

// barButton is a control of the floating bar.
func barButton[V ui.StringValue](label V, v *mark, do func()) ui.Element {
	return button(label, dressing{dress: glassy, size: medium36, icon: v}, do)
}
