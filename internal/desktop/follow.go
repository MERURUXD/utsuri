package desktop

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
)

type followList struct {
	items []domain.Follow
	byID  map[int]domain.Follow
}

func makeFollowList(items []domain.Follow) *followList {
	out := &followList{items: items, byID: make(map[int]domain.Follow, len(items))}
	for _, f := range items {
		out.byID[f.Subject.ID] = f
	}
	return out
}

// followHooks lets tests replace App follow methods that depend on external
// services or the background runner. Nil fields call d.App directly.
type followHooks struct {
	options func(context.Context, domain.Subject) (domain.FollowOptions, error)
	check   func(context.Context, int) error
	take    func(context.Context, int, float64, string) error
	run     func(context.Context, func(domain.FollowEvent))
}

type followView struct {
	list    *ui.Signal[*followList]
	modal   *editDialog
	body    func(*editDialog, ui.Element)
	loads   guard
	pending atomic.Bool
	started sync.Once
	runner  sync.WaitGroup // runs until Close, unlike what desk.jobs holds
	hooks   followHooks
}

func (d *desk) followOptions(ctx context.Context, sub domain.Subject) (domain.FollowOptions, error) {
	if d.follows.hooks.options != nil {
		return d.follows.hooks.options(ctx, sub)
	}
	return d.App.FollowOptions(ctx, sub)
}

func (d *desk) checkFollow(ctx context.Context, subject int) error {
	if d.follows.hooks.check != nil {
		return d.follows.hooks.check(ctx, subject)
	}
	return d.App.CheckFollow(ctx, subject)
}

func (d *desk) takeRelease(ctx context.Context, subject int, episode float64, hash string) error {
	if d.follows.hooks.take != nil {
		return d.follows.hooks.take(ctx, subject, episode, hash)
	}
	return d.App.TakeRelease(ctx, subject, episode, hash)
}

func (d *desk) runFollows(ctx context.Context, each func(domain.FollowEvent)) {
	if d.follows.hooks.run != nil {
		d.follows.hooks.run(ctx, each)
		return
	}
	d.App.RunFollows(ctx, each)
}

func (d *desk) notify(id, title, body string) {
	if d.Notify != nil {
		d.Notify(id, title, body)
	}
}

func (d *desk) watchFollows() {
	v := &d.follows
	v.modal = d.dialog(func(m *editDialog, p ui.Element) { v.body(m, p) })
	c := d.c
	v.started.Do(func() {
		v.runner.Go(func() {
			d.runFollows(d.ctx, func(ev domain.FollowEvent) {
				if d.ctx.Err() != nil {
					return
				}
				if ev.Kind == domain.FollowChanged {
					d.scheduleFollowReload()
					return
				}
				c.Post(func() {
					if d.ctx.Err() == nil {
						d.onFollowEvent(ev)
					}
				})
			})
		})
	})
	d.scheduleFollowReload()
}

func (d *desk) scheduleFollowReload() {
	if d.follows.pending.Swap(true) {
		return
	}
	d.c.Post(func() {
		d.follows.pending.Store(false)
		if d.ctx.Err() == nil {
			d.reloadFollows()
		}
	})
}

func (d *desk) reloadFollows() {
	if !d.follows.loads.begin() {
		return
	}
	d.run(func(ctx context.Context) func() {
		for {
			items, err := d.App.Follows(ctx)
			if err != nil {
				if ctx.Err() == nil {
					d.Logger.Error("read follows", "error", err)
				}
			} else if ctx.Err() == nil {
				next := makeFollowList(items)
				d.c.Post(func() {
					if d.ctx.Err() == nil {
						d.follows.list.Set(next)
					}
				})
			}
			if !d.follows.loads.again() {
				return nil
			}
		}
	})
}

