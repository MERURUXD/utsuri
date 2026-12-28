package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop/glass"
)

// Colors come in pairs that resolve in the theme an element shows in, so the
// player can stay dark in a light window.
var (
	ground   = s.LightDark(s.Hex("#F1F5FC"), s.Hex("#101010"))
	groundUp = s.LightDark(s.Hex("#F1F5FC00"), s.Hex("#10101000"))
	surface  = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#1A1A1A"))
	border   = s.LightDark(s.Hex("#D3DCEC"), s.Hex("#2E2E2E"))
	raised   = s.LightDark(s.Hex("#DAE5FA"), s.Hex("#2B2B2B"))
	raisedUp = s.LightDark(s.Hex("#C9D9F6"), s.Hex("#383838"))
	ink      = s.LightDark(s.Hex("#0E1C40"), s.Hex("#F5F5F5"))
	muted    = s.LightDark(s.Hex("#505F80"), s.Hex("#A8A8A8"))
	soft     = s.LightDark(s.Hex("#2B3A60"), s.Hex("#DEDEDE")) // text over a tone
	accent   = s.Palette.Accent                                // the theme has it, as it changes: see accent.go
	onAccent = s.Palette.AccentText
	picked   = s.LightDark(s.Hex("#0E1C4014"), s.Hex("#FFFFFF1F"))
	wash     = s.LightDark(s.Hex("#0E1C4012"), s.Hex("#FFFFFF14"))
	washDown = s.LightDark(s.Hex("#0E1C4020"), s.Hex("#FFFFFF24"))
	hairline = s.LightDark(s.Hex("#1F32631F"), s.Hex("#FFFFFF1F"))
	danger   = s.LightDark(s.Hex("#B3261E"), s.Hex("#FF9E94"))
	field    = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#0B0B0B"))
	fieldEdg = s.LightDark(s.Hex("#8793AE"), s.Hex("#8A8A8A"))

	heroFill = s.LightDark(s.Hex("#0E1C40"), s.Hex("#FFFFFF"))
	heroInk  = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#111111"))

	// A solid button softens toward the page: dark ones get lighter, light
	// ones darker.
	heroOver, heroDown     = heroFill.Mix(ground, 0.12), heroFill.Mix(ground, 0.22)
	accentOver, accentDown = s.Palette.AccentHover, s.Palette.AccentPressed
	raisedOver             = raised.Mix(raisedUp, 0.65)

	track   = s.RGBA(255, 255, 255, 0.32)
	white   = s.Hex("#FFFFFF")
	pale    = s.Hex("#DEDEDE")
	onWhite = s.Hex("#111111")
)

// themeOf is the light or the dark theme with an accent.
func themeOf(dark bool, a shades) *ui.Theme {
	t, main := *ui.LightTheme(), a.light
	if dark {
		t, main = *ui.DarkTheme(), a.dark
	}
	pick := func(c s.Color) s.Color { return t.Resolve(c) }
	t.Background, t.Surface, t.Border = pick(ground), pick(surface), pick(border)
	t.SurfaceHover, t.SurfacePressed = pick(raised), pick(raisedUp)
	t.Text, t.TextMuted = pick(ink), pick(muted)
	t.Accent, t.AccentText, t.Focus = main, textOn(main), main
	t.AccentHover, t.AccentPressed = main.Mix(t.Background, 0.12), main.Mix(t.Background, 0.22)
	t.Selection = main.Alpha(0.35)
	t.InactiveAccent = s.Color{}
	t.MenuHighlight, t.MenuHighlightText = pick(raised), pick(ink)
	t.Radius, t.FontSize = 10, 13
	return onArt.With(&t, a.dark)
}

const (
	barTop      = 8   // of the floating top bar
	barHeight   = 36  // of its controls
	pageTop     = 62  // where a page's content starts below the bar
	sideWidth   = 216 // of the sidebar, and of the rail it folds into: twice
	railWidth   = 80  // the distance of its icons' centers from the window
	choicesH    = 48  // of the row of choices some pages have there
	edge        = 26  // room at the right of a page
	cardW       = 320
	cardH       = 128
	heroH       = 460 // of the color behind the first series
	gridGap     = 20
	contentStep = 8
)

var (
	cover  = s.Of(s.Position(s.Absolute), s.Insets(0))
	center = s.Of(s.Align(s.Center), s.Justify(s.Center))

	h2     = s.Of(s.FontSize(20), s.FontWeight(s.Semibold), s.TextColor(ink), s.FixedLineHeight(28))
	h3     = s.Of(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(ink), s.FixedLineHeight(24))
	body   = s.Of(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(ink), s.FixedLineHeight(20))
	strong = s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(ink), s.FixedLineHeight(20))
	small  = s.Of(s.FontSize(12), s.TextColor(muted), s.FixedLineHeight(17))
	cut    = s.SingleLine(true)

	shade    = s.LightDark(s.RGBA(4, 8, 24, 0.28), s.RGBA(0, 0, 0, 0.45))
	shadeLow = s.LightDark(s.RGBA(4, 8, 24, 0.14), s.RGBA(0, 0, 0, 0.25))
	lift     = s.BoxShadow{Y: 8, Blur: 24, Color: shade}
	rest     = s.BoxShadow{Y: 2, Blur: 8, Color: shadeLow}
)

// The tint sets how much of the page a surface lets through.
func glassFor(role glass.Role, interactive bool) glass.Material {
	m := glass.Material{Role: role, Interactive: interactive, Solid: surface}
	switch role {
	case glass.Sidebar:
		m.Tint = s.LightDark(s.Hex("#FFFFFF38"), s.Hex("#16161640"))
	case glass.Panel:
		m.Tint = s.LightDark(s.Hex("#FFFFFF59"), s.Hex("#18181866"))
	default:
		m.Tint = s.LightDark(s.Hex("#FFFFFF4D"), s.Hex("#1C1C1C40"))
	}
	return m
}

func onGlass(e ui.Element, role glass.Role) ui.Element {
	return e.Material(glassFor(role, false)).Style(s.BorderWidth(1), s.BorderColor(s.Transparent)).FocusRing(false)
}
