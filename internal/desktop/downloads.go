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

	"utsuri/internal/app"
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
				// The add action shares the first heading, whichever groups are present.
				plainButton("添加磁力链接…", iconPlus, d.addMagnet).Style(s.Position(s.Absolute), s.Right(0), s.Top(0), s.ZIndex(1))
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
					downloadSection(name, func() int { return len(rows()) }, func() {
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

func downloadSection(name string, count func() int, rows func()) {
	n := ui.NewMemo(count)
	ui.Show(func() bool { return n.Get() > 0 }, func() {
		ui.Column().Style(s.Gap(8), s.MarginBottom(24)).Children(func() {
			ui.Row().Style(s.Height(barHeight), s.AlignSelf(s.Start), s.Gap(8)).Children(func() {
				ui.Text(name).Role(ui.RoleHeading).Style(h2)
				ui.Textf("%d", n).Style(body, s.FontFeatures("tnum"), s.TextColor(muted))
			})
			ui.Column().Style(s.Background(surface), s.Radius(16), s.Padding(0, 16)).Children(func() {
				ui.Column().Style(s.Gap(1)).Dividers(s.Rule{Width: 1, Color: hairline}).Children(rows)
			})
		})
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

func downloadAmount(dl domain.Download) string {
	if dl.State == domain.DownloadDone {
		return dataSize(dl.Size)
	}
	text := dataSize(dl.Done)
	if dl.Size > 0 {
		text += " / " + dataSize(dl.Size)
	}
	return text
}

func downloadRemaining(dl domain.Download) string {
	if dl.State != domain.DownloadRunning || dl.Down <= 0 || dl.Size <= dl.Done {
		return ""
	}
	seconds := 1 + (dl.Size-dl.Done-1)/dl.Down
	if seconds > math.MaxInt64/int64(time.Second) {
		return ""
	}
	return "剩余 " + clock(time.Duration(seconds)*time.Second)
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
	// Finished downloads live in their own keyed list.
	finished := row.Peek().State == domain.DownloadDone
	title := func() string { v := row.Get(); return cmp.Or(v.Title, v.Series, v.Hash) }
	pending := func() bool { return d.downloads.list.Get().pending[row.Get().Hash] }
	amount := func() string {
		size := downloadAmount(row.Get())
		if pending() {
			return "正在入库 · " + size
		}
		return size
	}
	ui.Column().Style(s.Padding(12, 0), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Gap(16)).Children(func() {
			details := func() {
				ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4), s.TextAlign(s.Start)).Children(func() {
					ui.Text(title).Style(strong, s.Width(s.Fill), s.MaxLines(2), s.TextAlign(s.Start)).TooltipTruncated()
					ui.Show(func() bool {
						v := row.Get()
						return v.Series != "" && v.Title != "" && v.Title != v.Series
					}, func() {
						ui.Text(func() string { return row.Get().Series }).Style(small, cut, s.Width(s.Fill), s.TextAlign(s.Start)).TooltipTruncated()
					})
				})
				if finished {
					ui.Text(amount).Style(small, s.FontFeatures("tnum"), s.NoShrink(true))
				}
			}
			if finished {
				ui.ButtonBase().Label(title).Description(amount).Busy(pending).Disabled(func() bool {
					v := row.Get()
					return (v.Subject == 0 || pending()) && d.downloadSeries(v) == 0
				}).OnClick(func() { d.openDownload(row.Peek()) }).Style(
					s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(16), s.Padding(4, 8), s.Margin(-4, -8), s.Radius(8),
					s.Hover(s.Background(wash)), s.Disabled(s.Opacity(1)),
				).Children(details)
			} else {
				details()
			}
			d.downloadActions(row, title)
		})
		if !finished {
			downloadProgress(row)
		}
	})
}

func downloadProgress(row *ui.Store[domain.Download]) {
	ratio := func() float64 {
		v := row.Get()
		if v.Size <= 0 {
			return 0
		}
		return min(1, max(0, float64(v.Done)/float64(v.Size)))
	}
	known := func() bool { return row.Get().Size > 0 }
	ui.Show(known, func() { progress(ratio, 4, washDown).Style(s.Width(s.Fill)) })
	ui.Row().Style(s.Gap(16), s.Height(20), s.FontFeatures("tnum")).Children(func() {
		ui.Show(known, func() {
			ui.Text(func() string {
				v := row.Get()
				if v.Size <= 0 {
					return ""
				}
				// Do not round up to completion while a file is still arriving.
				if v.Done >= v.Size {
					return "100%"
				}
				return fmt.Sprintf("%d%%", min(99, int(100*float64(v.Done)/float64(v.Size))))
			}).Style(strong, s.MinWidth(40), s.NoShrink(true))
		})
		ui.Text(func() string { return downloadAmount(row.Get()) }).Style(small, s.MinWidth(128), s.NoShrink(true))
		ui.Show(func() bool { return row.Get().State == domain.DownloadRunning }, func() {
			ui.Text(func() string { return dataSize(row.Get().Down) + "/s" }).Style(small, s.MinWidth(84), s.NoShrink(true))
			ui.Text(func() string { return downloadRemaining(row.Get()) }).Style(small, s.NoShrink(true))
		})
		ui.Spacer()
		ui.Text(func() string { return downloadState(row.Get()) }).Style(small, s.FontWeight(s.Medium), s.NoShrink(true), s.TextColor(func() s.Color {
			if row.Get().State == domain.DownloadFailed {
				return danger
			}
			return muted
		}))
	})
}

func (d *desk) downloadActions(row *ui.Store[domain.Download], title func() string) {
	ui.Row().Style(s.Gap(4), s.NoShrink(true)).Children(func() {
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
			button(label, dressing{dress: secondary}, func() {
				hash := row.Peek().Hash
				d.try("change download", func(ctx context.Context) error { return act(ctx, hash) }, nil)
			}).Description(title)
		})
		iconButton("在访达中显示", iconFolder, 32, func() {
			v := row.Peek()
			path := v.Folder
			// Until then the files have other names.
			if v.State == domain.DownloadDone && len(v.Files) > 0 && filepath.IsLocal(v.Files[0]) {
				path = filepath.Join(path, v.Files[0])
			}
			d.Reveal(path)
		}).Description(title)
		iconButton("删除", iconTrash, 32, func() { d.removeDownload(row.Peek()) }).Description(title).Style(s.Hover(s.TextColor(danger)))
	})
}