func (d *desk) onFollowEvent(ev domain.FollowEvent) {
	switch ev.Kind {
	case domain.FollowDownloaded:
		if d.player.Peek() == nil {
			d.say(followEpisodeText(ev.Title, ev.Episode, "开始下载"))
		}
	case domain.FollowOffers:
		id := fmt.Sprintf("follow-offer-%d-%s", ev.Subject, number(ev.Episode))
		suffix := "待选择"
		if ev.Episode <= 0 {
			suffix = "有资源待选择"
		}
		d.notify(id, followEpisodeText(ev.Title, ev.Episode, suffix), "")
	}
}

func followForDownload(follows []domain.Follow, dl domain.Download) (title string, ep float64, ok bool) {
	for _, matchSubject := range []bool{true, false} {
		for _, f := range follows {
			if matchSubject && (dl.Subject == 0 || f.Subject.ID != dl.Subject) {
				continue
			}
			for _, e := range f.Episodes {
				if e.Hash != "" && strings.EqualFold(e.Hash, dl.Hash) {
					return cmp.Or(f.Subject.Title, dl.Series), e.Number, true
				}
			}
		}
	}
	return "", 0, false
}

func canFollow(sub domain.Subject) bool {
	return sub.ID > 0 && (sub.Kind == "" || sub.Kind == domain.SeriesUnknown || sub.Kind == domain.SeriesTV)
}

// Zero means there is no next episode. With no dates yet, wait for one.
func followNextStart(o domain.FollowOptions) float64 {
	if o.Next == 0 && o.Aired == 0 {
		return domain.FollowUpcoming
	}
	return o.Next
}

type followOptionsState struct {
	opts domain.FollowOptions
	err  error
}

