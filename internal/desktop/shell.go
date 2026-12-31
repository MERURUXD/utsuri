package desktop

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop/glass"
	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

func (d *desk) themes(c *ui.Context) {
	type look struct {
		appearance string
		shades
	}
	ui.Watch(func() look { return look{d.prefs.Get().Appearance, d.shades.Get()} }, func(v, _ look) {
		light, dark := themeOf(false, v.shades), themeOf(true, v.shades)
		switch v.appearance {
		case "light":
			c.SetTheme(light)
		case "dark":
			c.SetTheme(dark)
		default:
			c.SetTheme(nil)
			c.SetThemes(light, dark)
		}
	})
}

func (d *desk) sideTarget() float32 {
	if d.prefs.Get().SidebarHidden {
		return railWidth
	}
	return sideWidth
}

// left is where a page's content starts. Rows that scroll sideways start
// there too, but pass under the sidebar as they move.
func (d *desk) left() float32 { return d.sideTarget() + 24 }

// edge is left while the sidebar folds, for what is cheap to lay out on the
// way. The rest is laid out once and drifts into place.
func (d *desk) edge() float32  { return d.side.Get() + 24 }
func (d *desk) drift() float32 { return d.edge() - d.left() }

// room is the width a page has for its content.
func (d *desk) room() float32 { return d.c.Size().Get().Width - d.left() - edge }

// View is the main window.
func (d *Desk) View() {
	c := ui.Current()
	d.c = c
	d.follow()
	d.themes(c)
	d.reload()
	d.metadataConsent(d.prefs.Peek().Metadata, false)
	d.artworkConsent(d.prefs.Peek().Metadata && d.prefs.Peek().Artwork)
	c.Post(func() { d.loadAccount(false) })
	d.watchCollections()
	c.Post(func() { d.loadWeek(false) })
	if d.prefs.Peek().ScanOnLaunch {
		d.run(func(ctx context.Context) func() {
			roots, err := d.App.Roots(ctx)
			if err != nil || len(roots) == 0 {
				return nil
			}
			return func() { d.scanRoots(roots) }
		})
	}
	d.side = ui.AnimateTo(d.sideTarget, ui.Animation{Duration: foldTime, Ease: glide})
	root := ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(ground), s.Overflow(s.Clip), s.FontSize(13), s.TextColor(ink))
	root.OnFileDragOver(func(over bool) { d.drop.Set(over) }).OnFileDrop(func(files []string) {
		d.drop.Set(false)
		for _, f := range files {
			d.addFolder(f)
		}
	}).Children(func() {
		// Under a player the pages are gone, and come back as it goes: so a
		// picture that grew into it finds the card it came from.
		ui.Show(func() bool { return !d.under.Get() }, func() {
			ui.Box().Style(cover).Children(func() {
				ui.DynamicOn(d.place, func(r route) {
					ui.Box().Style(cover, d.turn).Children(func() { d.page(r) })
				})
				d.bar()
				d.sidebar()
				ui.Themed(func() *ui.Theme {
					if d.toggleLeft()+barHeight/2 > d.side.Get() {
						return d.barTheme()
					}
					return d.c.Theme()
				}).Style(s.Background(s.Transparent), s.Position(s.Absolute), s.Top(barTop),
					s.Left(func() s.Length { return s.Px(d.toggleLeft()) })).Children(func() {
					iconButton("切换侧栏", iconSidebar, barHeight, d.toggleSide)
				})
				ui.Show(d.drop.Get, d.dropHint)
			})
		})
		if d.App.DownloadsAvailable() {
			d.watchDownloads()
		}
		if d.App.FollowsAvailable() {
			d.watchFollows()
		}
		d.toasts()
		ui.DynamicOn(d.player.Get, func(p *player) {
			if p != nil {
				p.view()
			}
		})
	})
}

func (d *desk) rescan() {
	if v := d.shelf.Peek(); v != nil && d.scan.Peek() == nil {
		d.scanRoots(v.roots)
	}
}

func (d *desk) toggleSide() {
	if d.player.Peek() == nil {
		d.set(func(v *settings.Settings) { v.SidebarHidden = !v.SidebarHidden })
	}
}

// place is where the user is. The library shows its tabs itself, so that they
// can share their covers.
func (d *desk) place() route {
	r := d.at.Get()
	if r.page == pageLibrary {
		r.filter = ""
	}
	return r
}

