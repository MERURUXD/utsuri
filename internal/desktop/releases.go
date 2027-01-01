package desktop

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

type releaseRow struct {
	domain.TorrentRelease
	resolution, tags, info string
}

type releaseResults struct {
	rows                []releaseRow
	groups, resolutions []string
	err                 error
	query               string
}

// Published names aren't paths. Only read explicit tags and episode markers.
func describeReleases(items []domain.TorrentRelease) *releaseResults {
	episode := regexp.MustCompile(`(?i)(?:第\s*([0-9]{1,3})\s*[集话話]|(?:\b(?:s[0-9]+)?ep?\s*| - |[\[【])([0-9]{1,3})(?:v[0-9]+)?(?:$|[\]】]|\s+[\[【]))`)
	resolution := regexp.MustCompile(`(?i)\b(2160p|1080p|720p|4k)\b`)
	subtitles := regexp.MustCompile(`(?i)\b(?:chs|cht|jpn)\b|[简簡繁日]{2,}|[简簡繁日](?:体|體|字幕|字|双语|雙語|内封|內封|内嵌|內嵌|外挂|外掛)|[\[【 ][简簡繁日]+[\]】 ]`)
	result := &releaseResults{}
	counts := map[string]int{}
	seen := map[string]bool{}
	for _, r := range items {
		if seen[r.Hash] {
			continue
		}
		seen[r.Hash] = true
		r.Group = app.DownloadGroup(r)
		row := releaseRow{TorrentRelease: r}
		var tags []string
		if r.Ambiguous {
			tags = append(tags, "集号冲突")
		} else if matches := episode.FindAllStringSubmatch(r.Title, 2); len(matches) == 1 {
			n, _ := strconv.Atoi(cmp.Or(matches[0][1], matches[0][2]))
			tags = append(tags, fmt.Sprintf("第 %d 集", n))
		}
		if matches := resolution.FindAllString(r.Title, 2); len(matches) == 1 {
			row.resolution = strings.ToLower(matches[0])
			if row.resolution == "4k" {
				row.resolution = "4K"
			}
			tags = append(tags, row.resolution)
			if !slices.Contains(result.resolutions, row.resolution) {
				result.resolutions = append(result.resolutions, row.resolution)
			}
		}
		var langs string
		for _, tag := range subtitles.FindAllString(strings.ToLower(r.Title), -1) {
			if (strings.ContainsAny(tag, "简簡") || tag == "chs") && !strings.Contains(langs, "简") {
				langs += "简"
			}
			if (strings.Contains(tag, "繁") || tag == "cht") && !strings.Contains(langs, "繁") {
				langs += "繁"
			}
			if (strings.Contains(tag, "日") || tag == "jpn") && !strings.Contains(langs, "日") {
				langs += "日"
			}
		}
		if langs != "" {
			tags = append(tags, langs)
		}
		row.tags = strings.Join(tags, "　")
		row.info = strings.TrimSpace(row.tags + "　" + candidateInfo(r))
		result.rows = append(result.rows, row)
		if counts[r.Group] == 0 {
			result.groups = append(result.groups, r.Group)
		}
		counts[r.Group]++
	}
	slices.SortStableFunc(result.rows, func(a, b releaseRow) int { return b.Published.Compare(a.Published) })
	slices.SortStableFunc(result.groups, func(a, b string) int {
		if a == b {
			return 0
		}
		if a == "" {
			return 1
		}
		if b == "" {
			return -1
		}
		return cmp.Compare(counts[b], counts[a])
	})
	return result
}

func (d *desk) showReleases(sub domain.Subject) {
	d.showDownloadChoices(domain.SeasonSubject{Subject: sub}, 0)
}

