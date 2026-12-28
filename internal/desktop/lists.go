package desktop

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

const columnW = 860

// column is a page that is read from top to bottom.
func (d *desk) column(name string, fn func()) {
	ui.ScrollView().TrackScroll(d.scroll(name)).Style(cover).Children(func() {
		ui.Column().Style(s.PaddingLeft(d.edge), s.PaddingRight(edge), s.PaddingTop(pageTop+2), s.PaddingBottom(48)).Children(func() {
			ui.Column().Style(s.MaxWidth(columnW), s.Width(s.Fill)).Children(func() {
				fn()
			})
		})
	})
}

func (d *desk) historyPage() {
	ui.DynamicOn(func() int {
		switch v := d.shelf.Get(); {
		case v == nil:
			return 0
		case len(v.history) == 0:
			return 1
		}
		return 2
	}, func(n int) {
		switch n {
		case 1:
			d.blankPage(blank{duo(duoClock, 48), "没有观看记录", "", nil})
		case 2:
			d.column("history", d.historyRows)
		}
	})
}

type historyRow struct {
	id   domain.HistoryID // 0 for a day's name
	day  string
	item domain.HistoryItem
}

func (d *desk) historyRows() {
	rows := func() []historyRow {
		var out []historyRow
		now, day := time.Now(), ""
		for _, h := range d.shelf.Get().history {
			if n := dayName(now, h.History.StartedAt); n != day {
				day = n
				out = append(out, historyRow{day: day})
			}
			out = append(out, historyRow{h.History.ID, day, h})
		}
		return out
	}
	type key struct {
		id  domain.HistoryID
		day string
	}
	ui.For(rows, func(r historyRow) key {
		if r.id != 0 {
			return key{id: r.id}
		}
		return key{day: r.day}
	}, func(r historyRow) {
		if r.id == 0 {
			ui.Text(r.day).Role(ui.RoleHeading).Style(h3, s.Padding(16, 0, 8, 0), settle)
			return
		}
		h := r.item
		name, sub := h.Name, "待确认"
		look := tone(0)
		if h.Series != nil {
			name, sub, look = h.Series.Title, "", toneOf(h.Series.ID)
			if h.Episode != nil {
				sub = episodeName(*h.Episode)
			}
		}
		key := stillKey{h.History.AssetID, look}
		row := ui.Row().Group().Style(s.Height(74), s.Padding(0, 10, 0, 8), s.Gap(14), s.Radius(12), settle, s.Hover(s.Background(surface)))
		row.Children(func() {
			ui.ButtonBase().Label("播放 "+name).OnClick(func() {
				r := app.PlayRequest{}
				if h.Episode != nil {
					r.EpisodeID = h.Episode.ID
					d.play(r, key)
					return
				}
				d.playAsset(h.History.AssetID, key)
			}).Style(s.Width(100), s.Height(56), s.NoShrink(true)).Children(func() {
				sleeve(look, 100, 56, numeral(h.Episode)).Style(cover, s.Radius(8), carry(key, false))
				ui.Row().PassThrough(true).Style(cover, center, s.Opacity(0), s.GroupHover(s.Opacity(1)), ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: hoverTime}})).Children(func() {
					ui.Row().Style(center, s.Size(s.Px(28)), s.Radius(8), s.Background(white), s.TextColor(onWhite)).Children(func() { glyph(iconPlay, 14) })
				})
			})
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
				ui.Text(name).Style(strong, cut)
				ui.Text(sub).Style(small, cut)
			})
			ui.Text(spent(h.History.Played)).Style(s.FontSize(13), s.TextColor(muted), s.NoShrink(true))
			ui.Text(h.History.StartedAt.Local().Format("15:04")).Style(s.FontSize(13), s.TextColor(muted), s.Width(44), s.NoShrink(true), s.TextAlign(s.End))
			iconButton("删除记录", iconTrash, 32, func() {
				d.change("delete history", func(ctx context.Context) error { return d.App.DeleteHistory(ctx, r.id) })
			}).Style(s.TextColor(muted))
		})
	})
}

