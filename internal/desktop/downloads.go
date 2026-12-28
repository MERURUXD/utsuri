package desktop

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
)

func (d *desk) downloadsPage() {
	if d.App.DownloadsAvailable() {
		ui.DynamicOn(func() bool {
			return len(d.downloads.list.Get().items) == 0 && (!d.App.FollowsAvailable() || len(d.follows.list.Get().items) == 0)
		}, func(empty bool) {
			if empty {
				d.blankPage(blank{duo(duoDownload, 48), "暂无下载", "", func() { accentButton("添加磁力链接…", iconPlus, d.addMagnet) }})
				return
			}
			d.column("downloads", func() {
				ui.Row().Style(s.Justify(s.End)).Children(func() { button("添加磁力链接…", dressing{dress: ghost, icon: iconPlus}, d.addMagnet) })
				d.followsSection()
				for i, name := range []string{"正在下载", "已完成"} {
					rows := func() []domain.Download {
						var out []domain.Download
						for _, dl := range d.downloads.list.Get().items {
							if (dl.State == domain.DownloadDone) == (i == 1) {
								out = append(out, dl)
							}
						}
						return out
					}
					ui.Show(func() bool { return len(rows()) > 0 }, func() {
						ui.Text(name).Role(ui.RoleHeading).Style(h3, s.Margin(16, 0, 8, 0))
						ui.ForStore(rows, func(dl domain.Download) string { return dl.Hash }, d.downloadRow)
					})
				}
			})
		})
		return
	}
	type state struct{ known, roots, busy bool }
	ui.DynamicOn(func() state {
		v := d.shelf.Get()
		return state{v != nil, v != nil && len(v.roots) > 0, d.scan.Get() != nil}
	}, func(st state) {
		switch {
		case !st.known:
		case !st.roots:
			d.blankPage(blank{duo(duoDownload, 48), "暂不支持下载", "添加已有番剧的文件夹即可观看", func() {
				accentButton("添加文件夹", iconPlus, func() { d.addFolder(d.PickFolder()) })
			}})
		default:
			d.blankPage(blank{duo(duoDownload, 48), "暂不支持下载", "把番剧放进媒体库文件夹，再重新扫描", func() {
				accentButton("重新扫描", iconRefresh, d.rescan).Disabled(st.busy)
				plainButton("管理文件夹", iconFolders, func() { d.open(route{page: pageFolders}) })
			}})
		}
	})
}

func dataSize(n int64) string {
	v := float64(n)
	for _, unit := range []string{"B", "KB", "MB", "GB", "TB"} {
		if v < 1024 || unit == "TB" {
			return number(math.Round(v*10)/10) + " " + unit
		}
		v /= 1024
	}
	return ""
}

func downloadState(dl domain.Download) string {
	switch dl.State {
	case domain.DownloadQueued:
		return "等待中"
	case domain.DownloadFetching:
		return "获取信息"
	case domain.DownloadChecking:
		return "检查文件"
	case domain.DownloadPaused:
		return "已暂停"
	case domain.DownloadFailed:
		switch dl.Code { // here they are about the disk, not the source
		case domain.CodeConflict:
			return "已有同名文件，请移走后重试"
		case domain.CodeUnavailable:
			return "无法写入，请检查硬盘连接和空间"
		}
		return downloadFailure(dl.Code)
	case domain.DownloadDone:
		return "已完成"
	}
	return "正在下载"
}

func downloadFailure(code domain.Code) string {
	switch code {
	case domain.CodeConflict:
		return "已在下载列表中，请查看下载"
	case domain.CodeInvalidArgument:
		return "资源无效，请更换资源"
	case domain.CodeTimeout:
		return "连接超时，请重试"
	case domain.CodeUnavailable:
		return "资源不可用，请重试"
	case domain.CodeOpenFailed:
		return "无法打开文件，请检查下载位置"
	case domain.CodeNotFound:
		return "找不到文件，请检查下载位置"
	case domain.CodeUnsupported:
		return "不支持此资源，请更换资源"
	}
	return "下载失败，请重试"
}

func downloadStats(dl domain.Download) string {
	if dl.State == domain.DownloadDone {
		return dataSize(dl.Size)
	}
	text := dataSize(dl.Done)
	if dl.Size > 0 {
		text += " / " + dataSize(dl.Size)
	}
	if dl.State == domain.DownloadRunning {
		text += "　" + dataSize(dl.Down) + "/s"
		if dl.Down > 0 && dl.Size > dl.Done {
			seconds := 1 + (dl.Size-dl.Done-1)/dl.Down
			if seconds <= math.MaxInt64/int64(time.Second) {
				text += "　剩余 " + clock(time.Duration(seconds)*time.Second)
			}
		}
	}
	return text
}