func (d *desk) showDownloadChoices(part domain.SeasonSubject, target int) {
	sub := part.Subject
	d.downloads.body = func(m *editDialog, p ui.Element) {
		d.downloadDialog(p, "下载资源", 760)
		// Reserve the list and filters even for a short result or a retry.
		// downloadDialog caps this to the window, leaving the rows to scroll.
		submit := newDownloadSubmit()
		picker := newEpisodePicker(d, target)
		grid := ui.NewSignal(false)
		manual := ui.NewSignal(false)
		pending := ui.NewSignal(true)
		episodeCount := 0
		for _, e := range part.Episodes {
			if sub.Kind != domain.SeriesMovie && e.ID > 0 && e.Kind == domain.EpisodeRegular {
				episodeCount++
			}
		}
		// When the detail page knows the season, reserve its grid during
		// lookup so the cancel and submit buttons don't jump on arrival.
		compact := func() bool {
			return grid.Get() || episodeCount > 0 && pending.Get() && !manual.Get()
		}
		p.Style(s.When(compact, s.Width(680)), s.Height(func() s.Length {
			if !compact() {
				return s.Px(680)
			}
			n := episodeCount
			if plan := picker.plan.Get(); plan != nil {
				n = len(plan.Episodes)
			}
			return s.Px(268 + float32(min(6, (n+5)/6))*56)
		}))
		query := ui.NewSignal(sub.Title)
		result := ui.NewSignal[*releaseResults](nil)
		var subjectResult *releaseResults
		selected := ui.NewSet[string]()
		// An automatic lookup has no query string. Searching the prefilled
		// title can return the same releases through a different provider.
		key := func(text string) string { return cmp.Or(text, strings.TrimSpace(sub.Title)) }
		last := key("")
		inactive := func() bool {
			v := result.Get()
			return pending.Get() || v == nil || v.err != nil || strings.TrimSpace(query.Get()) != key(v.query)
		}
		cancel := func() {}
		ui.OnCleanup(func() { cancel() })
		find := func(text string) {
			if m.busy.Peek() {
				return
			}
			cancel()
			ctx, stop := context.WithCancel(d.ctx)
			cancel = stop
			next := key(text)
			if next != last {
				selected.Clear()
			}
			if v := result.Peek(); v != nil {
				pending.Set(true)
				if next != last || v.err != nil || len(v.rows) == 0 {
					result.Set(nil)
				}
				submit.clear()
			}
			last = next
			d.run(func(context.Context) func() {
				var releases []domain.TorrentRelease
				var err error
				var plan *app.DownloadChoices
				var saved domain.DownloadVersion
				if text == "" {
					plan, err = d.App.FindDownloadChoices(ctx, part)
					if plan != nil {
						releases = plan.Releases
						if len(plan.Episodes) > 0 {
							var prefErr error
							saved, prefErr = d.Settings.DownloadVersion(ctx, sub.ID)
							if prefErr != nil && ctx.Err() == nil {
								d.Logger.Warn("read download preference", "code", domain.CodeOf(prefErr))
							}
						}
					}
				} else {
					releases, err = d.App.SearchReleases(ctx, text)
				}
				if ctx.Err() != nil {
					return nil
				}
				found := describeReleases(releases)
				found.err, found.query = err, text
				return func() {
					if ctx.Err() != nil || !m.open.Peek() {
						return
					}
					// Only carry selections through successful, overlapping
					// results. A failed request may still be retried.
					if err == nil && selected.PeekLen() > 0 {
						var kept []string
						for _, r := range found.rows {
							if selected.PeekHas(r.Hash) && d.downloads.list.Peek().states[r.Hash] == "" {
								kept = append(kept, r.Hash)
							}
						}
						selected.Replace(kept...)
					}
					result.Set(found)
					pending.Set(false)
					if err == nil && text == "" && picker.load(plan, d.downloads.list.Peek().items, saved, d.follows.list.Peek().byID[sub.ID].Rule) {
						subjectResult = found
						grid.Set(!manual.Peek())
					}
					if err == nil && len(found.rows) == 0 {
						manual.Set(true)
					}
				}
			})
		}
		search := func() {
			if text := strings.TrimSpace(query.Peek()); text != "" {
				find(text)
			}
		}
		cannotSearch := func() bool { return m.busy.Get() || strings.TrimSpace(query.Get()) == "" }
		ui.Show(grid.Get, func() {
			d.episodeDownloadPanel(m, sub, picker, submit, func() { submit.clear(); grid.Set(false) })
		})
		ui.Show(func() bool { return !grid.Get() }, func() {
			ui.Row().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
				ui.Text(sub.Title).Role(ui.RoleHeading).Style(h2, cut, s.Grow(1), s.MinWidth(0)).TooltipTruncated()
				ui.Show(func() bool { return picker.plan.Get() != nil }, func() {
					button("按集下载", dressing{dress: link}, func() {
						cancel()
						// A cancelled manual query must not leave an empty,
						// permanently pending list behind the picker.
						if pending.Peek() || result.Peek() != subjectResult {
							result.Set(subjectResult)
							selected.Clear()
						}
						last = key("")
						manual.Set(false)
						query.Set(sub.Title)
						pending.Set(false)
						submit.clear()
						grid.Set(true)
					}).Disabled(m.busy.Get)
				})
				ui.Show(func() bool { return !manual.Get() }, func() {
					button("手动搜索", dressing{dress: link}, func() { manual.Set(true) }).Disabled(m.busy.Get)
				})
			})
			ui.Show(manual.Get, func() {
				ui.Row().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
					in := ui.TextInput(query).OnSubmit(search)
					look(in.Element).Label("番名").Style(s.Grow(1), s.MinWidth(0), s.Focused(s.BorderColor(accent))).Disabled(m.busy.Get)
					in.Focus()
					plainButton("搜索", iconSearch, search).Disabled(cannotSearch)
				})
			})
			ui.DynamicOn(result.Get, func(found *releaseResults) {
				switch {
				case found == nil:
					releaseShape()
				case found.err != nil:
					releaseMessage("查找资源失败", func() {
						button("重试", dressing{dress: link}, func() {
							if manual.Peek() && strings.TrimSpace(query.Peek()) != key(found.query) {
								search()
							} else {
								find(found.query)
							}
						}).Disabled(func() bool { return manual.Get() && cannotSearch() })
					})
				case len(found.rows) == 0:
					releaseMessage("未找到资源", nil)
				default:
					ui.Column().Disabled(inactive).Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Gap(16)).Children(func() {
						d.releaseList(found, selected, m)
					})
				}
			})
			chosen := func() []domain.TorrentRelease {
				var items []domain.TorrentRelease
				if inactive() {
					return nil
				}
				states := d.downloads.list.Get().states
				for _, r := range result.Get().rows {
					if selected.Has(r.Hash) && states[r.Hash] == "" {
						items = append(items, r.TorrentRelease)
					}
				}
				return items
			}
			label := func() string { return downloadLabel(chosen(), "项") }
			ui.Row().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
				ui.Show(pending.Get, func() {
					ui.Spinner().Style(s.Size(s.Px(16)), s.TextColor(muted))
					ui.Text("搜索中…").Style(body, s.TextColor(muted))
				})
				downloadFeedback(submit.msg)
				d.releaseCancel(m, submit)
				accentButton(label, nil, func() {
					d.startDownloads(m, submit, downloadBatch{sub: sub, items: chosen(), retry: func(remaining map[string]bool) {
						var kept []string
						for hash := range remaining {
							kept = append(kept, hash)
						}
						selected.Replace(kept...)
					}})
				}).Style(s.MinWidth(176), s.FontFeatures("tnum")).Disabled(func() bool { return m.busy.Get() || len(chosen()) == 0 })
			})
		})
		find("")
	}
	d.downloads.modal.open.Set(true)
}