func (d *desk) page(r route) {
	switch r.page {
	case pageHome:
		d.home()
	case pageSchedule:
		d.schedulePage()
	case pageExplore:
		d.explorePage()
	case pageLibrary:
		d.library()
	case pageHistory:
		d.historyPage()
	case pageDownloads:
		d.downloadsPage()
	case pagePending:
		d.pendingPage()
	case pageFolders:
		d.foldersPage()
	case pageSeries:
		d.seriesPage(r)
	}
}

var filters = []domain.SeriesFilter{domain.FilterAll, domain.FilterWatching, domain.FilterUnwatched, domain.FilterWatched, domain.FilterFavorite}

func filterName(f domain.SeriesFilter) string {
	switch f {
	case domain.FilterWatching:
		return "在看"
	case domain.FilterUnwatched:
		return "未看"
	case domain.FilterWatched:
		return "看完"
	case domain.FilterFavorite:
		return "喜欢"
	}
	return "全部"
}

func (d *desk) title(r route) string {
	if r.page == pagePending {
		return "待确认"
	}
	if r.page == pageFolders {
		return "媒体库文件夹"
	}
	if i := slices.IndexFunc(places, func(v sidePlace) bool { return v.page == r.page }); r.page != pageHome && i >= 0 {
		return places[i].label
	}
	return ""
}

type sidePlace struct {
	label string
	icon  *mark
	page  pageKind
	y     float32
}

const (
	sideRow     = 36
	sidePad     = 16
	sideRadius  = 12
	sideStep    = sideRow + 6
	firstGroup  = 108
	secondGroup = firstGroup + 3*sideStep + 24
)

var places = []sidePlace{
	{"首页", iconHome, pageHome, firstGroup},
	{"放送日历", iconCalendar, pageSchedule, firstGroup + sideStep},
	{"探索", iconExplore, pageExplore, firstGroup + 2*sideStep},
	{"追番", iconFollow, pageLibrary, secondGroup},
	{"观看历史", iconHistory, pageHistory, secondGroup + sideStep},
	{"下载", iconDownload, pageDownloads, secondGroup + 2*sideStep},
}

