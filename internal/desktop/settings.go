package desktop

import (
	"path/filepath"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/settings"
)

const tabW, tabGap = 84, 8 // of the pages of settings

// SettingsView is the window of settings.
func (d *Desk) SettingsView() {
	c := ui.Current()
	d.themes(c)
	tab := ui.NewSignal(0)
	way := float32(0)
	tabs := []struct {
		name string
		icon *mark
		page func(*ui.Context)
	}{{"通用", iconGear, d.general}, {"播放", iconFilm, d.watching}, {"字幕和音轨", iconSubtitles, d.languages}}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(ground), s.FontSize(13), s.TextColor(ink)).Children(func() {
		ui.Column().DragWindow().Style(s.NoShrink(true), s.Align(s.Center), s.Background(surface), s.Padding(11, 0, 12, 0), s.Gap(10)).Children(func() {
			ui.Text(func() string { return tabs[tab.Get()].name }).ContentTransition(ui.ContentTransition{Animation: ui.Animation{Duration: enterTime}}).Style(s.FontWeight(s.Semibold), s.FixedLineHeight(20))
			ui.Row().Style(s.Gap(tabGap)).Children(func() {
				spot := ui.AnimateTo(func() float32 { return float32(tab.Get()) * (tabW + tabGap) }, slide)
				live(ui.Box().PassThrough(true).AccessHidden(true).Style(cover), func() { spot.Get() }, func(p *ui.Painter, r ui.Rect) {
					p.Fill(ui.Rect{X: r.X + spot.Peek(), Y: r.Y, W: tabW, H: r.H}, raised, 10)
				})
				for i, t := range tabs {
					on := func() bool { return tab.Get() == i }
					b := ui.ButtonBase()
					over := hovering(b)
					b.Role(ui.RoleTab).Checked(on).OnClick(func() {
						way = 8
						if i < tab.Peek() {
							way = -8
						}
						tab.Set(i)
					}).Style(s.Width(tabW), s.Height(50), s.Radius(10), s.TextColor(muted), fadeColors, s.Checked(s.TextColor(accent))).Children(func() {
						underlay(over, on, 10)
						ui.Column().Style(cover, center, s.Gap(2)).Children(func() {
							glyph(t.icon, 18)
							ui.Text(t.name).Style(s.FontSize(12), s.FontWeight(s.Semibold))
						})
					})
				}
			})
		})
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(border))
		ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
			ui.DynamicOn(tab.Get, func(i int) {
				ui.ScrollView().Style(cover, from(way, 0)).Children(func() {
					ui.Column().Style(s.Padding(20, 24, 28, 24), s.Gap(18)).Children(func() { tabs[i].page(c) })
				})
			})
		})
	})
}

func group(title string, rows ...func()) {
	ui.Column().Style(s.Gap(7)).Children(func() {
		if title != "" {
			ui.Text(title).Style(s.FontWeight(s.Semibold), s.PaddingLeft(14))
		}
		ui.Column().Style(s.Background(surface), s.Radius(14), s.BorderWidth(1), s.BorderColor(border)).Children(func() {
			for i, row := range rows {
				if i > 0 {
					ui.Box().Style(s.Height(1), s.Background(border))
				}
				row()
			}
		})
	})
}

func line(label, note string, control func()) func() {
	return func() {
		ui.Row().Style(s.MinHeight(46), s.Padding(6, 14), s.Gap(16)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(label).Style(s.FontWeight(s.Medium))
				if note != "" {
					ui.Text(note).Style(small)
				}
			})
			control()
		})
	}
}

func (d *desk) flag(label, note string, get func(*settings.Settings) *bool, then ...func()) func() {
	return d.flagWhen(label, note, get, nil, then...)
}

func (d *desk) flagWhen(label, note string, get func(*settings.Settings) *bool, enabled func() bool, then ...func()) func() {
	return func() {
		off := func() bool { return enabled != nil && !enabled() }
		ui.Row().Style(s.MinHeight(46), s.Padding(6, 14), s.Gap(16)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.When(off, s.Opacity(0.5))).Children(func() {
				ui.Text(label).Style(s.FontWeight(s.Medium))
				if note != "" {
					ui.Text(note).Style(small)
				}
			})
			v := d.prefs.Peek()
			on := ui.NewSignal(*get(&v))
			// Another control can change it too.
			ui.Watch(func() bool { v := d.prefs.Get(); return *get(&v) }, func(v, _ bool) { on.Set(v) })
			sw := toggle(on, label).OnChange(func() {
				d.set(func(v *settings.Settings) { *get(v) = on.Peek() })
				for _, fn := range then {
					fn()
				}
			})
			if enabled != nil {
				sw.Disabled(off)
			}
		})
	}
}