// playAsset plays a file that belongs to no episode.
func (d *desk) playAsset(id domain.AssetID, key any) {
	d.run(func(ctx context.Context) func() {
		a, err := d.App.AssetByID(ctx, id)
		return func() {
			switch {
			case err != nil:
				d.fail(failure(err))
			case a.Path == "":
				d.fail("找不到文件，请检查硬盘是否连接")
			default:
				d.play(app.PlayRequest{Path: a.Path}, key)
			}
		}
	})
}

func (d *desk) pendingPage() {
	ui.DynamicOn(func() int {
		if v := d.shelf.Get(); v != nil {
			return min(1, len(v.pending))
		}
		return -1
	}, func(n int) {
		switch n {
		case 0:
			d.blankPage(blank{duo(duoCheck, 48), "没有待确认的文件", "", nil})
		case 1:
			d.column("pending", func() {
				ui.Column().Style(s.Gap(14)).Children(func() {
					ui.For(func() []domain.AssetView { return d.shelf.Get().pending }, func(a domain.AssetView) domain.AssetID { return a.Asset.ID }, d.confirm)
				})
			})
		}
	})
}

func (d *desk) confirm(a domain.AssetView) {
	title, season, number := ui.NewSignal(""), ui.NewSignal("1"), ui.NewSignal("")
	kind := ui.NewSignal(string(domain.EpisodeRegular))
	guess := ui.NewSignal("正在识别…")
	if a.Path != "" {
		d.run(func(ctx context.Context) func() {
			v, err := d.App.Inspect(ctx, a.Path)
			return func() {
				p := v.Parsed
				if err != nil || p.Title == "" && len(p.Episodes) == 0 {
					guess.Set("未识别")
					return
				}
				title.Set(p.Title)
				if p.Season != nil {
					season.Set(strconv.Itoa(*p.Season))
				}
				if p.Kind != "" {
					kind.Set(string(p.Kind))
				}
				n := ""
				if len(p.Episodes) > 0 {
					number.Set(strconv.FormatFloat(p.Episodes[0], 'f', -1, 64))
					n = "第 " + number.Peek() + " 集"
				}
				switch {
				case p.Title == "":
					guess.Set("可能是" + n + "，未识别番名")
				case n == "":
					guess.Set("可能是“" + p.Title + "”，未识别集数")
				default:
					guess.Set("可能是“" + p.Title + "”" + n)
				}
			}
		})
	} else {
		guess.Set(d.missingWord())
	}
	names := func() []string {
		var out []string
		for _, c := range d.shelf.Get().cards {
			out = append(out, c.Series.Title)
		}
		return out
	}
	send := func() {
		n, err := strconv.ParseFloat(strings.TrimSpace(number.Peek()), 64)
		name := strings.TrimSpace(title.Peek())
		if name == "" || err != nil || !(n >= 0 && n < 1e5) {
			d.say("请填写番名和集数")
			return
		}
		var in *int
		if text := strings.TrimSpace(season.Peek()); text != "" {
			v, err := strconv.Atoi(text)
			if err != nil || v < 0 || v > 999 {
				d.say("季只能填数字，可以留空")
				return
			}
			in = &v
		}
		e := domain.Episode{Number: &n, Kind: domain.EpisodeKind(kind.Peek())}
		d.change("assign", func(ctx context.Context) error { return d.App.AssignByTitle(ctx, a.Asset.ID, name, e, in) })
	}
	label := func(text string, w float32, in func() ui.Element) {
		ui.Row().Style(s.Gap(8), s.When(w == 0, s.Grow(1), s.MinWidth(200))).Children(func() {
			ui.Text(text).Style(s.FontSize(13), s.TextColor(muted), s.NoShrink(true))
			look(in()).Label(text).Style(s.When(w == 0, s.Grow(1), s.MinWidth(0)), s.When(w > 0, s.Width(w)))
		})
	}
	ui.Column().Style(s.Background(surface), s.Radius(16), s.Padding(18, 20), s.Gap(14), s.Shadow(rest), settle).Children(func() {
		ui.Row().Style(s.Gap(14)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Text(a.Asset.OriginalName).Tooltip(home(a.Path)).Style(strong, cut)
				ui.Text(guess.Get).Style(s.FontSize(13), s.TextColor(muted))
			})
			plainButton("直接播放", iconPlay, func() { d.play(app.PlayRequest{Path: a.Path}, heroKey{}) }).Disabled(a.Path == "")
		})
		ui.Row().Style(s.Gap(16), s.Wrap(true)).Children(func() {
			label("番剧", 0, func() ui.Element { return ui.Autocomplete(title, names).OnSubmit(send).Element })
			label("季", 56, func() ui.Element { return ui.TextInput(season).OnSubmit(send).Element })
			label("集", 64, func() ui.Element { return ui.TextInput(number).OnSubmit(send).Element })
			ui.SelectNamed(kind, []string{string(domain.EpisodeRegular), string(domain.EpisodeMovie), string(domain.EpisodeSpecial), string(domain.EpisodeOVA), string(domain.EpisodeOpening), string(domain.EpisodeEnding), string(domain.EpisodeOther)}, kindName).Label("类型").Style(s.Height(barHeight), s.Radius(10))
			accentButton("确认", nil, send)
		})
	})
}