const releaseRowHeight = 76

func releaseShape() {
	ui.Column().AccessHidden(true).Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
		ui.Row().Style(s.Height(32), s.Gap(12), s.MarginBottom(16), s.NoShrink(true)).Children(func() {
			for _, w := range []float32{48, 56, 96, 80, 92} {
				showBar(s.Px(w), 16)
			}
		})
		for _, width := range []float32{86, 68, 80, 94, 72, 88, 76} {
			ui.Row().Style(s.Height(releaseRowHeight), s.Padding(0, 12), s.NoShrink(true), s.Gap(12)).Children(func() {
				showBar(s.Px(20), 20)
				ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(10)).Children(func() {
					showBar(s.Percent(width), 14)
					showBar(s.Px(128), 10)
				})
				showBar(s.Px(68), 12)
			})
		}
	})
}

func releaseMessage(text string, action func()) {
	ui.Row().Style(center, s.Grow(1), s.Gap(8)).Children(func() {
		ui.Text(text).Style(body, s.TextColor(muted))
		if action != nil {
			action()
		}
	})
}

// Soften just the edges with more content behind them.
func releaseEdge(more func() bool, edge s.Attr, angle float32) {
	ui.Show(more, func() {
		ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), edge,
			ui.GradientFill(ui.LinearGradient{Angle: angle, From: surface.Alpha(0), To: surface}))
	})
}

