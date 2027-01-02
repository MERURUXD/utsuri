package desktop

import (
	"cmp"
	"path/filepath"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/settings"
)

const (
	tabW, tabGap   = 82, 4
	danmakuTab     = 2
	settingsWidth  = 640
	settingsEdge   = 24
	settingsRadius = 16
	// The accent picker and the rows shared with menus already inset by 14.
	rowInset   = 14
	groupInset = 16
	groupGap   = 24
)

func (d *desk) openDanmakuSettings() {
	d.settingsTab.Set(danmakuTab)
	d.OpenSettings()
}

// SettingsView is the window of settings.
func (d *Desk) SettingsView() {
	c := ui.Current()
	d.themes(c)
	tab := &d.settingsTab
	ui.OnCleanup(func() { tab.Set(0) })
	tabs := []struct {
		name  string
		icon  *mark
		page  func(*ui.Context)
		width float32
	}{
		{"通用", iconGear, d.general, tabW},
		{"播放", iconFilm, d.watching, tabW},
		{"弹幕", iconList, d.danmakuSettings, tabW},
		{"字幕和音轨", iconSubtitles, d.languages, 112},
	}
	var width float32
	left := make([]float32, len(tabs))
	for i, t := range tabs {
		left[i] = width
		width += t.width + tabGap
	}
	width -= tabGap
	// Keep the tabs beside the traffic lights. Where window controls reach
	// into the centered strip, put the strip just below them.
	frame, size := c.TitleBar(), c.Size()
	top := func() float32 {
		b := frame.Get()
		if (size.Get().Width-width)/2 < max(b.Left, b.Right)+contentStep {
			return b.Bottom + 4
		}
		return 4
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(ground), s.FontSize(13), s.TextColor(ink)).Children(func() {
		ui.Column().DragWindow().Style(s.NoShrink(true), s.Align(s.Center), s.Background(surface), s.PaddingTop(top), s.PaddingBottom(4)).Children(func() {
			bar := ui.TabsBase(tab)
			bar.List.Label("设置").Style(s.Gap(tabGap)).Children(func() {
				spot := ui.AnimateTo(func() float32 { return left[tab.Get()] }, slide)
				span := ui.AnimateTo(func() float32 { return tabs[tab.Get()].width }, slide)
				live(ui.Box().PassThrough(true).AccessHidden(true).Style(cover), func() { spot.Get(); span.Get() }, func(p *ui.Painter, r ui.Rect) {
					p.Fill(ui.Rect{X: r.X + spot.Peek(), Y: r.Y, W: span.Peek(), H: r.H}, picked, 12)
				})
				for i, t := range tabs {
					on := func() bool { return tab.Get() == i }
					b := bar.Tab().Label(t.name)
					over := hovering(b)
					b.Style(s.Width(t.width), s.Height(barHeight), s.Radius(12), center, s.Gap(contentStep),
						s.FontWeight(s.Semibold), s.TextColor(muted), fadeColors, s.Checked(s.TextColor(accent))).Children(func() {
						underlay(over, on, 12)
						glyph(t.icon, 16, over, on)
						ui.Text(t.name).Style(s.NoWrap(true))
					})
				}
			})
		})
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(hairline))
		ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
			previous := 0
			ui.DynamicOn(tab.Get, func(i int) {
				way := float32(cmp.Compare(i, previous) * contentStep)
				previous = i
				ui.ScrollView().Style(cover, from(way, 0)).Children(func() {
					ui.Column().Role(ui.RoleTabPanel).Label(tabs[i].name).Style(
						s.Width(s.Fill), s.MaxWidth(settingsWidth+2*settingsEdge), s.AlignSelf(s.Center),
						s.Padding(16, settingsEdge, 20, settingsEdge), s.Gap(groupGap),
					).Children(func() { tabs[i].page(c) })
				})
			})
		})
	})
}

