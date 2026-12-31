package desktop

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"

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

// Ignore source timestamps and progress in the form key. A concurrent
// scan can refresh either while the user is typing into the same file.
type pendingFile struct {
	id         domain.AssetID
	name, path string
}

func (d *desk) pendingFiles() []pendingFile {
	shelf := d.shelf.Get()
	if shelf == nil {
		return nil
	}
	files := make([]pendingFile, 0, len(shelf.pending))
	for _, a := range shelf.pending {
		files = append(files, pendingFile{a.Asset.ID, a.Asset.OriginalName, a.Path})
	}
	return files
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
					ui.For(d.pendingFiles, func(a pendingFile) domain.AssetID { return a.id }, d.confirm)
				})
			})
		}
	})
}

func (d *desk) confirm(a pendingFile) {
	initial := struct{ title, season, number, kind string }{season: "1", kind: string(domain.EpisodeRegular)}
	form := newAssignForm(initial.title, initial.season, initial.number, domain.EpisodeKind(initial.kind))
	busy := ui.NewSignal(false)
	guess := ui.NewSignal("正在识别…")
	if a.path != "" {
		d.run(func(ctx context.Context) func() {
			v, err := d.App.Inspect(ctx, a.path)
			return func() {
				p := v.Parsed
				if err != nil || p.Title == "" && len(p.Episodes) == 0 {
					guess.Set("未识别")
					return
				}
				// Reading can take longer than typing: what the user changed stays.
				fill := func(field *ui.Signal[string], was, v string) {
					if v != "" && field.Peek() == was {
						field.Set(v)
					}
				}
				fill(form.title, initial.title, p.Title)
				if p.Season != nil {
					fill(form.season, initial.season, strconv.Itoa(*p.Season))
				}
				fill(form.kind, initial.kind, string(p.Kind))
				n := ""
				if len(p.Episodes) > 0 {
					v := strconv.FormatFloat(p.Episodes[0], 'f', -1, 64)
					fill(form.number, initial.number, v)
					n = "第 " + v + " 集"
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
	send := func() {
		if busy.Peek() {
			return
		}
		target, msg := form.validate()
		if msg != "" {
			d.say(msg)
			return
		}
		busy.Set(true)
		d.run(func(ctx context.Context) func() {
			err := d.App.AssignByTitle(ctx, a.id, target.title, target.episode, target.season)
			return func() {
				busy.Set(false)
				if err != nil {
					d.Logger.Error("assign", "error", err)
					d.fail(failure(err))
					return
				}
				d.reload()
			}
		})
	}
	ui.Column().Style(s.Background(surface), s.Radius(16), s.Padding(18, 20), s.Gap(14), s.Shadow(rest), settle).Children(func() {
		ui.Row().Style(s.Gap(14)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Text(a.name).Tooltip(home(a.path)).Style(strong, cut)
				ui.Text(guess.Get).Style(s.FontSize(13), s.TextColor(muted))
			})
			plainButton("直接播放", iconPlay, func() { d.play(app.PlayRequest{Path: a.path}, heroKey{}) }).Disabled(a.path == "")
		})
		ui.Row().Style(s.Gap(16), s.Wrap(true)).Children(func() {
			d.assignTitleField(form, send)
			assignDetailFields(form, send)
			accentButton("确认", nil, send).Disabled(busy.Get)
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
	case domain.EpisodeOAD:
		return "OAD"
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