// Only the choice list should shrink when the dialog meets the window edges.
func (d *desk) downloadDialog(p ui.Element, label string, width float32) {
	p.Label(label).Style(s.Width(width), s.Padding(20, 24), s.MaxHeight(func() s.Length {
		return s.Px(d.c.Size().Get().Height - 48)
	}))
}

// Errors share the space beside the buttons, so a failed submit doesn't move them.
func downloadFeedback(msg *ui.Signal[string]) {
	ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() { dialogError(msg) })
}

func (d *desk) removeDownload(dl domain.Download) {
	d.downloads.body = func(m *editDialog, p ui.Element) {
		finished := dl.State == domain.DownloadDone
		title, note := "删除下载？", "未下载完的文件将同时删除"
		if finished {
			title, note = "移除下载记录？", "同时删除的视频无法恢复"
		}
		d.downloadDialog(p, title, 460)
		ui.Text(title).Role(ui.RoleHeading).Style(h2)
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Text(cmp.Or(dl.Title, dl.Series, dl.Hash)).Style(body, s.MaxLines(2)).TooltipTruncated()
			ui.Text(note).Style(small)
		})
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
				drawnButton("删除", dressing{dress: secondary, size: medium36}, func() { remove(false) }).Style(s.TextColor(danger)).Disabled(m.busy.Get)
				cancel.Focus()
			}
		})
	}
	d.downloads.modal.open.Set(true)
}

func (d *desk) addMagnet() {
	d.downloads.body = func(m *editDialog, p ui.Element) {
		d.downloadDialog(p, "添加磁力链接", 500)
		ui.Text("添加磁力链接").Role(ui.RoleHeading).Style(h2)
		link, submit := ui.NewSignal(""), newDownloadSubmit()
		send := func() {
			text := strings.TrimSpace(link.Peek())
			hash, ok := strings.CutPrefix(strings.ToLower(text), "magnet:?xt=urn:btih:")
			hash, _, _ = strings.Cut(hash, "&")
			if !ok || hash == "" || strings.ContainsAny(hash, " \t\n\r") {
				submit.msg.Set("链接无效，请检查磁力链接")
				return
			}
			d.startDownloads(m, submit, downloadBatch{magnet: text})
		}
		in := ui.TextInput(link).OnSubmit(send)
		look(in.Element).Label("磁力链接").Disabled(m.busy.Get).Style(s.Width(s.Fill), s.Focused(s.BorderColor(accent)))
		in.Focus()
		ui.Row().Style(s.Gap(8)).Children(func() {
			downloadFeedback(submit.msg)
			plainButton("取消", nil, m.close).Disabled(m.busy.Get)
			accentButton("添加", nil, send).Disabled(m.busy.Get)
		})
	}
	d.downloads.modal.open.Set(true)
}