func group(title string, rows ...func()) {
	ui.Column().Style(s.Gap(contentStep)).Children(func() {
		if title != "" {
			ui.Text(title).Role(ui.RoleHeading).Style(h3, s.PaddingLeft(groupInset))
		}
		ui.Column().Style(s.Background(surface), s.Radius(settingsRadius), s.FontSize(14), s.Padding(0, groupInset-rowInset)).Children(func() {
			for i, row := range rows {
				if i > 0 {
					ui.Box().Style(s.Height(1), s.Margin(0, rowInset), s.Background(hairline))
				}
				row()
			}
		})
	})
}

func line(label, note string, control func(), needs ...func() bool) func() {
	return func() {
		padding := 6
		if note != "" {
			padding = 12
		}
		row := ui.Row().Style(s.MinHeight(46), s.Padding(padding, rowInset), s.Gap(16))
		if len(needs) != 0 {
			row.Disabled(func() bool {
				for _, enabled := range needs {
					if !enabled() {
						return true
					}
				}
				return false
			}).DimDisabled(false).Style(s.Disabled(s.TextColor(muted)))
		}
		row.Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				name := ui.Text(label).Style(s.FontWeight(s.Medium))
				if note != "" {
					name.Style(s.FixedLineHeight(20))
					ui.Text(note).Style(small, s.FixedLineHeight(16))
				}
			})
			// Keep the disclosure readable when its control is unavailable.
			if len(needs) != 0 {
				ui.Row().Style(s.Disabled(s.Opacity(0.5))).Children(control)
			} else {
				control()
			}
		})
	}
}

func (d *desk) flag(label, note string, get func(*settings.Settings) *bool, then ...func()) func() {
	return d.flagWhen(label, note, get, nil, then...)
}

func (d *desk) flagWhen(label, note string, get func(*settings.Settings) *bool, enabled func() bool, then ...func()) func() {
	return d.flagRow(settingsControls, label, note, get, enabled, then...)
}

func (d *desk) flagRow(style controlStyle, label, note string, get func(*settings.Settings) *bool, enabled func() bool, then ...func()) func() {
	control := func() {
		v := d.prefs.Peek()
		on := ui.NewSignal(*get(&v))
		// Another control can change it too.
		ui.Watch(func() bool { v := d.prefs.Get(); return *get(&v) }, func(v, _ bool) { on.Set(v) })
		style.switchRow(on, label, note, func() bool { v := d.prefs.Peek(); return *get(&v) }, func() {
			d.set(func(v *settings.Settings) { *get(v) = on.Peek() })
			// A failed write may leave the original preference unchanged.
			saved := d.prefs.Peek()
			on.Set(*get(&saved))
			for _, fn := range then {
				fn()
			}
		})
	}
	if enabled == nil {
		return line(label, note, control)
	}
	return line(label, note, control, enabled)
}

func (d *desk) pick(label string, get func(settings.Settings) string, options []string, name func(string) string, set func(*settings.Settings, string), needs ...func() bool) func() {
	return line(label, "", func() {
		saved := ui.NewMemo(func() string { return get(d.prefs.Get()) })
		valueMenu(saved, func() []string { return options }, name, func(v string) {
			d.set(func(p *settings.Settings) { set(p, v) })
		}).Label(label)
	}, needs...)
}

// link is a row that leads to a page of the main window.
func (d *desk) link(label string, value func() string, do func()) func() {
	return settingLink(label, value, func() { d.browse(func() { do(); d.ShowMain() }) })
}

func settingLink(label string, value func() string, do func()) func() {
	return func() {
		b := ui.ButtonBase().Label(label).Value(value).OnClick(do)
		over := hovering(b)
		b.Style(
			s.Width(s.Fill), s.MinHeight(46), s.Padding(6, rowInset), s.Gap(contentStep), s.Radius(12), s.Justify(s.Start), fadeColors, s.Hover(s.Background(wash)), s.Pressed(s.Background(washDown)),
		).Children(func() {
			ui.Text(label).Style(s.Grow(1), s.NoShrink(true), s.TextAlign(s.Start), s.FontWeight(s.Medium))
			ui.Text(value).Style(s.TextColor(muted), cut, s.MinWidth(0), s.MaxWidth(300)).TooltipTruncated()
			glyph(iconChevronRight, 14, over).Style(s.TextColor(muted))
		})
	}
}

