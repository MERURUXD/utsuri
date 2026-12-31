package desktop

import (
	"cmp"
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

type downloadList struct {
	items   []domain.Download
	states  map[string]domain.DownloadState
	pending map[string]bool // waiting for or undergoing automatic import
	active  int
}

type downloadImport struct {
	hash       string
	instance   uint64
	attempts   int
	refreshing uint64
	cancel     context.CancelFunc
}

type downloadView struct {
	list      *ui.Signal[*downloadList]
	stop      func()
	once      sync.Once
	modal     *editDialog
	body      func(*editDialog, ui.Element)
	imports   map[string]*downloadImport
	importing *downloadImport
	importSeq atomic.Uint64
}

func (d *desk) watchDownloads() {
	v := &d.downloads
	v.modal = d.dialog(func(m *editDialog, p ui.Element) { v.body(m, p) })
	v.imports = map[string]*downloadImport{}
	ui.Watch(func() domain.DownloadLimits {
		p := d.prefs.Get()
		return domain.DownloadLimits{Active: 3, Upload: int64(p.DownloadUpload) * 1024, Seed: p.DownloadSeed}
	}, func(l, _ domain.DownloadLimits) { d.App.SetDownloadLimits(l) })
	c := d.c
	v.stop = d.App.WatchDownloads(func() {
		if d.ctx.Err() == nil {
			c.Post(d.refreshDownloads)
		}
	})
	c.Post(d.refreshDownloads)
	ui.Watch(func() bool {
		return d.at.Get().page == pageDownloads && d.player.Get() == nil && v.list.Get().active > 0
	}, func(on, _ bool) {
		if !on {
			return
		}
		var cancel func()
		var tick func()
		tick = func() {
			if d.ctx.Err() != nil {
				return
			}
			cancel = c.After(time.Second, tick)
			d.refreshDownloads()
		}
		ui.OnCleanup(func() { cancel() })
		tick()
	})
}

// A read can only cover imports finished before it began. A failed read
// ends the same wait without replacing the last usable library.
func (d *desk) finishDownloadRefresh(through uint64) {
	changed := false
	for _, job := range d.downloads.imports {
		if job.refreshing != 0 && job.refreshing <= through {
			job.refreshing = 0
			changed = true
		}
	}
	if changed {
		d.refreshDownloads()
	}
}

func (d *desk) refreshDownloads() {
	if d.ctx.Err() != nil {
		return
	}
	v := &d.downloads
	old := v.list.Peek()
	next := &downloadList{
		items: d.App.Downloads(), states: map[string]domain.DownloadState{}, pending: map[string]bool{},
	}
	for _, dl := range next.items {
		next.states[dl.Hash] = dl.State
		switch dl.State {
		case domain.DownloadQueued, domain.DownloadFetching, domain.DownloadChecking, domain.DownloadRunning:
			next.active++
		case domain.DownloadDone:
			job := v.imports[dl.Hash]
			if job == nil || job.instance != dl.Instance {
				job = &downloadImport{hash: dl.Hash, instance: dl.Instance}
				v.imports[dl.Hash] = job
			}
			if job == v.importing || job.refreshing != 0 || !dl.Imported && job.attempts < 2 {
				next.pending[dl.Hash] = true
			}
			if old.states != nil && old.states[dl.Hash] != domain.DownloadDone && d.player.Peek() == nil {
				d.say(cmp.Or(dl.Series, dl.Title, "视频") + "下载完成")
			}
		}
	}
	for hash := range v.imports {
		if next.states[hash] != domain.DownloadDone {
			delete(v.imports, hash)
		}
	}
	if job := v.importing; job != nil && v.imports[job.hash] != job {
		job.cancel()
	}
	v.list.Set(next)
	d.importNext(next)
}

func downloadRoot(roots []domain.LibraryRoot, path string) (domain.LibraryRoot, bool) {
	var found domain.LibraryRoot
	for _, root := range roots {
		if rel, err := filepath.Rel(root.Path, path); err == nil && filepath.IsLocal(rel) && len(root.Path) > len(found.Path) {
			found = root
		}
	}
	return found, found.Path != ""
}

func (d *desk) importNext(list *downloadList) {
	v := &d.downloads
	if v.importing != nil {
		return
	}
	for _, dl := range list.items {
		job := v.imports[dl.Hash]
		if !list.pending[dl.Hash] || job.refreshing != 0 {
			continue
		}
		ctx, cancel := context.WithCancel(d.ctx)
		v.importing = job
		job.cancel = cancel
		job.attempts++
		attempt := job.attempts
		d.run(func(context.Context) func() {
			defer cancel()
			d.scans.Lock()
			defer d.scans.Unlock()
			roots, err := d.App.Roots(ctx)
			root, ok := downloadRoot(roots, dl.Folder)
			offline := !ok && err == nil
			var importedTitle string
			var importedEp float64
			var importedFollow bool
			if err == nil && ok {
				report, e := d.scanRoot(ctx, root)
				offline, err = report.Offline, e
				if err == nil && !offline {
					err = d.App.ImportDownload(ctx, dl)
					if err == nil && d.App.FollowsAvailable() {
						if follows, ferr := d.App.Follows(ctx); ferr == nil {
							importedTitle, importedEp, importedFollow = followForDownload(follows, dl)
						}
					}
				}
			}
			return func() {
				v.importing = nil
				job.cancel = nil
				d.scan.Set(nil)
				if err == nil {
					// Offline roots wait until the next launch.
					job.attempts = 2
					if !offline {
						job.refreshing = v.importSeq.Add(1)
					}
				}
				// A scan may have changed the library even if the user only
				// removed the download record. Recheck ownership before notifying.
				d.reload()
				d.refreshDownloads()
				if v.imports[dl.Hash] != job {
					return
				}
				if importedFollow {
					d.notify("follow-imported-"+dl.Hash, followEpisodeText(importedTitle, importedEp, "已入库"), "")
				}
				if err != nil && !offline {
					d.Logger.Warn("import download", "code", domain.CodeOf(err))
					if attempt == 2 {
						d.fail("未能导入番剧，请重新扫描")
					}
				}
				if ok && !offline {
					d.syncMetadata(false)
				}
			}
		})
		return
	}
}

// Check the catalog, since a folder may have been removed since the last reload.
func (d *desk) downloadFolder(choose bool, then func(string, error)) {
	path := d.prefs.Peek().DownloadFolder
	d.run(func(ctx context.Context) func() {
		roots, err := d.App.Roots(ctx)
		return func() {
			if err != nil {
				then("", err)
				return
			}
			if _, ok := downloadRoot(roots, path); choose || path == "" || !ok {
				path = d.PickFolder()
				if path == "" {
					then("", nil)
					return
				}
			}
			save := func() {
				if path != d.prefs.Peek().DownloadFolder {
					d.set(func(p *settings.Settings) { p.DownloadFolder = path })
					if d.prefs.Peek().DownloadFolder != path {
						then("", nil)
						return
					}
				}
				then(path, nil)
			}
			if _, ok := downloadRoot(roots, path); ok {
				save()
				return
			}
			d.run(func(ctx context.Context) func() {
				_, err := d.App.AddRoot(ctx, path)
				return func() {
					if err != nil {
						then("", err)
						return
					}
					d.reload()
					save()
				}
			})
		}
	})
}