// Keep the focus ring inside choices that meet a scroll viewport's edge.
const releaseRingOffset = -2

// RadioGroup activates the next choice on arrow keys. FocusGroup makes
// Tab return to the checked custom button, as it would to a RadioBase.
func releaseRadioGroup(name string, choices func()) ui.Element {
	return ui.RadioGroup(choices).Label(name).FocusGroup(ui.Horizontal | ui.Vertical)
}

func releaseFilter(name string, values []string) *ui.Signal[int] {
	active := ui.NewSignal(0)
	releaseRadioGroup(name, func() {
		ui.Text(name).Style(small, s.NoShrink(true))
		ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(32)).Children(func() {
			scroll := ui.NewScrollState()
			ui.Row().TrackScroll(scroll).ScrollbarAxes(false, false).Style(cover, s.Gap(4), s.Overflow(s.ScrollX)).Children(func() {
				for i, value := range append([]string{"全部"}, values...) {
					label := cmp.Or(value, "其他")
					on := func() bool { return active.Get() == i }
					item := ui.ButtonBase().Role(ui.RoleRadio).Checked(on).Label(label).FocusRingOffset(releaseRingOffset)
					item.OnClick(func() {
						active.Set(i)
						item.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
					}).Style(
						s.NoShrink(true), s.MaxWidth(192), s.Height(32), s.Padding(0, 12), s.Radius(16), s.FontWeight(s.Medium),
						s.Hover(s.Background(wash)), s.Pressed(s.Background(washDown)), s.Checked(s.Background(picked), s.TextColor(accent)),
					).Children(func() { ui.Text(label).Style(cut, s.MinWidth(0)).TooltipTruncated() })
				}
			})
			releaseEdge(func() bool { return scroll.X() > 1 }, s.Of(s.Left(0), s.Top(0), s.Bottom(0), s.Width(20)), 270)
			releaseEdge(func() bool { return scroll.X() < scroll.MaxX()-1 }, s.Of(s.Right(0), s.Top(0), s.Bottom(0), s.Width(20)), 90)
		})
	}).Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12), s.NoShrink(true))
	return active
}

var releaseChoice = s.Of(s.Width(s.Fill), s.Padding(8, 12), s.Gap(12), s.Radius(12), s.Justify(s.Start), s.NoShrink(true), fadeColors,
	s.Hover(s.Background(wash)), s.Pressed(s.Background(washDown)), s.Checked(s.Background(picked)))