func kindName(v string) string {
	switch domain.EpisodeKind(v) {
	case domain.EpisodeMovie:
		return "剧场版"
	case domain.EpisodeSpecial:
		return "特别篇"
	case domain.EpisodeOVA:
		return "OVA"
	case domain.EpisodeOpening:
		return "无字幕片头"
	case domain.EpisodeEnding:
		return "无字幕片尾"
	case domain.EpisodeOther:
		return "其他"
	}
	return "正片"
}

func (d *desk) foldersPage() {
	ui.DynamicOn(func() int {
		if v := d.shelf.Get(); v != nil {
			return min(1, len(v.roots))
		}
		return -1
	}, func(n int) {
		switch n {
		case 0:
			d.addFirst()
		case 1:
			d.column("folders", func() {
				ui.Column().Style(s.Gap(12)).Children(func() {
					ui.For(func() []domain.LibraryRoot { return d.shelf.Get().roots }, func(r domain.LibraryRoot) domain.RootID { return r.ID }, d.folder)
				})
			})
		}
	})
}

func (d *desk) folder(r domain.LibraryRoot) {
	ask := ui.NewSignal(false)
	name := filepath.Base(r.Path)
	scanning := func() bool { v := d.scan.Get(); return v != nil && v.root.ID == r.ID }
	ui.Row().Style(s.MinHeight(88), s.Padding(14, 16, 14, 20), s.Gap(16), s.Background(surface), s.Radius(16), s.Shadow(rest), settle).Children(func() {
		icon := iconFolder
		if !r.Online {
			icon = iconUnplugged
		}
		glyph(icon, 26).Style(s.TextColor(accent))
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(name).Style(h3, cut)
			ui.Text(home(r.Path)).Style(small, cut)
			ui.Text(func() string {
				if v := d.scan.Get(); v != nil && v.root.ID == r.ID {
					return fmt.Sprintf("正在扫描，已处理 %d / 已发现 %d", v.done, v.discovered)
				}
				if !r.Online {
					return "硬盘未连接"
				}
				t := d.shelf.Get().totals[r.ID]
				text := plural(t.series, "部，") + plural(t.files, "个文件")
				if t.pending > 0 {
					text += "，" + plural(t.pending, "个待确认")
				}
				return text
			}).Style(s.FontSize(13), s.TextColor(ink), s.FixedLineHeight(20))
			ui.Show(scanning, func() { progress(d.scanned, 3, wash).Style(s.MarginTop(6), fade) })
		})
		plainButton("重新扫描", iconRefresh, func() { d.scanRoots([]domain.LibraryRoot{r}) }).Disabled(func() bool { return d.scan.Get() != nil })
		plainButton("移除", nil, func() { ask.Set(true) }).Disabled(scanning)
		ui.AlertDialog(ask, "移除“"+name+"”？", "不会删除文件",
			ui.AlertButton{Label: "取消"},
			ui.AlertButton{Label: "移除", Destructive: true, OnClick: func() {
				d.change("remove folder", func(ctx context.Context) error { return d.App.RemoveRoot(ctx, r.ID) })
			}})
	})
}