func followResolutionOptions(resolutions []string) []string {
	out := []string{""}
	for _, r := range resolutions {
		if r != "" && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

func followResolutionName(v string) string {
	if v == "" {
		return "不限"
	}
	return v
}

func followLangOptions(langs []string) []string {
	out := []string{""}
	for _, v := range langs {
		if (v == "zh-Hans" || v == "zh-Hant") && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func followLangName(v string) string {
	if v == "" {
		return "不限"
	}
	return language(v)
}

func followGroupMeta(g domain.FollowGroup) string {
	var parts []string
	if g.Latest > 0 {
		parts = append(parts, "第 "+number(g.Latest)+" 集")
	}
	if !g.LatestAt.IsZero() {
		parts = append(parts, g.LatestAt.Local().Format(time.DateOnly))
	}
	return strings.Join(parts, "　")
}

func followGroupLabel(g domain.FollowGroup) string {
	if meta := followGroupMeta(g); meta != "" {
		return g.Name + "，" + strings.ReplaceAll(meta, "　", "，")
	}
	return g.Name
}

func findFollowGroup(groups []domain.FollowGroup, name string) domain.FollowGroup {
	if i := slices.IndexFunc(groups, func(g domain.FollowGroup) bool { return g.Name == name }); i >= 0 {
		return groups[i]
	}
	return domain.FollowGroup{}
}

func (d *desk) showFollow(sub domain.Subject) {
	existing, editing := d.follows.list.Peek().byID[sub.ID]
	if editing && sub.Title == "" {
		sub = existing.Subject
	}
	d.follows.body = func(m *editDialog, p ui.Element) {
		d.downloadDialog(p, "追更", 520)
		loaded := ui.NewSignal[*followOptionsState](nil)
		group := ui.NewSignal("")
		resolution := ui.NewSignal("")
		lang := ui.NewSignal("")
		start := ui.NewSignal(1.0)
		mode := existing.Mode()
		auto := ui.NewSignal(!editing || mode != domain.FollowNotify)
		collect := ui.NewSignal(mode == domain.FollowCollect)
		msg := ui.NewSignal("")
		cancel := func() {}
		ui.OnCleanup(func() { cancel() })

		load := func() {
			if m.busy.Peek() {
				return
			}
			cancel()
			ctx, stop := context.WithCancel(d.ctx)
			cancel = stop
			if loaded.Peek() != nil {
				loaded.Set(nil)
				msg.Set("")
			}
			d.run(func(context.Context) func() {
				opts, err := d.followOptions(ctx, sub)
				if ctx.Err() != nil {
					return nil
				}
				return func() {
					if ctx.Err() != nil || !m.open.Peek() {
						return
					}
					if err == nil && len(opts.Groups) > 0 {
						groups := opts.Groups
						if editing && existing.Rule.Group != "" && !slices.ContainsFunc(groups, func(g domain.FollowGroup) bool { return g.Name == existing.Rule.Group }) {
							var res, langs []string
							if existing.Rule.Resolution != "" {
								res = []string{existing.Rule.Resolution}
							}
							if existing.Rule.Language != "" {
								langs = []string{existing.Rule.Language}
							}
							groups = append([]domain.FollowGroup{{Name: existing.Rule.Group, Resolutions: res, Languages: langs}}, groups...)
							opts.Groups = groups
						}
						chosen := groups[0]
						if editing {
							if i := slices.IndexFunc(groups, func(g domain.FollowGroup) bool { return g.Name == existing.Rule.Group }); i >= 0 {
								chosen = groups[i]
							}
						}
						group.Set(chosen.Name)
						if editing {
							if slices.Contains(followResolutionOptions(chosen.Resolutions), existing.Rule.Resolution) {
								resolution.Set(existing.Rule.Resolution)
							} else {
								resolution.Set("")
							}
							if slices.Contains(followLangOptions(chosen.Languages), existing.Rule.Language) {
								lang.Set(existing.Rule.Language)
							} else {
								lang.Set("")
							}
							start.Set(cmp.Or(existing.Rule.From, 1))
						} else {
							resolution.Set("")
							lang.Set("")
							start.Set(cmp.Or(followNextStart(opts), 1))
						}
					} else {
						group.Set("")
					}
					loaded.Set(&followOptionsState{opts: opts, err: err})
				}
			})
		}

		save := func() {
			if m.busy.Peek() || group.Peek() == "" {
				return
			}
			m.busy.Set(true)
			msg.Set("")
			finish := func(folder string, err error) {
				if folder == "" || err != nil {
					m.busy.Set(false)
					if err != nil {
						msg.Set(failure(err))
					}
					return
				}
				var f domain.Follow
				if editing {
					f = existing
				}
				f.Subject = sub
				f.Rule = domain.FollowRule{
					Group:      group.Peek(),
					Resolution: resolution.Peek(),
					Language:   lang.Peek(),
					From:       start.Peek(),
				}
				f.Auto = auto.Peek()
				switch {
				case !f.Auto:
					f.Strategy = domain.FollowNotify
				case collect.Peek():
					f.Strategy = domain.FollowCollect
				default:
					f.Strategy = domain.FollowNormal
				}
				f.Root = folder
				d.run(func(ctx context.Context) func() {
					err := d.App.SaveFollow(ctx, f)
					return func() {
						m.busy.Set(false)
						if err != nil {
							d.Logger.Error("save follow", "error", err)
							msg.Set(failure(err))
							return
						}
						m.close()
						d.reloadFollows()
					}
				})
			}
			if editing && existing.Root != "" {
				finish(existing.Root, nil)
				return
			}
			d.downloadFolder(false, finish)
		}

		remove := func() {
			if m.busy.Peek() {
				return
			}
			m.busy.Set(true)
			msg.Set("")
			d.run(func(ctx context.Context) func() {
				err := d.App.DeleteFollow(ctx, sub.ID)
				return func() {
					m.busy.Set(false)
					if err != nil {
						d.Logger.Error("delete follow", "error", err)
						msg.Set(failure(err))
						return
					}
					m.close()
					d.reloadFollows()
				}
			})
		}

		ui.Text(sub.Title).Role(ui.RoleHeading).Style(h2, cut, s.NoShrink(true)).TooltipTruncated()
		ui.DynamicOn(loaded.Get, func(st *followOptionsState) {
			switch {
			case st == nil:
				ui.Text("加载中…").Style(small)
			case st.err != nil:
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Text("获取字幕组失败").Style(small)
					button("重试", dressing{dress: link}, load)
				})
			case len(st.opts.Groups) == 0:
				ui.Text("暂无字幕组发布").Style(small)
			default:
				selectGroup := func(g domain.FollowGroup) {
					group.Set(g.Name)
					if r := resolution.Peek(); r != "" && !slices.Contains(followResolutionOptions(g.Resolutions), r) {
						resolution.Set("")
					}
					if l := lang.Peek(); l != "" && !slices.Contains(followLangOptions(g.Languages), l) {
						lang.Set("")
					}
				}
				ui.Column().Style(s.Gap(8), s.MinHeight(0), s.Shrink(1)).Children(func() {
					ui.Text("字幕组").Style(small, s.FontWeight(s.Medium), s.NoShrink(true))
					releaseRadioGroup("字幕组", func() {
						for _, g := range st.opts.Groups {
							meta := followGroupMeta(g)
							var more func()
							if meta != "" {
								more = func() { ui.Text(meta).Style(small, s.NoShrink(true), s.FontFeatures("tnum")) }
							}
							option(g.Name, func() bool { return group.Get() == g.Name }, func() { selectGroup(g) }, more).
								Label(followGroupLabel(g)).FocusRingOffset(releaseRingOffset).Disabled(m.busy.Get)
						}
					}).Style(s.Gap(4), s.MaxHeight(5*36+4*4), s.MinHeight(0), s.Shrink(1), s.Overflow(s.Scroll))
				})
				resOpts := func() []string {
					return followResolutionOptions(findFollowGroup(st.opts.Groups, group.Peek()).Resolutions)
				}
				langOpts := func() []string { return followLangOptions(findFollowGroup(st.opts.Groups, group.Peek()).Languages) }
				selectStyle := s.Of(s.Height(32), s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(0, 12), s.Radius(8), s.Background(raised), s.BorderWidth(0), s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(ink))
				fieldStyle := s.Of(s.Gap(12), s.Grow(1), s.Basis(0), s.MinWidth(0))
				ui.Row().Style(s.Gap(24), s.NoShrink(true)).Children(func() {
					ui.Row().Style(fieldStyle).Children(func() {
						ui.Text("清晰度").Style(small, s.NoShrink(true))
						ui.SelectNamed(resolution, resOpts, followResolutionName).Label("清晰度").Style(selectStyle).Disabled(m.busy.Get)
					})
					ui.Row().Style(fieldStyle).Children(func() {
						ui.Text("字幕").Style(small, s.NoShrink(true))
						ui.SelectNamed(lang, langOpts, followLangName).Label("字幕").Style(selectStyle).Disabled(m.busy.Get)
					})
				})
				releaseRadioGroup("开始集数", func() {
					choice := func(label string, from float64, detail string) {
						var more func()
						if detail != "" {
							more = func() { ui.Text(detail).Style(small, s.NoShrink(true), s.FontFeatures("tnum")) }
						}
						option(label, func() bool { return start.Get() == from }, func() { start.Set(from) }, more).
							Label(label).Description(detail).Disabled(func() bool { return m.busy.Get() || from == 0 })
					}
					next := followNextStart(st.opts)
					if saved := existing.Rule.From; saved != 0 && saved != 1 && saved != next {
						if saved == domain.FollowUpcoming {
							choice("保留原起点", saved, "开启追更后的下一集")
						} else {
							choice("保留原起点", saved, "第 "+number(saved)+" 集")
						}
					}
					switch next {
					case 0:
						choice("从下一集开始", next, "暂无下一集")
					case domain.FollowUpcoming:
						// Upcoming is relative to the original creation date. Switching
						// back to it could include episodes before the saved start.
						if editing && existing.Rule.From != next {
							choice("从下一集开始", 0, "暂时无法确定集数")
						} else {
							choice("从下一集开始", next, "集数待定")
						}
					default:
						choice("从下一集开始", next, "第 "+number(next)+" 集")
					}
					if next != 1 {
						choice("补齐已播出的", 1, "")
					}
				}).Style(s.Gap(4), s.NoShrink(true))
				ui.Column().Style(s.NoShrink(true)).Children(func() {
					row := s.Of(s.Height(40), s.Gap(12))
					off := func() bool { return !auto.Get() }
					ui.Row().Style(row).Children(func() {
						ui.Text("自动下载").Style(body, s.Grow(1))
						ui.Show(off, func() { ui.Text("只提醒").Style(small) })
						toggle(auto, "自动下载").Disabled(m.busy.Get)
					})
					ui.Row().Style(row).Children(func() {
						ui.Text("补齐已看缺集").Style(body, s.Grow(1), s.When(off, s.Opacity(0.5)))
						toggle(collect, "补齐已看缺集").Disabled(func() bool { return m.busy.Get() || off() })
					})
				})
			}
		})
		submitLabel := "开始追更"
		if editing {
			submitLabel = "保存"
		}
		ui.Row().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
			if editing {
				button("取消追更", dressing{dress: ghost}, remove).Style(s.TextColor(danger)).Disabled(m.busy.Get)
			}
			downloadFeedback(msg)
			plainButton("取消", nil, m.close).Disabled(m.busy.Get)
			accentButton(submitLabel, nil, save).Disabled(func() bool { return m.busy.Get() || group.Get() == "" })
		})
		load()
	}
	d.follows.modal.open.Set(true)
}