func (d *desk) downloadSeries(dl domain.Download) domain.SeriesID {
	v := d.shelf.Get()
	if v == nil {
		return 0
	}
	for _, f := range dl.Files {
		if filepath.IsLocal(f) {
			if id := v.paths[filepath.Join(dl.Folder, f)]; id != 0 {
				return id
			}
		}
	}
	return 0
}

func (d *desk) openDownload(v domain.Download) {
	if id := d.downloadSeries(v); id != 0 {
		d.openSeries(id, "")
		return
	}
	d.run(func(ctx context.Context) func() {
		ids, err := d.App.SeriesOfSubjects(ctx, []int{v.Subject})
		return func() {
			if d.at.Peek().page != pageDownloads || d.player.Peek() != nil {
				return
			}
			if err != nil {
				d.fail(failure(err))
				return
			}
			if id := ids[v.Subject]; id != 0 {
				d.openSeries(id, "")
			} else {
				d.fail("找不到番剧，请重新扫描")
			}
		}
	})
}

func (d *desk) downloadRow(row *ui.Store[domain.Download]) {
	dl := row.Peek()
	ui.Column().Style(s.Background(surface), s.Radius(14), s.Padding(12, 14), s.MarginBottom(8), s.Gap(8)).Children(func() {
		var head ui.Element
		if dl.State == domain.DownloadDone {
			head = ui.ButtonBase().Label(cmp.Or(dl.Title, dl.Series, dl.Hash)).Disabled(func() bool { return row.Get().Subject == 0 && d.downloadSeries(row.Get()) == 0 }).OnClick(func() {
				d.openDownload(row.Peek())
			}).Style(s.Direction(s.Vertical), s.Align(s.Start), s.TextAlign(s.Start), s.Radius(8), s.Hover(s.Background(wash)), s.Disabled(s.Opacity(1)))
		} else {
			head = ui.Column()
		}
		head.Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Text(func() string { v := row.Get(); return cmp.Or(v.Title, v.Series, v.Hash) }).Style(strong, s.Width(s.Fill), s.MaxLines(2), s.TextAlign(s.Start)).TooltipTruncated()
			ui.Show(func() bool { v := row.Get(); return v.Series != "" && v.Title != "" && v.Title != v.Series }, func() {
				ui.Text(func() string { return row.Get().Series }).Style(small, cut, s.Width(s.Fill), s.TextAlign(s.Start)).TooltipTruncated()
			})
			ui.Show(func() bool { return row.Get().State != domain.DownloadDone }, func() {
				progress(func() float64 {
					v := row.Get()
					if v.Size <= 0 {
						return 0
					}
					return min(1, float64(v.Done)/float64(v.Size))
				}, 5, washDown).Style(s.Width(s.Fill))
			})
			ui.Text(func() string { return downloadStats(row.Get()) }).Style(small, s.FontFeatures("tnum"))
		})
		ui.Row().Style(s.Gap(4)).Children(func() {
			ui.Text(func() string {
				if v := row.Get(); v.State != domain.DownloadDone { // the heading says it
					return downloadState(v)
				}
				return ""
			}).Style(small, s.Grow(1), s.MinWidth(0), s.TextColor(func() s.Color {
				if row.Get().State == domain.DownloadFailed {
					return danger
				}
				return muted
			}))
			ui.DynamicOn(func() domain.DownloadState { return row.Get().State }, func(st domain.DownloadState) {
				if st == domain.DownloadDone {
					return
				}
				label, act := "暂停", d.App.PauseDownload
				if st == domain.DownloadPaused {
					label, act = "继续", d.App.ResumeDownload
				}
				if st == domain.DownloadFailed {
					label, act = "重试", d.App.ResumeDownload
				}
				button(label, dressing{dress: secondary}, func() { d.try("change download", func(ctx context.Context) error { return act(ctx, dl.Hash) }, nil) })
			})
			button("在访达中显示", dressing{dress: ghost}, func() {
				v := row.Peek()
				path := v.Folder
				// Until then the files have other names.
				if v.State == domain.DownloadDone && len(v.Files) > 0 && filepath.IsLocal(v.Files[0]) {
					path = filepath.Join(path, v.Files[0])
				}
				d.Reveal(path)
			})
			button("删除", dressing{dress: ghost}, func() { d.removeDownload(row.Peek()) })
		})
	})
}

