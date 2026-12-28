package desktop

import (
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop/lineicon"
)

// mark is an icon of Kubai Icons. It rests as a plain SVG in the color of the
// text, and moves the way its set describes.
type mark struct {
	icon *lineicon.Icon
	look lineicon.RenderOptions
	rest *ui.SVG
}

func (m *mark) frame(poses map[string]lineicon.Pose) *ui.SVG {
	v, err := ui.ParseSVG(lineicon.RenderSVG(m.icon, m.look, poses))
	if err != nil {
		return m.rest
	}
	return v
}

func icon(name string, variant lineicon.Variant) *mark {
	m := &mark{icon: lineicon.MustGet(name), look: lineicon.RenderOptions{Variant: variant}}
	if variant == lineicon.VariantLineDuo {
		m.look.Colors.LightOpacity = 0.42
	}
	m.rest = ui.MustParseSVG(lineicon.RenderSVG(m.icon, m.look, nil))
	return m
}

func outline(name string) *mark { return icon(name, lineicon.VariantOutline) }
func filled(name string) *mark  { return icon(name, lineicon.VariantFill) }

// duotone icons take the place of pictures: part of their lines is quieter.
func duotone(name string) *mark { return icon(name, lineicon.VariantLineDuo) }

var (
	iconHome     = outline("home")
	iconCalendar = outline("calendar-days")
	iconExplore  = outline("compass")
	iconFollow   = outline("bookmark")
	iconFollowed = filled("bookmark")
	iconHistory  = outline("history")
	iconDownload = outline("download")
	iconGear     = outline("settings")

	iconPlay       = filled("play")
	iconPause      = filled("pause")
	iconRewind     = filled("rewind")
	iconForward    = filled("fast-forward")
	iconPrevious   = filled("skip-back")
	iconNext       = filled("skip-forward")
	iconVolume     = outline("volume-2")
	iconMuted      = outline("volume-x")
	iconSubtitles  = outline("subtitles")
	iconFullscreen = outline("fullscreen")

	iconSidebar      = outline("sidebar")
	iconSearch       = outline("search")
	iconMore         = outline("more-horizontal")
	iconRefresh      = outline("sync")
	iconList         = outline("list")
	iconGrid         = outline("layout-grid")
	iconSort         = outline("sort-desc")
	iconClose        = outline("x")
	iconPlus         = outline("plus")
	iconTrash        = outline("trash")
	iconChevronLeft  = outline("chevron-left")
	iconChevronRight = outline("chevron-right")
	iconChevronDown  = outline("chevron-down")
	iconExternal     = outline("external-link")

	iconFilm      = outline("film")
	iconFolder    = outline("folder")
	iconFolders   = outline("folders")
	iconUnplugged = outline("unplug")
	iconCircle    = outline("circle")
	iconChecked   = outline("circle-check")
	iconQuestion  = outline("circle-help")
	iconHeart     = outline("heart")
	iconHeartFull = filled("heart")
	iconAlert     = outline("circle-alert")
	iconEye       = outline("eye")
	iconEyeOff    = outline("eye-off")

	duoFilm     = duotone("film")
	duoCalendar = duotone("calendar-days")
	duoFolder   = duotone("folder")
	duoDrive    = duotone("hard-drive")
	duoClock    = duotone("history")
	duoCheck    = duotone("circle-check")
	duoHeart    = duotone("heart")
	duoAlert    = duotone("triangle-alert")
	duoCompass  = duotone("compass")
	duoDownload = duotone("download")
)