type followOffer struct {
	episode    float64 // 0 for Unsure
	corrected  bool
	candidates []domain.TorrentRelease
}

type followStatus struct {
	text    string
	problem bool
	offer   *followOffer
}

func (d *desk) followStatus(f domain.Follow, v *shelf) followStatus {
	if f.SyncPaused {
		return followStatus{text: "已随收藏状态暂停"}
	}
	if f.Paused {
		return followStatus{text: "已暂停"}
	}
	offline := false
	if f.Root != "" && v != nil {
		if root, ok := downloadRoot(v.roots, f.Root); ok && !root.Online {
			offline = true
		} else if !ok && f.Code == domain.CodeUnavailable && len(v.roots) > 0 {
			offline = true
		}
	}
	if text := followProblem(f.Code, offline); text != "" {
		return followStatus{text: text, problem: true}
	}
	if ep, ok := firstFollowEpisode(f.Episodes, func(e domain.FollowEpisode) bool {
		return e.State == domain.FollowOffered && !d.App.FollowWatched(f, e) && len(e.Candidates) > 0
	}); ok {
		return followStatus{
			text:  fmt.Sprintf("第 %s 集待选择", number(ep.Number)),
			offer: &followOffer{episode: ep.Number, candidates: ep.Candidates},
		}
	}
	if ep, ok := firstFollowEpisode(f.Episodes, func(e domain.FollowEpisode) bool {
		return e.State == domain.FollowTaken && len(e.Candidates) > 0
	}); ok {
		return followStatus{
			text:  fmt.Sprintf("第 %s 集有修正版", number(ep.Number)),
			offer: &followOffer{episode: ep.Number, corrected: true, candidates: ep.Candidates},
		}
	}
	if len(f.Unsure) > 0 {
		return followStatus{
			text:  "有资源待选择",
			offer: &followOffer{episode: 0, candidates: f.Unsure},
		}
	}
	if ep, ok := firstFollowEpisode(f.Episodes, func(e domain.FollowEpisode) bool {
		return e.State == domain.FollowWaiting && !d.App.FollowWatched(f, e) && d.App.FollowLate(e)
	}); ok {
		return followStatus{text: fmt.Sprintf("第 %s 集迟迟未更新", number(ep.Number))}
	}
	if ep, ok := firstFollowEpisode(f.Episodes, func(e domain.FollowEpisode) bool {
		return e.State == domain.FollowWaiting && !d.App.FollowWatched(f, e) && d.App.FollowAired(e)
	}); ok {
		return followStatus{text: fmt.Sprintf("等待字幕组发布第 %s 集", number(ep.Number))}
	}
	if ep, ok := firstFollowEpisode(f.Episodes, func(e domain.FollowEpisode) bool {
		return e.State == domain.FollowWaiting && !d.App.FollowWatched(f, e) && !d.App.FollowAired(e) && followAirDate(e.AirDate) != ""
	}); ok {
		return followStatus{text: fmt.Sprintf("第 %s 集 %s播出", number(ep.Number), followAirDate(ep.AirDate))}
	}
	if d.App.FollowComplete(f) {
		return followStatus{text: "已完结"}
	}
	return followStatus{text: "等待更新"}
}