func (d *desk) pick(label, now string, options []string, name func(string) string, set func(*settings.Settings, string), needs ...func() bool) func() {
	return line(label, "", func() {
		v := ui.NewSignal(now)
		in := ui.SelectNamed(v, options, name).Label(label).OnChange(func() {
			d.set(func(p *settings.Settings) { set(p, v.Peek()) })
		}).Style(s.Radius(8), s.Background(raised), s.BorderWidth(0), s.FontWeight(s.Medium))
		for _, ok := range needs {
			in.Disabled(func() bool { return !ok() })
		}
	})
}

// link is a row that leads to a page of the main window.
func (d *desk) link(label string, value func() string, do func()) func() {
	return settingLink(label, value, func() { d.browse(func() { do(); d.ShowMain() }) })
}

func settingLink(label string, value func() string, do func()) func() {
	return func() {
		ui.ButtonBase().Label(label).OnClick(do).Style(
			s.Width(s.Fill), s.MinHeight(46), s.Padding(6, 14), s.Gap(8), s.Radius(13), s.Justify(s.Start), fadeColors, s.Hover(s.Background(wash)), s.Pressed(s.Background(washDown)),
		).Children(func() {
			ui.Text(label).Style(s.Grow(1), s.TextAlign(s.Start), s.FontWeight(s.Medium))
			ui.Text(value).Style(s.TextColor(muted), cut, s.MaxWidth(240)).TooltipTruncated()
			glyph(iconChevronRight, 14).Style(s.TextColor(muted))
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

// lookOf is the main window in miniature, in the colors of one theme.
func (d *desk) lookOf(dark bool) ui.Element {
	return live(ui.Box(), func() { d.shades.Get() }, func(p *ui.Painter, r ui.Rect) {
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
		p.Fill(r, of(ground), 0)
		p.Fill(ui.Rect{X: r.X, Y: r.Y, W: 16, H: r.H}, of(raised), 0)
		p.Fill(ui.Rect{X: r.X + 22, Y: r.Y + 9, W: 26, H: 5}, of(ink), 2.5)
		p.Fill(ui.Rect{X: r.X + 22, Y: r.Y + 18, W: 12, H: 5}, main, 2.5)
		for i := range 4 {
			p.Fill(ui.Rect{X: r.X + 22 + 18*float32(i), Y: r.Y + 30, W: 14, H: 20}, of(tone(i).color()), 3)
		}
	})
}

func (d *desk) general(*ui.Context) {
	group("", func() {
		ui.Row().Style(s.Padding(12, 14), s.Gap(14)).Children(func() {
			ui.Text("外观").Style(s.FontWeight(s.Medium), s.Grow(1))
			for _, v := range [][2]string{{"light", "浅色"}, {"dark", "深色"}, {"system", "跟随系统"}} {
				on := func() bool { return d.prefs.Get().Appearance == v[0] }
				ui.ButtonBase().Role(ui.RoleRadio).Checked(on).Label(v[1]).OnClick(func() {
					d.set(func(p *settings.Settings) { p.Appearance = v[0] })
				}).Style(s.Direction(s.Vertical), s.Gap(6)).Children(func() {
					ui.Box().Style(s.Width(96), s.Height(62), s.Radius(12), s.BorderWidth(3), s.BorderColor(func() s.Color {
						if on() {
							return accent
						}
						return s.Transparent
					}), s.Padding(1), fadeColors).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(8), s.Overflow(s.Clip)).Children(func() {
							if v[0] != "dark" {
								d.lookOf(false).Style(s.Grow(1), s.Basis(0), s.Height(s.Fill))
							}
							if v[0] != "light" {
								d.lookOf(true).Style(s.Grow(1), s.Basis(0), s.Height(s.Fill))
							}
						})
					})
					ui.Text(v[1]).Style(s.FontSize(12), s.FontWeight(s.Medium))
				})
			}
		})
	}, d.accents, d.flag("从封面取色", "", func(v *settings.Settings) *bool { return &v.AccentFromCover }))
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
			d.pick("上传限速", strconv.Itoa(d.prefs.Peek().DownloadUpload), numbers(128, 512, 1024, 5120, 0), func(value string) string {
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
	group("联网", netRows...)
	if d.calls.artworkAvailable() {
		ui.Text("This product uses the TMDB API but is not endorsed or certified by TMDB.").Style(small, s.Padding(0, 14), s.MarginTop(-10))
	}
}

func (d *desk) watching(*ui.Context) {
	v := d.prefs.Peek()
	unit := func(u string) func(string) string { return func(n string) string { return n + " " + u } }
	group("连续播放",
		d.flag("自动播放下一集", "", func(v *settings.Settings) *bool { return &v.AutoNext }),
		d.pick("下一集倒计时", strconv.Itoa(v.NextDelay), numbers(0, 3, 5, 8, 15, 30), func(n string) string {
			if n == "0" {
				return "无"
			}
			return n + " 秒"
		}, func(p *settings.Settings, n string) { p.NextDelay = int(atof(n)) }, func() bool { return d.prefs.Get().AutoNext }))
	group("播放",
		d.flag("从上次位置继续", "", func(v *settings.Settings) *bool { return &v.Resume }),
		d.flag("播放时自动全屏", "", func(v *settings.Settings) *bool { return &v.AutoFullscreen }),
		d.pick("默认超分", v.Upscale, tiers(), tierName, func(p *settings.Settings, n string) { p.Upscale = n }),
		d.pick("默认倍速", number(v.Speed), numbers(speeds...), func(n string) string { return n + "×" }, func(p *settings.Settings, n string) { p.Speed = atof(n) }))
	group("控制",
		d.pick("快进快退步长", strconv.Itoa(v.SeekStep), numbers(3, 5, 10, 15, 30, 90), unit("秒"), func(p *settings.Settings, n string) { p.SeekStep = int(atof(n)) }),
		d.pick("自动隐藏控制栏", number(v.HideAfter), numbers(1.5, 2.5, 4, 6), unit("秒"), func(p *settings.Settings, n string) { p.HideAfter = atof(n) }))
}

func (d *desk) languages(*ui.Context) {
	v := d.prefs.Peek()
	size := ui.NewSignal(float64(v.SubtitleScale))
	ui.Box().Style(s.Height(130), s.Radius(14), s.Overflow(s.Clip)).Children(func() {
		_, night, _ := tone(0).color().Pair()
		ui.Box().Style(cover, s.Background(night))
		ui.Row().Style(cover, s.Align(s.End), s.Justify(s.Center), s.PaddingBottom(14)).Children(func() {
			ui.Text("那盏灯从来没有熄过。").Style(s.FontSize(func() float32 { return float32(size.Get()) * 0.22 }), s.FontWeight(s.Semibold), s.TextColor(white), ui.TextShadow(0, 1, 3, s.RGBA(0, 0, 0, 0.9)))
		})
	})
	group("字幕",
		d.pick("首选字幕", v.SubtitleLanguage, []string{"zh-Hans", "zh-Hant", "ja", "off"}, func(v string) string {
			if v == "off" {
				return "关闭"
			}
			return language(v)
		}, func(p *settings.Settings, v string) { p.SubtitleLanguage = v }),
		line("字幕大小", "下次播放时生效", func() {
			ui.Text(func() string { return strconv.Itoa(int(size.Get())) + "%" }).Style(s.TextColor(muted), s.Width(44), s.TextAlign(s.End))
			slider(size, 50, 200, ui.SliderOptions{Step: 5}).Label("字幕大小").Style(s.Width(170)).OnChange(func() {
				d.set(func(p *settings.Settings) { p.SubtitleScale = int(size.Peek()) })
			})
		}))
	group("音轨", d.pick("首选音轨", v.AudioLanguage, []string{"ja", "zh", "en"}, func(v string) string {
		if v == "zh" {
			return "中文"
		}
		return language(v)
	}, func(p *settings.Settings, v string) { p.AudioLanguage = v }))
	d.danmakuSettings()
}
