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
	// A failed confirmation refreshes the preview. Keep its notice until
	// the user chooses again, the offer ends or the account changes.
	importProblem := ui.NewSignal("")
	ui.Watch(func() key { return key{d.account.Get().me.ID, d.syncRevision.Get()} }, func(k, old key) {
		if old.owner != k.owner {
			state.Set(nil)
			importProblem.Set("")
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
				} else if !hasImportChoice(v.preview) {
					importProblem.Set("")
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
			d.syncError("收藏", "无法读取同步设置", nil)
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
				toggle(checked, label).Description(note).OnChange(func() {
					next := o
					change(&next, checked.Peek())
					d.saveSyncChange(func(ctx context.Context) error {
						return d.App.SetSyncOptions(ctx, next)
					}, func(err error) {
						d.fail(failure(err))
					})
				})
			}, func() bool { return !locked() && !disabled })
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
			d.syncError("本机记录", "无法读取本机记录", locked)
			return
		}
		p := v.preview
		if p.Account == d.account.Peek().me.ID && hasImportChoice(p) {
			d.importChoice(p, locked, importProblem)
		}
	})
}

func (d *desk) syncError(title, message string, locked func() bool) {
	group(title, func() {
		ui.Row().Style(s.Padding(12, rowInset), s.Gap(contentStep)).Children(func() {
			glyph(iconAlert, 16).Style(s.TextColor(danger))
			ui.Text(message).Role(ui.RoleAlert).Style(s.TextColor(danger), s.Grow(1))
			retry := button("重试", dressing{dress: secondary, size: small32}, d.refreshSyncSettings)
			if locked != nil {
				retry.Disabled(locked)
			}
		})
	})
}

func hasImportChoice(p domain.ImportPreview) bool {
	return p.Account != 0 && (p.Subjects > 0 || p.Ratings > 0 || p.Episodes > 0)
}

func (d *desk) importChoice(p domain.ImportPreview, disabled func() bool, problem *ui.Signal[string]) {
	note := fmt.Sprintf("%d 部收藏、%d 个评分、%d 集进度", p.Subjects, p.Ratings, p.Episodes)
	choose := func(accept bool) func() {
		return func() {
			if d.account.Peek().me.ID != p.Account {
				return
			}
			problem.Set("")
			d.saveSyncChange(func(ctx context.Context) error {
				return d.App.ConfirmImport(ctx, p, accept)
			}, func(err error) {
				if domain.CodeOf(err) == domain.CodeConflict {
					problem.Set("本机记录已变化，请重新确认")
				} else {
					problem.Set("无法保存选择，请重试")
				}
			})
		}
	}
	group("本机记录", func() {
		ui.Column().Style(s.Padding(16, rowInset), s.Gap(4)).Children(func() {
			ui.Text("将本机记录合并到当前 Bangumi 账号？").Style(strong)
			summary := ui.Row().Style(s.Gap(12), s.Wrap(true), s.FontFeatures("tnum")).Children(func() {
				ui.Text(note).Style(s.TextColor(muted), s.FontSize(13), s.FixedLineHeight(20))
				if p.Conflicts > 0 {
					ui.Row().Style(s.NoShrink(true), s.Gap(4), s.TextColor(danger)).Children(func() {
						glyph(iconAlert, 14)
						ui.Text(fmt.Sprintf("%d 项冲突", p.Conflicts)).Style(s.FontSize(13), s.FontWeight(s.Medium))
					})
				}
			})
			ui.Row().Style(s.MarginTop(8), s.Gap(contentStep)).Children(func() {
				notice := ui.Box().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() { dialogError(problem) })
				button("保留在本机", dressing{dress: secondary, size: small32}, choose(false)).DescribedBy(summary).DescribedBy(notice).Disabled(disabled)
				button("合并", dressing{dress: primary, size: small32}, choose(true)).DescribedBy(summary).DescribedBy(notice).Disabled(disabled)
			})
		})
	})
}

// Serialize writes across settings windows. Re-read even after a failure:
// another sync may have changed the preview while it was on screen.
func (d *desk) saveSyncChange(work func(context.Context) error, report func(error)) {
	if d.syncBusy.Peek() {
		return
	}
	d.syncBusy.Set(true)
	owner, loads := d.account.Peek().me.ID, d.loads
	d.run(func(ctx context.Context) func() {
		err := work(app.ForAccount(ctx, owner))
		return func() {
			d.syncBusy.Set(false)
			if loads != d.loads || owner != d.account.Peek().me.ID {
				return
			}
			if err != nil {
				d.Logger.Warn("save sync settings", "code", domain.CodeOf(err))
				report(err)
			} else {
				d.reloadCollections()
			}
			d.refreshSyncSettings()
		}
	})
}