func (d *desk) removeDownload(dl domain.Download) {
	d.downloads.body = func(m *editDialog, p ui.Element) {
		finished := dl.State == domain.DownloadDone
		title, note := "删除下载？", "未下载完的文件将同时删除"
		if finished {
			title, note = "移除下载记录？", "同时删除的视频无法恢复"
		}
		p.Label(title).Style(s.Width(460))
		ui.Text(title).Role(ui.RoleHeading).Style(h3)
		ui.Text(cmp.Or(dl.Title, dl.Series, dl.Hash)).Style(s.MaxLines(2)).TooltipTruncated()
		ui.Text(note).Style(small)
		remove := func(files bool) {
			if m.busy.Peek() {
				return
			}
			m.busy.Set(true)
			d.run(func(ctx context.Context) func() {
				err := d.App.RemoveDownload(ctx, dl.Hash, files)
				return func() {
					m.busy.Set(false)
					m.close()
					if err != nil {
						d.fail("删除失败，请重试")
						return
					}
					if files {
						if v := d.shelf.Peek(); v != nil {
							if root, ok := downloadRoot(v.roots, dl.Folder); ok {
								d.scanRoots([]domain.LibraryRoot{root})
							}
						}
					}
				}
			})
		}
		ui.Row().Style(s.Gap(8)).Children(func() {
			if finished {
				button("同时删除视频", dressing{dress: ghost}, func() { remove(true) }).Style(s.TextColor(danger)).Disabled(m.busy.Get)
			}
			ui.Spacer()
			cancel := plainButton("取消", nil, m.close).Disabled(m.busy.Get)
			if finished {
				accentButton("仅移除记录", nil, func() { remove(false) }).Disabled(m.busy.Get).Focus()
			} else {
				plainButton("删除", nil, func() { remove(false) }).Style(s.TextColor(danger)).Disabled(m.busy.Get)
				cancel.Focus()
			}
		})
	}
	d.downloads.modal.open.Set(true)
}

func (d *desk) addMagnet() {
	d.downloads.body = func(m *editDialog, p ui.Element) {
		p.Label("添加磁力链接").Style(s.Width(500))
		ui.Text("添加磁力链接").Role(ui.RoleHeading).Style(h3)
		link, msg := ui.NewSignal(""), ui.NewSignal("")
		send := func() {
			text := strings.TrimSpace(link.Peek())
			hash, ok := strings.CutPrefix(strings.ToLower(text), "magnet:?xt=urn:btih:")
			hash, _, _ = strings.Cut(hash, "&")
			if !ok || hash == "" || strings.ContainsAny(hash, " \t\n\r") {
				msg.Set("链接无效，请检查磁力链接")
				return
			}
			d.startDownloads(m, msg, domain.Subject{}, nil, text)
		}
		in := ui.TextInput(link).OnSubmit(send)
		look(in.Element).Label("磁力链接").Disabled(m.busy.Get).Style(s.Width(s.Fill), s.Focused(s.BorderColor(accent)))
		in.Focus()
		dialogError(msg)
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			plainButton("取消", nil, m.close).Disabled(m.busy.Get)
			accentButton("添加", nil, send).Disabled(m.busy.Get)
		})
	}
	d.downloads.modal.open.Set(true)
}

func (d *desk) startDownloads(m *editDialog, msg *ui.Signal[string], sub domain.Subject, items []domain.TorrentRelease, magnet string) {
	if m.busy.Peek() || len(items) == 0 && magnet == "" {
		return
	}
	m.busy.Set(true)
	msg.Set("")
	d.downloadFolder(false, func(folder string, err error) {
		if folder == "" || err != nil {
			m.busy.Set(false)
			if err != nil {
				msg.Set(failure(err))
			}
			return
		}
		d.run(func(ctx context.Context) func() {
			var first error
			n := 0
			if magnet != "" {
				_, first = d.App.DownloadMagnet(ctx, magnet, folder)
				if first == nil {
					n++
				}
			}
			for _, r := range items {
				if ctx.Err() != nil {
					return nil
				}
				if _, err := d.App.DownloadRelease(ctx, r, sub.ID, sub.Title, folder); err == nil {
					n++
				} else if first == nil {
					first = err
				}
			}
			return func() {
				m.busy.Set(false)
				if n == 0 {
					msg.Set(downloadFailure(domain.CodeOf(first)))
					return
				}
				m.close()
				text := fmt.Sprintf("已添加 %d 个下载", n)
				if first != nil {
					d.fail(downloadFailure(domain.CodeOf(first)))
				}
				d.c.AddToast(ui.Toast{ID: text, Title: text, Action: "查看下载", OnAction: func() { d.browse(func() { d.open(route{page: pageDownloads}) }) }, Timeout: undoLife})
			}
		})
	})
}