func firstFollowEpisode(eps []domain.FollowEpisode, match func(domain.FollowEpisode) bool) (domain.FollowEpisode, bool) {
	var best domain.FollowEpisode
	found := false
	for _, e := range eps {
		if !match(e) {
			continue
		}
		if !found || e.Number < best.Number {
			best, found = e, true
		}
	}
	return best, found
}

func (d *desk) followsSection() {
	if !d.App.FollowsAvailable() {
		return
	}
	downloadSection("追更", func() int { return len(d.follows.list.Get().items) }, func() {
		ui.ForStore(func() []domain.Follow { return d.follows.list.Get().items }, func(f domain.Follow) int { return f.Subject.ID }, d.followRow)
	})
}

func (d *desk) followRow(row *ui.Store[domain.Follow]) {
	ui.Row().Style(s.Padding(12, 0), s.Gap(12)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Text(func() string { return row.Get().Subject.Title }).Style(strong, cut).TooltipTruncated()
			ui.Text(func() string { return row.Get().Rule.Group }).Style(small, cut).TooltipTruncated()
		})
		type statusKey struct {
			text           string
			problem, offer bool
		}
		ui.DynamicOn(func() statusKey {
			st := d.followStatus(row.Get(), d.shelf.Get())
			return statusKey{st.text, st.problem, st.offer != nil}
		}, func(st statusKey) {
			if st.offer {
				button(st.text, dressing{dress: link, trail: iconChevronRight}, func() {
					f := row.Peek()
					if cur := d.followStatus(f, d.shelf.Peek()); cur.offer != nil {
						d.showFollowOffer(f, *cur.offer)
					}
				}).Label(func() string { return row.Get().Subject.Title + "，" + st.text }).Style(s.FontFeatures("tnum"), s.MarginRight(-8))
				return
			}
			color := muted
			if st.problem {
				color = danger
			}
			ui.Text(st.text).Style(s.FontSize(13), s.FontFeatures("tnum"), s.TextColor(color), s.NoShrink(true))
		})
		iconButton(func() string { return row.Get().Subject.Title + " 更多" }, iconMore, 32, nil).PopoverMenuButton(func(m *ui.Menu) {
			f := row.Peek()
			m.Item("立即检查").OnClick(func() {
				d.try("check follow", func(ctx context.Context) error {
					return d.checkFollow(ctx, f.Subject.ID)
				}, d.reloadFollows)
			})
			pauseLabel := "暂停"
			if f.Paused {
				pauseLabel = "继续"
			}
			m.Item(pauseLabel).OnClick(func() {
				d.try("pause follow", func(ctx context.Context) error {
					return d.App.SetFollowPaused(ctx, f.Subject.ID, !f.Paused)
				}, d.reloadFollows)
			})
			m.Item("编辑…").OnClick(func() { d.showFollow(f.Subject) })
			m.Separator()
			m.Item("取消追更").OnClick(func() {
				d.try("delete follow", func(ctx context.Context) error {
					return d.App.DeleteFollow(ctx, f.Subject.ID)
				}, d.reloadFollows)
			})
		})
	})
}