// Keep sizes and publish dates aligned even when release names wrap.
func releaseDetails(r domain.TorrentRelease, subtitle func() string) {
	ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4), s.TextAlign(s.Start)).Children(func() {
		ui.Text(r.Title).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.MaxLines(2), s.FixedLineHeight(20), s.TextAlign(s.Start)).TooltipTruncated()
		if subtitle != nil {
			ui.Show(func() bool { return subtitle() != "" }, func() {
				ui.Text(subtitle).Style(small, cut, s.TextAlign(s.Start), s.FontFeatures("tnum")).TooltipTruncated()
			})
		}
	})
	if r.Size > 0 || !r.Published.IsZero() {
		ui.Column().Style(s.Align(s.End), s.NoShrink(true), s.Gap(4), s.FontFeatures("tnum")).Children(func() {
			if r.Size > 0 {
				ui.Text(dataSize(r.Size)).Style(s.FontSize(13), s.FontWeight(s.Medium), s.FixedLineHeight(20))
			}
			if !r.Published.IsZero() {
				ui.Text(r.Published.Local().Format(time.DateOnly)).Style(small)
			}
		})
	}
}

func (d *desk) releaseList(found *releaseResults, selected *ui.Set[string], m *editDialog) {
	var group *ui.Signal[int]
	resolution := ui.NewSignal(0)
	ui.Column().Style(s.Gap(4), s.NoShrink(true)).Children(func() {
		group = releaseFilter("字幕组", found.groups)
		if len(found.resolutions) > 1 {
			resolution = releaseFilter("清晰度", found.resolutions)
		}
	})
	rows := ui.NewMemoFunc(func() []releaseRow {
		g, z := group.Get(), resolution.Get()
		var rows []releaseRow
		for _, r := range found.rows {
			if (g == 0 || found.groups[g-1] == r.Group) && (z == 0 || found.resolutions[z-1] == r.resolution) {
				rows = append(rows, r)
			}
		}
		return rows
	}, slices.Equal[[]releaseRow])
	ui.Column().Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
		ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
			ui.Row().Style(cover, center).Children(func() { ui.Text("未找到资源").Style(body, s.TextColor(muted)) })
		})
		list := ui.List(rows.Get, func(r releaseRow) string { return r.Hash }, func(r releaseRow, _ ui.ListRow) {
			state := func() domain.DownloadState { return d.downloads.list.Get().states[r.Hash] }
			on := func() bool { return state() == "" && selected.Has(r.Hash) }
			describe := func(info string) string {
				if st := state(); st != "" {
					return strings.TrimSpace(downloadState(domain.Download{State: st}) + "　" + info)
				}
				return info
			}
			ui.ButtonBase().Role(ui.RoleCheckBox).Checked(on).Label(r.Title).
				Description(func() string { return describe(r.info) }).
				Disabled(func() bool { return m.busy.Get() || state() != "" }).
				OnClick(func() { selected.Toggle(r.Hash) }).Style(
				releaseChoice, s.Height(releaseRowHeight-4), s.TextColor(ink), s.Disabled(s.Opacity(1), s.TextColor(muted)),
			).Children(func() {
				ui.DynamicOn(on, func(checked bool) {
					if checked {
						glyph(iconChecked, 20).Style(s.TextColor(accent))
					} else {
						glyph(iconCircle, 20).Style(s.TextColor(muted))
					}
				})
				releaseDetails(r.TorrentRelease, func() string { return describe(r.tags) })
			})
		}).RowHeight(releaseRowHeight).Label("资源")
		scroll := ui.NewScrollState()
		list.Style(s.Width(s.Fill), s.Height(s.Fill)).TrackScroll(scroll)
		releaseEdge(func() bool { return scroll.Y() > 1 }, s.Of(s.Left(0), s.Right(0), s.Top(0), s.Height(12)), 0)
		releaseEdge(func() bool { return scroll.Y() < scroll.MaxY()-1 }, s.Of(s.Left(0), s.Right(0), s.Bottom(0), s.Height(16)), 180)
	})
}
