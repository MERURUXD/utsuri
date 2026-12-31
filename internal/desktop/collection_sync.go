package desktop

import (
	"context"
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

// The worker also collects local watch changes while signed out.
func (d *desk) watchCollections() {
	a, ctx, c := d.App, d.ctx, d.c
	changes := ui.NewSignal(0)
	d.jobs.Go(func() {
		a.RunCollectionSync(ctx, func() {
			c.Post(func() {
				if ctx.Err() == nil {
					changes.Set(changes.Peek() + 1)
				}
			})
		})
	})
	ui.Watch(func() int { return d.account.Get().me.ID }, func(id, previous int) {
		if id == previous {
			return
		}
		d.loads = &guard{}
		d.savingCollection = nil
		d.shelf.Set(nil)
		d.collection.Set(nil)
		d.showHidden.Set(false)
		d.front.ahead.Set(nil)
		d.follows.list.Set(&followList{})
		clear(d.details)
		d.trail = slices.DeleteFunc(d.trail, func(r route) bool { return r.fromLibrary })
		d.back.Set(len(d.trail))
		if d.at.Peek().fromLibrary {
			d.goBack()
		}
		d.reloadCollections()
	})

	// A sync may have lost the login. Defer the check during an explicit
	// account operation, and discard a check overtaken by the next one.
	handled := 0
	ui.Watch(func() int {
		if v := d.account.Get(); v.waiting || v.busy {
			return 0
		}
		return changes.Get()
	}, func(n, _ int) {
		if n <= handled {
			return
		}
		check, cancel := context.WithCancel(ctx)
		ui.OnCleanup(cancel)
		d.run(func(context.Context) func() {
			me, _, err := a.Account(check)
			return func() {
				if check.Err() != nil || a != d.App {
					return
				}
				handled = n
				if err != nil {
					d.Logger.Warn("read sync account", "code", domain.CodeOf(err))
					return
				}
				if me.ID != d.account.Peek().me.ID {
					d.account.Set(accountView{me: me})
					d.completeAccount(me)
					return
				}
				d.reloadCollections()
				d.refreshSyncSettings()
			}
		})
	})
}

func (d *desk) reloadCollections() {
	d.reload()
	if d.App.FollowsAvailable() {
		d.scheduleFollowReload()
	}
}

func (d *desk) refreshSyncSettings() {
	d.syncRevision.Set(d.syncRevision.Peek() + 1)
}

func (d *desk) collectionSettings() {
	type key struct{ owner, revision int }
	type result struct {
		options               domain.SyncOptions
		preview               domain.ImportPreview
		failed, previewFailed bool
		revision              int
	}
	state := ui.NewSignal[*result](nil)
	ui.Watch(func() key { return key{d.account.Get().me.ID, d.syncRevision.Get()} }, func(k, old key) {
		if old.owner != k.owner {
			state.Set(nil)
		}
		ctx, cancel := context.WithCancel(app.ForAccount(d.ctx, k.owner))
		ui.OnCleanup(cancel)
		d.run(func(context.Context) func() {
			options, err := d.App.SyncOptions(ctx)
			v := &result{options: options, failed: err != nil, revision: k.revision}
			if err == nil && k.owner != 0 && !options.Disabled {
				v.preview, err = d.App.ImportPreview(ctx)
				v.previewFailed = err != nil
			}
			return func() {
				if ctx.Err() != nil || d.account.Peek().me.ID != k.owner {
					return
				}
				if err != nil {
					d.Logger.Warn("read sync settings", "code", domain.CodeOf(err))
				}
				state.Set(v)
			}
		})
	})
	ui.DynamicOn(state.Get, func(v *result) {
		if v == nil {
			return
		}
		if v.failed {
			group("收藏", line("无法读取同步设置", "", func() { plainButton("重试", nil, d.refreshSyncSettings) }))
			return
		}
		o := v.options
		locked := func() bool {
			a := d.account.Get()
			return d.syncBusy.Get() || d.syncRevision.Get() != v.revision || a.busy || a.waiting
		}
		flag := func(label, note string, on, disabled bool, change func(*domain.SyncOptions, bool)) func() {
			return line(label, note, func() {
				checked := ui.NewSignal(on)
				toggle(checked, label).Disabled(func() bool {
					return locked() || disabled
				}).OnChange(func() {
					next := o
					change(&next, checked.Peek())
					d.saveSyncChange(func(ctx context.Context) error { return d.App.SetSyncOptions(ctx, next) })
				})
			})
		}
		auto := flag("观看时自动收藏", "", !o.NoAutoCollect, false, func(p *domain.SyncOptions, on bool) { p.NoAutoCollect = !on })
		if !d.App.AccountAvailable() || d.account.Peek().me.ID == 0 {
			group("收藏", auto)
			return
		}
		group("收藏",
			flag("同步到 Bangumi", "同步收藏、评分和观看进度", !o.Disabled, false, func(p *domain.SyncOptions, on bool) { p.Disabled = !on }),
			auto,
			flag("公开自动收藏", "", o.Public, o.Disabled || o.NoAutoCollect, func(p *domain.SyncOptions, on bool) { p.Public = on }))
		if v.previewFailed {
			group("本机记录", line("无法读取本机记录", "", func() { plainButton("重试", nil, d.refreshSyncSettings).Disabled(locked) }))
			return
		}
		p := v.preview
		if p.Account != 0 && p.Account == d.account.Peek().me.ID && (p.Subjects > 0 || p.Ratings > 0 || p.Episodes > 0) {
			d.importChoice(p, locked)
		}
	})
}

func (d *desk) importChoice(p domain.ImportPreview, disabled func() bool) {
	note := fmt.Sprintf("%d 部收藏、%d 个评分、%d 集进度", p.Subjects, p.Ratings, p.Episodes)
	if p.Conflicts > 0 {
		note += fmt.Sprintf("，%d 项冲突", p.Conflicts)
	}
	choose := func(accept bool) func() {
		return func() {
			if d.account.Peek().me.ID != p.Account {
				return
			}
			d.saveSyncChange(func(ctx context.Context) error { return d.App.ConfirmImport(ctx, p, accept) })
		}
	}
	group("本机记录", func() {
		ui.Column().Style(s.Padding(14), s.Gap(8)).Children(func() {
			ui.Text("将本机记录合并到当前 Bangumi 账号？").Style(strong)
			ui.Text(note).Style(small)
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				plainButton("保留在本机", nil, choose(false)).Disabled(disabled)
				accentButton("合并", nil, choose(true)).Disabled(disabled)
			})
		})
	})
}

// Serialize writes across settings windows. Re-read even after a failure:
// another sync may have changed the preview while it was on screen.
func (d *desk) saveSyncChange(work func(context.Context) error) {
	if d.syncBusy.Peek() {
		return
	}
	d.syncBusy.Set(true)
	owner, loads := d.account.Peek().me.ID, d.loads
	d.run(func(ctx context.Context) func() {
		err := work(app.ForAccount(ctx, owner))
		return func() {
			d.syncBusy.Set(false)
			if loads != d.loads {
				return
			}
			if err != nil {
				d.Logger.Warn("save sync settings", "code", domain.CodeOf(err))
				d.fail(failure(err))
			} else {
				d.reloadCollections()
			}
			d.refreshSyncSettings()
		}
	})
}
