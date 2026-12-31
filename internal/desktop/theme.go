package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop/glass"
)

// Colors come in pairs that resolve in the theme an element shows in, so the
// player can stay dark in a light window.
var (
	ground   = s.LightDark(s.Hex("#F7F8FA"), s.Hex("#121212"))
	groundUp = s.LightDark(s.Hex("#F7F8FA00"), s.Hex("#12121200"))
	surface  = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#1F1F1F"))
	border   = s.LightDark(s.Hex("#E0E3E9"), s.Hex("#343434"))
	raised   = s.LightDark(s.Hex("#E7EAF0"), s.Hex("#303030"))
	raisedUp = s.LightDark(s.Hex("#D9DDE6"), s.Hex("#3D3D3D"))
	ink      = s.LightDark(s.Hex("#181B24"), s.Hex("#F6F6F6"))
	muted    = s.LightDark(s.Hex("#5E6471"), s.Hex("#B1B1B1"))
	soft     = s.LightDark(s.Hex("#393E49"), s.Hex("#DEDEDE")) // text over a tone
	accent   = s.Palette.Accent                                // the theme has it, as it changes: see accent.go
	onAccent = s.Palette.AccentText
	picked   = s.LightDark(s.Hex("#181B2412"), s.Hex("#FFFFFF1F"))
	wash     = s.LightDark(s.Hex("#181B240E"), s.Hex("#FFFFFF14"))
	washDown = s.LightDark(s.Hex("#181B2420"), s.Hex("#FFFFFF24"))
	hairline = s.LightDark(s.Hex("#181B241A"), s.Hex("#FFFFFF1A"))
	danger   = s.LightDark(s.Hex("#B3261E"), s.Hex("#FF9E94"))
	field    = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#0B0B0B"))
	fieldEdg = s.LightDark(s.Hex("#9DA3AF"), s.Hex("#757575"))

	heroFill = s.LightDark(s.Hex("#181B24"), s.Hex("#FFFFFF"))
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
	// Move both states in the same direction. An accent chosen to just
	// clear the contrast limit on a tab may lose its label if softened.
	toward := t.Background
	if contrast(t.AccentText, main.Mix(toward, .22)) < readable {
		toward = white
		if t.AccentText == white {
			toward = onWhite
		}
	}
	t.AccentHover, t.AccentPressed = main.Mix(toward, .12), main.Mix(toward, .22)
	t.Selection = main.Alpha(0.35)
	t.InactiveAccent = s.Color{}
	t.MenuHighlight, t.MenuHighlightText = pick(raised), pick(ink)
	t.Radius, t.FontSize = 10, 13
	return onArt.With(&t, a.dark)
}

const (
	barTop      = 8   // of the floating top bar
	barHeight   = 36  // of its controls
	pageTop     = 64  // where a page's content starts below the bar
	sideWidth   = 216 // of the sidebar, and of the rail it folds into: twice
	railWidth   = 80  // the distance of its icons' centers from the window
	choicesH    = 48  // of the row of choices some pages have there
	edge        = 24  // room at the right of a page
	tileRadius  = 12  // of a standard cover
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

	shade    = s.LightDark(s.RGBA(16, 22, 40, 0.18), s.RGBA(0, 0, 0, 0.36))
	shadeLow = s.LightDark(s.RGBA(16, 22, 40, 0.10), s.RGBA(0, 0, 0, 0.21))
	lift     = s.BoxShadow{Y: 8, Blur: 24, Color: shade}
	rest     = s.BoxShadow{Y: 2, Blur: 8, Color: shadeLow}
)

// The tint sets how much of the page a surface lets through.
func glassFor(role glass.Role, interactive bool) glass.Material {
	m := glass.Material{Role: role, Interactive: interactive, Solid: surface}
	switch role {
	case glass.Sidebar:
		m.Tint = s.LightDark(s.Hex("#FAFBFD52"), s.Hex("#19191966"))
	case glass.Panel:
		m.Tint = s.LightDark(s.Hex("#FFFFFF70"), s.Hex("#1E1E1E80"))
	default:
		m.Tint = s.LightDark(s.Hex("#FFFFFF4D"), s.Hex("#1C1C1C40"))
	}
	return m
}

func onGlass(e ui.Element, role glass.Role) ui.Element {
	return e.Material(glassFor(role, false)).Style(s.BorderWidth(1), s.BorderColor(s.Transparent)).FocusRing(false)
}