func numbers(v ...float64) []string {
	var out []string
	for _, n := range v {
		out = append(out, number(n))
	}
	return out
}

func atof(v string) float64 { n, _ := strconv.ParseFloat(v, 64); return n }

// The two halves of the system preview share a layout, including the sidebar.
func (d *desk) lookOf(mode string) ui.Element {
	return live(ui.Box().AccessHidden(true), func() { d.shades.Get() }, func(p *ui.Painter, r ui.Rect) {
		draw := func(dark bool) {
			of := func(c s.Color) s.Color {
				light, night, _ := c.Pair()
				if dark {
					return night
				}
				return light
			}
			main := d.shades.Peek().light
			if dark {
				main = d.shades.Peek().dark
			}
			side := r.W / 5
			p.Fill(r, of(ground), 0)
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: side, H: r.H}, of(raised), 0)
			p.Fill(ui.Rect{X: r.X + 4, Y: r.Y + 12, W: side - 8, H: 8}, main, 4)
			for i := range 2 {
				p.Fill(ui.Rect{X: r.X + 8, Y: r.Y + 26 + 10*float32(i), W: side - 16, H: 4}, of(muted).Alpha(0.45), 2)
			}
			x := r.X + side + 8
			p.Fill(ui.Rect{X: x, Y: r.Y + 12, W: r.W * 0.4, H: 6}, of(ink), 3)
			w := (r.W - side - 16 - 3*4) / 4
			for i := range 4 {
				p.Fill(ui.Rect{X: x + float32(i)*(w+4), Y: r.Y + 26, W: w, H: r.H - 34}, of(tone(i+1).color()), 4)
			}
		}
		if mode == "system" {
			draw(false)
			p.Clip(ui.Rect{X: r.X + r.W/2, Y: r.Y, W: r.W / 2, H: r.H}, 0, func() { draw(true) })
		} else {
			draw(mode == "dark")
		}
		p.Border(r, hairline, 1, 8)
	})
}

func (d *desk) appearance() {
	ui.RadioGroup(func() {
		for _, v := range [][2]string{{"light", "浅色"}, {"dark", "深色"}, {"system", "跟随系统"}} {
			on := func() bool { return d.prefs.Get().Appearance == v[0] }
			b := ui.ButtonBase().Role(ui.RoleRadio).Checked(on).Label(v[1])
			over := hovering(b)
			b.OnClick(func() {
				d.set(func(p *settings.Settings) { p.Appearance = v[0] })
			}).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Direction(s.Vertical), s.Align(s.Stretch), s.Gap(4), s.Radius(12), s.TextColor(muted),
				fadeColors, s.Hover(s.TextColor(ink)), s.Checked(s.TextColor(accent))).Children(func() {
				ui.Box().Style(s.Height(80), s.Radius(12), s.BorderWidth(2), s.Padding(2), fadeColors,
					s.BorderColor(func() s.Color {
						if on() {
							return accent
						}
						if over() {
							return border
						}
						return s.Transparent
					})).Children(func() {
					ui.Box().Style(s.Grow(1), s.Radius(8), s.Overflow(s.Clip)).Children(func() {
						d.lookOf(v[0]).Style(cover)
					})
				})
				ui.Text(v[1]).Style(s.TextAlign(s.Center), s.FontWeight(s.Semibold), s.FontSize(13), s.FixedLineHeight(20))
			})
		}
	}).Label("外观").FocusGroup(ui.Horizontal|ui.Vertical).Style(s.Direction(s.Horizontal), s.Gap(12), s.Padding(12, rowInset))
}