type downloadBatch struct {
	sub      domain.Subject
	items    []domain.TorrentRelease
	magnet   string
	plan     *app.DownloadChoices // nil for raw resources
	remember domain.DownloadVersion
	retry    func(map[string]bool) // UI thread, after a partial submission
}

type downloadSubmit struct {
	msg     *ui.Signal[string]
	partial *ui.Signal[bool]
	stop    context.CancelFunc
}

func newDownloadSubmit() *downloadSubmit {
	return &downloadSubmit{msg: ui.NewSignal(""), partial: ui.NewSignal(false)}
}

func (s *downloadSubmit) clear() {
	s.msg.Set("")
	s.partial.Set(false)
}

func (d *desk) releaseCancel(m *editDialog, s *downloadSubmit) {
	ui.Show(s.partial.Get, func() {
		button("查看下载", dressing{dress: link}, func() {
			m.close()
			d.open(route{page: pageDownloads})
		})
	})
	label := func() string {
		if m.busy.Get() {
			return "停止添加"
		}
		return "取消"
	}
	button(label, dressing{dress: secondary, size: medium36}, func() {
		if s.stop != nil {
			s.stop()
		} else {
			m.close()
		}
	})
}

func (d *desk) startDownloads(m *editDialog, submit *downloadSubmit, batch downloadBatch) {
	if m.busy.Peek() || len(batch.items) == 0 && batch.magnet == "" {
		return
	}
	ctx, stop := context.WithCancel(d.ctx)
	submit.stop = stop
	submit.clear()
	m.busy.Set(true)
	finish := func() { stop(); submit.stop = nil; m.busy.Set(false) }
	d.downloadFolder(false, func(folder string, err error) {
		if folder == "" || err != nil || ctx.Err() != nil {
			finish()
			if err != nil {
				submit.msg.Set(failure(err))
			}
			return
		}
		d.run(func(context.Context) func() {
			var first error
			n := 0
			if batch.magnet != "" {
				_, first = d.App.DownloadMagnet(ctx, batch.magnet, folder)
				if first == nil {
					n++
				}
			}
			remaining := make(map[string]bool)
			for _, r := range batch.items {
				if ctx.Err() != nil {
					remaining[r.Hash] = true
					continue
				}
				var err error
				if batch.plan != nil {
					_, err = d.App.DownloadEpisode(ctx, batch.plan, r.Hash, folder)
				} else {
					_, err = d.App.DownloadRelease(ctx, r, batch.sub.ID, batch.sub.Title, folder)
				}
				if err == nil {
					n++
				} else {
					remaining[r.Hash] = true
					if first == nil {
						first = err
					}
				}
			}
			// Accepted tasks survive cancellation. The edition preference
			// follows those tasks; a cancelled folder dialog writes nothing.
			var prefErr error
			if n > 0 && batch.plan != nil {
				prefErr = d.Settings.SaveDownloadVersion(context.WithoutCancel(ctx), batch.sub.ID, batch.remember)
			}
			stopped := ctx.Err() != nil
			return func() {
				finish()
				if prefErr != nil {
					d.fail("无法保存本季版本，请重试")
				}
				if first != nil || len(remaining) > 0 {
					if n > 0 && batch.retry != nil {
						batch.retry(remaining)
						submit.partial.Set(true)
					}
					reason := downloadFailure(domain.CodeOf(first))
					if batch.plan != nil && domain.CodeOf(first) == domain.CodeConflict {
						reason = "剧集或队列已更新，请重新选集"
					}
					if stopped {
						reason = "已停止添加"
					}
					if n > 0 {
						reason = fmt.Sprintf("已添加 %d 项，%d 项未添加 · %s", n, len(remaining), reason)
					}
					submit.msg.Set(reason)
					return
				}
				m.close()
				text := fmt.Sprintf("已添加 %d 个下载", n)
				d.c.AddToast(ui.Toast{ID: text, Title: text, Action: "查看下载", OnAction: func() { d.browse(func() { d.open(route{page: pageDownloads}) }) }, Timeout: undoLife})
			}
		})
	})
}