func candidateInfo(r domain.TorrentRelease) string {
	var parts []string
	if r.Size > 0 {
		parts = append(parts, dataSize(r.Size))
	}
	if !r.Published.IsZero() {
		parts = append(parts, r.Published.Local().Format(time.DateOnly))
	}
	return strings.Join(parts, "　")
}

func (d *desk) showFollowOffer(f domain.Follow, offer followOffer) {
	d.follows.body = func(m *editDialog, p ui.Element) {
		d.downloadDialog(p, "选择资源", 640)
		suffix := ""
		if offer.episode > 0 {
			suffix = " · 第 " + number(offer.episode) + " 集"
			if offer.corrected {
				suffix += "有修正版"
			}
		}
		initial := ""
		if len(offer.candidates) > 0 {
			initial = offer.candidates[0].Hash
		}
		chosen := ui.NewSignal(initial)
		msg := ui.NewSignal("")

		take := func() {
			hash := chosen.Peek()
			if m.busy.Peek() || hash == "" {
				return
			}
			m.busy.Set(true)
			msg.Set("")
			d.run(func(ctx context.Context) func() {
				err := d.takeRelease(ctx, f.Subject.ID, offer.episode, hash)
				return func() {
					m.busy.Set(false)
					if err != nil {
						d.Logger.Error("take release", "error", err)
						msg.Set(downloadFailure(domain.CodeOf(err)))
						return
					}
					m.close()
					d.reloadFollows()
				}
			})
		}

		skip := func() {
			if m.busy.Peek() || offer.episode <= 0 || offer.corrected {
				return
			}
			m.busy.Set(true)
			msg.Set("")
			d.run(func(ctx context.Context) func() {
				err := d.App.SkipFollowEpisode(ctx, f.Subject.ID, offer.episode, true)
				return func() {
					m.busy.Set(false)
					if err != nil {
						d.Logger.Error("skip follow episode", "error", err)
						msg.Set(failure(err))
						return
					}
					m.close()
					d.reloadFollows()
				}
			})
		}

		// The episode and correction flag distinguish offers even for very long titles.
		ui.Row().Role(ui.RoleHeading).Label(f.Subject.Title+suffix).Style(s.NoShrink(true), s.Align(s.Baseline)).Children(func() {
			ui.Text(f.Subject.Title).Style(h2, cut, s.MinWidth(0), s.Shrink(1)).TooltipTruncated()
			if suffix != "" {
				ui.Text(suffix).Style(h3, s.NoShrink(true), s.TextColor(muted), s.FontFeatures("tnum"))
			}
		})
		releaseRadioGroup("候选资源", func() {
			for _, r := range offer.candidates {
				info := candidateInfo(r)
				on := func() bool { return chosen.Get() == r.Hash }
				label := r.Title
				if info != "" {
					label += "，" + strings.ReplaceAll(info, "　", "，")
				}
				ui.ButtonBase().Role(ui.RoleRadio).Checked(on).Label(label).FocusRingOffset(releaseRingOffset).Disabled(m.busy.Get).OnClick(func() { chosen.Set(r.Hash) }).Style(
					releaseChoice, s.MinHeight(64), s.TextColor(ink),
				).Children(func() {
					ring(on)
					releaseDetails(r, nil)
				})
			}
		}).Style(s.Gap(4), s.MaxHeight(6*64+5*4), s.MinHeight(0), s.Shrink(1), s.Overflow(s.Scroll))
		ui.Row().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
			if offer.episode > 0 && !offer.corrected {
				button("跳过这一集", dressing{dress: ghost}, skip).Disabled(m.busy.Get)
			}
			downloadFeedback(msg)
			plainButton("取消", nil, m.close).Disabled(m.busy.Get)
			accentButton("下载", nil, take).Disabled(func() bool { return m.busy.Get() || chosen.Get() == "" })
		})
	}
	d.follows.modal.open.Set(true)
}