func (d *desk) general(c *ui.Context) {
	group("外观", d.appearance, d.accents, d.followColor)
	group("媒体库",
		d.link("媒体库文件夹", func() string {
			if v := d.shelf.Get(); v != nil {
				return plural(len(v.roots), "个")
			}
			return ""
		}, func() { d.open(route{page: pageFolders}) }),
		d.flag("启动时自动扫描", "", func(v *settings.Settings) *bool { return &v.ScanOnLaunch }))
	if d.App.DownloadsAvailable() {
		group("下载",
			settingLink("下载位置", func() string {
				path := d.prefs.Get().DownloadFolder
				if path == "" {
					return "未选择"
				}
				return filepath.Base(path)
			}, func() {
				d.downloadFolder(true, func(_ string, err error) {
					if err != nil {
						d.fail(failure(err))
					}
				})
			}),
			d.pick("上传限速", func(v settings.Settings) string { return strconv.Itoa(v.DownloadUpload) }, numbers(128, 512, 1024, 5120, 0), func(value string) string {
				switch value {
				case "0":
					return "不限"
				case "1024":
					return "1 MB/s"
				case "5120":
					return "5 MB/s"
				}
				return value + " KB/s"
			}, func(p *settings.Settings, value string) { p.DownloadUpload, _ = strconv.Atoi(value) }),
			d.flag("完成后继续做种", "下载时也会上传", func(p *settings.Settings) *bool { return &p.DownloadSeed }))
	}
	if d.App.AccountAvailable() {
		d.accountGroup()
	}
	d.collectionSettings()
	netRows := []func(){
		d.flag("获取放送数据", "来自 Bangumi，需要联网", func(v *settings.Settings) *bool { return &v.Schedule }, func() { d.loadWeek(false) }),
		d.flagWhen("探索番剧", "来自 Bangumi，发送搜索条件", func(v *settings.Settings) *bool { return &v.Explore }, func() bool { return d.prefs.Get().Schedule }),
		d.flag("获取番剧资料", "来自 Bangumi，发送番名", func(v *settings.Settings) *bool { return &v.Metadata }),
	}
	if d.calls.artworkAvailable() {
		netRows = append(netRows, d.flagWhen("TMDB 横图和剧照", "来自 TMDB，需要联网",
			func(v *settings.Settings) *bool { return &v.Artwork },
			func() bool { return d.prefs.Get().Metadata }))
	}
	ui.Column().Style(s.Gap(contentStep)).Children(func() {
		group("联网", netRows...)
		if d.calls.artworkAvailable() {
			ui.Text("This product uses the TMDB API but is not endorsed or certified by TMDB.").Style(small, s.Padding(0, groupInset))
		}
	})
	if u := d.Updates; u != nil {
		u.settings(c)
	}
}

// SoftwareUpdates belongs to the host. Its update window can also change
// preferences, so settings mirrors them only while the tab is visible.
type SoftwareUpdates struct {
	Version, Source                           string
	Check                                     func()
	AutomaticChecks, AutomaticDownloads       func() bool
	SetAutomaticChecks, SetAutomaticDownloads func(bool)
	OnChange                                  func(func()) func()
}

func (u *SoftwareUpdates) settings(c *ui.Context) {
	checks := ui.NewSignal(u.AutomaticChecks())
	downloads := ui.NewSignal(u.AutomaticDownloads())
	ui.OnCleanup(u.OnChange(func() {
		c.Post(func() {
			checks.Set(u.AutomaticChecks())
			downloads.Set(u.AutomaticDownloads())
		})
	}))
	group("软件更新",
		line("Utsuri "+u.Version, u.Source, func() {
			settingsButton("检查更新…", u.Check).Description(u.Source)
		}),
		line("自动检查更新", "", func() {
			settingsControls.switchRow(checks, "自动检查更新", u.Source, u.AutomaticChecks, func() { u.SetAutomaticChecks(checks.Peek()) })
		}),
		line("自动下载并安装", "下次启动时生效", func() {
			settingsControls.switchRow(downloads, "自动下载并安装", "下次启动时生效", u.AutomaticDownloads, func() { u.SetAutomaticDownloads(downloads.Peek()) })
		}, checks.Get))
}