// A small version of the app's lighthouse, recognizable on the rail too.
var lighthouse = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32" viewBox="0 0 32 32">
 <defs><linearGradient id="sky" x2="0" y2="1"><stop stop-color="#172044"/><stop offset="1" stop-color="#5868a0"/></linearGradient>
 <clipPath id="lens"><rect width="32" height="32" rx="9"/></clipPath></defs>
 <g clip-path="url(#lens)">
 <path fill="url(#sky)" d="M0 0h32v32H0z"/>
 <path fill="#ffe8ab" opacity=".55" d="M21 9L0 5v7zm1 0 10-2v4z"/>
 <circle fill="#fff2c3" cx="9" cy="16" r="4"/>
 <path fill="#354274" d="M0 22l10-2 6 2 10-5 6 4v11H0z"/>
 <path fill="#10162d" d="M0 28l11-2 6-2 2-12h-1v-2h7v2h-1l1.5 11L32 25v7H0zM18 7l3.5-4L25 7z"/>
 <path fill="#ffdf92" d="M19.5 7h4v3h-4zM5 22h8v1H5zm2 2h4v1H7z"/>
 <path fill="#e9edfd" d="M18.5 15h5.8l.3 3H18z"/>
 </g></svg>`))

func wordmark(words func() float32) {
	ui.Row().AccessHidden(true).PassThrough(true).Style(s.Position(s.Absolute), s.Left(railWidth/2-14), s.Top(52), s.Height(barHeight), s.Width(sideWidth-railWidth/2), s.Gap(10)).Children(func() {
		ui.Image(lighthouse).Style(s.Size(s.Px(28)), s.NoShrink(true))
		ui.Text("Utsuri").Style(s.FontSize(20), s.FontWeight(s.Bold), s.LetterSpacing(-.65), s.TextColor(ink), s.Opacity(words))
	})
}

// sidebar is a pane of glass along the window, over the rows that scroll
// under it. It folds into a rail on which every icon stays where it was.
func (d *desk) sidebar() {
	open := func() float32 { return (d.side.Get() - railWidth) / (sideWidth - railWidth) }
	words := func() float32 { return max(0, min(open()*2-1, 1)) } // in the wider half only
	at := func() int {
		d.back.Get()
		r := d.at.Get()
		if len(d.trail) > 0 {
			r = d.trail[0]
		}
		return slices.IndexFunc(places, func(v sidePlace) bool { return v.page == r.page })
	}
	spot := ui.AnimateTo(func() float32 { return places[max(at(), 0)].y }, slide)
	row := func(label string, icon *mark, y s.Attr, on func() bool, do func()) {
		b := ui.ButtonBase().Label(label).Tooltip(func() string {
			if d.prefs.Get().SidebarHidden {
				if icon == iconDownload && d.App.DownloadsAvailable() {
					if n := d.downloads.list.Get().active; n > 0 {
						return label + " · " + plural(n, "项")
					}
				}
				return label
			}
			return ""
		}).OnClick(do)
		over := hovering(b)
		cues := []func() bool{over}
		if on != nil {
			cues = append(cues, on)
			ui.Watch(on, func(on, _ bool) {
				if on {
					b.Current(ui.CurrentPage)
				} else {
					b.Current(ui.CurrentNone)
				}
			})
		}
		b.Style(s.Position(s.Absolute), s.Left(sidePad), s.Width(func() s.Length { return s.Px(d.side.Get() - 2*sidePad) }), s.Height(sideRow), y,
			s.Radius(sideRadius), s.Overflow(s.Clip), s.Justify(s.Start), s.TextColor(ink)).Children(func() {
			underlay(over, func() bool { return on != nil && on() }, sideRadius)
			ui.Row().Style(s.Width(sideWidth-2*sidePad), s.NoShrink(true), s.Padding(0, 12, 0, railWidth/2-sidePad-10), s.Gap(12)).Children(func() {
				glyph(icon, 20, cues...).Style(fadeColors, s.TextColor(func() s.Color {
					if on != nil && on() {
						return accent
					}
					return soft
				}))
				ui.Text(label).Style(s.Grow(1), cut, s.TextAlign(s.Start), s.FontSize(14), s.Opacity(words), s.FontWeight(func() s.Weight {
					if on != nil && on() {
						return s.Semibold
					}
					return s.Regular
				}), s.TextColor(func() s.Color {
					if on != nil && on() {
						return ink
					}
					return soft
				}))
				if icon == iconDownload && d.App.DownloadsAvailable() {
					ui.Show(func() bool { return d.downloads.list.Get().active > 0 }, func() {
						ui.Row().Style(center, s.MinWidth(22), s.Height(20), s.Padding(0, 6), s.Background(wash), s.Radius(10), s.Opacity(words)).Children(func() {
							ui.Text(func() string { return strconv.Itoa(d.downloads.list.Get().active) }).Style(small, s.FontWeight(s.Semibold), s.TextColor(soft), s.FontFeatures("tnum"))
						})
						ui.Box().AccessHidden(true).PassThrough(true).Style(s.Position(s.Absolute), s.Top(6), s.Left(railWidth/2-sidePad+8), s.Size(s.Px(6)), s.Radius(3), s.Background(accent), s.Opacity(func() float32 { return 1 - words() }))
					})
				}
			})
		})
	}
	side := ui.Box().DragWindow().Role(ui.RoleNavigation).Label("侧栏")
	side.Material(glassFor(glass.Sidebar, false)).Style(
		s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(func() s.Length { return s.Px(d.side.Get()) }), s.Overflow(s.Clip),
	).Children(func() {
		live(ui.Box().PassThrough(true).Style(cover), func() { spot.Get(); d.side.Get() }, func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X + r.W - 1, Y: r.Y, W: 1, H: r.H}, hairline, 0)
			p.Fill(ui.Rect{X: r.X + sidePad, Y: r.Y + spot.Peek(), W: r.W - 2*sidePad, H: sideRow}, picked, sideRadius)
			p.Fill(ui.Rect{X: r.X + railWidth/2 - 12, Y: r.Y + secondGroup - 15, W: r.W - railWidth + 24, H: 1}, hairline, 0)
		})
		wordmark(words)
		for i, v := range places {
			row(v.label, v.icon, s.Top(v.y), func() bool { return at() == i }, func() {
				r := route{page: v.page}
				if v.page == pageLibrary {
					if d.at.Peek().page == pageLibrary {
						d.query.Set("")
					}
					r.filter = d.filter
				}
				d.open(r)
			})
		}
		ui.Show(func() bool { return d.scan.Get() != nil }, d.scanNote)
		row("设置", iconGear, s.Bottom(16), nil, d.OpenSettings)
	})
}

func (d *desk) scanNote() {
	ui.Column().Style(s.Position(s.Absolute), s.Left(sidePad+12), s.Right(sidePad+12), s.Bottom(64), s.Gap(6), s.Overflow(s.Clip), fade).Children(func() {
		ui.Text(func() string {
			if v := d.scan.Get(); v != nil {
				return "正在扫描“" + filepath.Base(v.root.Path) + "”"
			}
			return ""
		}).Style(small, cut, s.FontWeight(s.Medium), s.Opacity(func() float32 { return min(max((d.side.Get()-railWidth-52)/84, 0), 1) })).TooltipTruncated()
		progress(d.scanned, 4, wash)
	})
}

func (d *desk) scanned() float64 {
	v := d.scan.Get()
	if v == nil || v.discovered == 0 {
		return 0
	}
	return float64(v.done) / float64(v.discovered)
}

// This single control stays clear of the traffic lights and passes over
// the edge of the folding sidebar. Only the title bar needs to yield to it.
func (d *desk) toggleLeft() float32 {
	return max(d.side.Get()-sidePad-barHeight, max(railWidth, d.c.TitleBar().Get().ControlsLeft)+8)
}

// The ground comes in as artwork scrolls away from the controls.
func (d *desk) veil() float32 {
	over := func(name string, art float32) float32 { return max(0, min((d.scroll(name).Y()-art)/80, 1)) }
	switch r := d.at.Get(); r.page {
	case pageHome:
		return over("home", 180)
	case pageSchedule:
		return over("schedule", 8)
	case pageExplore:
		return 0 // only what is below the seasons scrolls
	case pageSeries:
		return over(seriesScroll(r.series), 90)
	}
	return 1
}

// A night picture can reach both the back button and the sidebar
// toggle, but only while the picture is still behind the title bar.
func (d *desk) barTheme() *ui.Theme {
	r := d.at.Get()
	night := r.page == pageHome && d.front.night.Get() || r.page == pageSeries && d.darkHero.Get() == r.series
	if !d.c.Theme().Dark && night && d.veil() < .5 {
		return themeOf(true, d.shades.Get())
	}
	return d.c.Theme()
}

// bar floats over the page. Its controls stand on glass.
func (d *desk) bar() {
	at := func() float32 { return max(d.edge(), d.toggleLeft()+barHeight+8) }
	ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(func() s.Length { return s.Px(d.top()) }), s.Opacity(d.veil),
		ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{{Color: ground, At: 0}, {Color: ground, At: 0.62}, {Color: groundUp, At: 1}}}))
	ui.DynamicOn(func() pageKind { return d.at.Get().page }, d.choices)
	ui.Row().DragWindow().Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(barTop+barHeight+4), s.Padding(barTop, edge, 4, 0), s.Gap(8),
		s.PaddingLeft(at),
	).Children(func() {
		ui.Show(func() bool { return d.back.Get() > 0 }, func() {
			ui.Themed(d.barTheme).Style(s.Background(s.Transparent), s.NoShrink(true), s.MarginLeft(-8)).Children(func() {
				iconButton("返回", iconChevronLeft, barHeight, d.goBack)
			})
		})
		ui.Text(func() string { return d.title(d.at.Get()) }).ContentTransition(ui.ContentTransition{Animation: ui.Animation{Duration: enterTime}}).Style(h3, s.FontSize(19), s.LetterSpacing(-.3), s.NoShrink(true))
		ui.Spacer()
		ui.DynamicOn(d.place, d.tools)
		ui.DynamicOn(func() bool { return d.at.Get().page == pageExplore && d.exploring() }, func(on bool) {
			if on {
				d.exploreSearch()
			} else {
				d.searchField()
			}
		})
	})
}

// The field owns one focus ring, including its search and clear controls.
func searchBox() ui.Element {
	return ui.Row().Material(glassFor(glass.Clear, false)).Style(
		s.Height(barHeight), s.Width(232), s.MinWidth(150), s.Radius(barHeight/2), s.Padding(0, 5, 0, 12), s.Gap(8),
		s.TextColor(ink), s.BorderWidth(1.5), s.BorderColor(s.Transparent), s.FocusWithin(s.BorderColor(accent)), fadeColors)
}

func (d *desk) clearSearch() {
	d.query.Set("")
	if d.find != nil {
		d.find()
	}
}

func (d *desk) searchField() {
	var in ui.Element
	search := func() {
		if d.query.Peek() != "" && d.at.Peek().page != pageLibrary {
			d.open(route{page: pageLibrary})
		}
	}
	searchBox().Children(func() {
		glyph(iconSearch, 16).Style(s.TextColor(muted))
		f := ui.TextInputBase(d.query).Placeholder("番名、原名、别名").OnChange(search)
		f.Label("搜索").Ref(&in).FocusRing(false).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.TextColor(ink), s.PlaceholderColor(muted), s.Height(barHeight))
		f.OnKey(func(e ui.KeyEvent) bool {
			if e.Key == ui.KeyEscape && d.query.Peek() != "" {
				d.query.Set("")
				return true
			}
			return false
		})
		ui.Show(func() bool { return d.query.Get() != "" }, func() {
			iconButton("清除搜索", iconClose, 24, d.clearSearch)
		})
	})
	d.find = func() { in.Focus() }
}

// top is where a page's content starts below the bar, and below the choices
// some pages have under it.
func (d *desk) top() float32 {
	if d.hasChoices(d.at.Get().page) {
		return pageTop + choicesH
	}
	return pageTop
}

func (d *desk) hasChoices(k pageKind) bool {
	switch k {
	case pageLibrary:
		v := d.shelf.Get()
		return v != nil && (len(v.roots) > 0 || len(v.titles) > 0)
	}
	return false
}

// choices says which part of a page shows. It stands apart from the page, so
// that it stays while the parts change places.
func (d *desk) choices(k pageKind) {
	ui.Show(func() bool { return d.hasChoices(k) }, func() {
		ui.Row().PassThrough(true).Style(s.Position(s.Absolute), s.Top(pageTop-2), s.Right(edge), s.Left(func() s.Length { return s.Px(d.edge()) }), s.Gap(10), fade).Children(func() {
			switch k {
			case pageLibrary:
				d.filterChoice()
			}
		})
	})
}

func (d *desk) filterChoice() {
	chosen := ui.NewSignal(slices.Index(filters, d.at.Peek().filter))
	var items []segment
	for _, f := range filters {
		items = append(items, segment{filterName(f), func() string {
			if v := d.collection.Get(); v != nil {
				return strconv.Itoa(len(v.in(f, d.showHidden.Get())))
			}
			return ""
		}})
	}
	segments(chosen, "显示哪些番剧", items...)
	ui.Watch(func() domain.SeriesFilter { return d.at.Get().filter }, func(f, _ domain.SeriesFilter) {
		if d.at.Peek().page == pageLibrary {
			chosen.Set(slices.Index(filters, f))
		}
	})
	ui.Watch(chosen.Get, func(i, _ int) {
		if d.at.Peek().page == pageLibrary {
			d.open(route{page: pageLibrary, filter: filters[i]})
		}
	})
	ui.Show(func() bool { v := d.shelf.Get(); return v != nil && len(v.pending) > 0 }, func() {
		barButton(func() string { return plural(len(d.shelf.Get().pending), "个文件待确认") }, iconQuestion, func() { d.open(route{page: pagePending}) })
	})
}

// tools are the page's own controls in the bar.
func (d *desk) tools(r route) {
	switch r.page {
	case pageLibrary:
		d.wallTools()
	case pageSchedule:
		ui.Show(func() bool { return d.prefs.Get().Schedule }, d.refreshButton)
	case pageExplore:
		ui.Show(d.exploring, d.exploreTools)
	case pageFolders:
		accentButton("添加文件夹", iconPlus, func() { d.addFolder(d.PickFolder()) })
	case pageHistory:
		d.historyTools()
	}
}

// refreshButton turns its icon once for each press.
func (d *desk) refreshButton() {
	turn := ui.NewAnimated(0, ui.Animation{Duration: openTime, Ease: glide})
	icon := func(size float32, _ func() bool) ui.Element {
		return glyph(iconRefresh, size).Style(ui.LivePose(ui.AnimatedPose{Rotate: turn}))
	}
	roundButton("刷新", icon, barHeight, dressing{dress: glassy}, func() {
		turn.Set(turn.Target() + 360)
		d.loadWeek(true)
	}).Disabled(func() bool { w := d.week.Get(); return w != nil && w.busy })
}

func (d *desk) dropHint() {
	ui.Column().Style(cover, center, s.Gap(12), s.Background(ground.Alpha(0.86)), fade).Children(func() {
		glyph(iconFolder, 56).Style(s.TextColor(accent))
		ui.Text("松开以添加文件夹").Style(h2)
	})
}