func (d *desk) watching(*ui.Context) {
	unit := func(u string) func(string) string { return func(n string) string { return n + " " + u } }
	group("连续播放",
		d.flag("自动播放下一集", "", func(v *settings.Settings) *bool { return &v.AutoNext }),
		d.pick("下一集倒计时", func(v settings.Settings) string { return strconv.Itoa(v.NextDelay) }, numbers(0, 3, 5, 8, 15, 30), func(n string) string {
			if n == "0" {
				return "无"
			}
			return n + " 秒"
		}, func(p *settings.Settings, n string) { p.NextDelay = int(atof(n)) }, func() bool { return d.prefs.Get().AutoNext }))
	group("播放",
		d.flag("从上次位置继续", "", func(v *settings.Settings) *bool { return &v.Resume }),
		d.flag("播放时自动全屏", "", func(v *settings.Settings) *bool { return &v.AutoFullscreen }),
		d.pick("默认超分", func(v settings.Settings) string { return v.Upscale }, tiers(), tierName,
			func(p *settings.Settings, n string) { p.Upscale = n }),
		d.pick("默认倍速", func(v settings.Settings) string { return number(v.Speed) }, numbers(speeds...), func(n string) string { return n + "×" },
			func(p *settings.Settings, n string) { p.Speed = atof(n) }))
	group("控制",
		d.pick("快进快退步长", func(v settings.Settings) string { return strconv.Itoa(v.SeekStep) }, numbers(3, 5, 10, 15, 30, 90), unit("秒"),
			func(p *settings.Settings, n string) { p.SeekStep = int(atof(n)) }),
		d.pick("自动隐藏控制栏", func(v settings.Settings) string { return number(v.HideAfter) }, numbers(1.5, 2.5, 4, 6), unit("秒"),
			func(p *settings.Settings, n string) { p.HideAfter = atof(n) }))
}

func (d *desk) languages(*ui.Context) {
	size := ui.NewSignal(float64(d.prefs.Peek().SubtitleScale))
	_, top, _ := tone(0).color().Pair()
	_, bottom, _ := ground.Pair()
	ui.Row().Style(s.Height(132), s.Radius(settingsRadius), s.Overflow(s.Clip),
		ui.GradientFill(ui.LinearGradient{Angle: 180, From: top, To: bottom}),
		s.Align(s.End), s.Justify(s.Center), s.PaddingBottom(20)).Children(func() {
		ui.Text("那盏灯从来没有熄过。").Style(s.FontSize(func() float32 { return float32(size.Get()) * 0.22 }),
			s.FontWeight(s.Semibold), s.TextColor(white), ui.TextShadow(0, 1, 3, onWhite.Alpha(0.9)))
	})
	group("字幕",
		d.pick("首选字幕", func(v settings.Settings) string { return v.SubtitleLanguage }, []string{"zh-Hans", "zh-Hant", "ja", "off"}, func(v string) string {
			if v == "off" {
				return "关闭"
			}
			return language(v)
		}, func(p *settings.Settings, v string) { p.SubtitleLanguage = v }),
		line("字幕大小", "下次播放时生效", func() {
			percent := func() string { return strconv.Itoa(int(size.Get())) + "%" }
			ui.Text(percent).Style(s.TextColor(muted), s.Width(44), s.TextAlign(s.End), s.FontFeatures("tnum"))
			settingsControls.percentSlider(size, 50, 200, "字幕大小", func() int { return d.prefs.Peek().SubtitleScale }, func(v int) {
				d.set(func(p *settings.Settings) { p.SubtitleScale = v })
			}).Value(percent).Description("下次播放时生效").Style(s.Width(170))
		}))
	group("音轨", d.pick("首选音轨", func(v settings.Settings) string { return v.AudioLanguage }, []string{"ja", "zh", "en"}, func(v string) string {
		if v == "zh" {
			return "中文"
		}
		return language(v)
	}, func(p *settings.Settings, v string) { p.AudioLanguage = v }))
}
