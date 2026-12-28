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

	"utsuri/internal/domain"
)

type releaseRow struct {
	domain.TorrentRelease
	resolution, info string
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
		row := releaseRow{TorrentRelease: r}
		var tags []string
		if matches := episode.FindAllStringSubmatch(r.Title, 2); len(matches) == 1 {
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
		if r.Size > 0 {
			tags = append(tags, dataSize(r.Size))
		}
		if !r.Published.IsZero() {
			tags = append(tags, r.Published.Local().Format(time.DateOnly))
		}
		row.info = strings.Join(tags, "　")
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
	d.downloads.body = func(m *editDialog, p ui.Element) {
		p.Label("下载资源").Style(s.Width(760))
		msg := ui.NewSignal("")
		query := ui.NewSignal(sub.Title)
		manual := ui.NewSignal(false)
		result := ui.NewSignal[*releaseResults](nil)
		selected := ui.NewSet[string]()
		cancel := func() {}
		ui.OnCleanup(func() { cancel() })
		find := func(text string) {
			if m.busy.Peek() {
				return
			}
			cancel()
			ctx, stop := context.WithCancel(d.ctx)
			cancel = stop
			if result.Peek() != nil { // the first search runs while the dialog is built
				result.Set(nil)
				selected.Clear()
				msg.Set("")
			}
			d.run(func(context.Context) func() {
				var releases []domain.TorrentRelease
				var err error
				if text == "" {
					releases, err = d.App.FindReleases(ctx, sub.ID, append([]string{sub.Title, sub.Original}, sub.Aliases...))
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
					result.Set(found)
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
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Text(sub.Title).Role(ui.RoleHeading).Style(h3, cut, s.Grow(1), s.MinWidth(0)).TooltipTruncated()
			ui.Show(func() bool { return !manual.Get() }, func() {
				button("手动搜索", dressing{dress: link}, func() { manual.Set(true) }).Disabled(m.busy.Get)
			})
		})
		ui.Show(manual.Get, func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				in := ui.TextInput(query).OnSubmit(search)
				look(in.Element).Label("番名").Style(s.Grow(1), s.MinWidth(0), s.Focused(s.BorderColor(accent))).Disabled(m.busy.Get)
				in.Focus()
				plainButton("搜索", nil, search).Disabled(func() bool { return m.busy.Get() || strings.TrimSpace(query.Get()) == "" })
			})
		})
		ui.DynamicOn(result.Get, func(found *releaseResults) {
			switch {
			case found == nil:
				ui.Text("搜索中…").Style(small)
			case found.err != nil:
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Text("查找资源失败").Style(small)
					button("重试", dressing{dress: link}, func() {
						find(found.query)
					})
				})
			case len(found.rows) == 0:
				ui.Text("未找到资源").Style(small)
			default:
				d.releaseList(found, selected, m)
			}
		})
		dialogError(msg)
		chosen := func() []domain.TorrentRelease {
			var items []domain.TorrentRelease
			if found := result.Get(); found != nil {
				states := d.downloads.list.Get().states
				for _, r := range found.rows {
					if selected.Has(r.Hash) && states[r.Hash] == "" {
						items = append(items, r.TorrentRelease)
					}
				}
			}
			return items
		}
		label := func() string {
			items := chosen()
			if len(items) == 0 {
				return "下载"
			}
			text := fmt.Sprintf("下载 %d 项", len(items))
			var total int64
			for _, r := range items {
				if r.Size <= 0 {
					return text
				}
				total += r.Size
			}
			return text + " · " + dataSize(total)
		}
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			plainButton("取消", nil, m.close).Disabled(m.busy.Get)
			accentButton(label, nil, func() { d.startDownloads(m, msg, sub, chosen(), "") }).Disabled(func() bool { return m.busy.Get() || len(chosen()) == 0 })
		})
		find("")
	}
	d.downloads.modal.open.Set(true)
}

func releaseFilter(values []string) *ui.Signal[int] {
	active := ui.NewSignal(0)
	ui.Row().ScrollbarAxes(false, false).Style(s.Width(s.Fill), s.Gap(4), s.Overflow(s.ScrollX), s.NoShrink(true)).Children(func() {
		for i, value := range append([]string{"全部"}, values...) {
			label := cmp.Or(value, "其他")
			on := func() bool { return active.Get() == i }
			ui.ButtonBase().Role(ui.RoleRadio).Checked(on).Label(label).OnClick(func() { active.Set(i) }).Style(s.NoShrink(true), s.MaxWidth(200), s.Height(32), s.Padding(0, 13), s.Radius(16), s.Hover(s.Background(wash)), s.Checked(s.Background(picked), s.TextColor(accent))).Children(func() {
				ui.Text(label).Style(cut).TooltipTruncated()
			})
		}
	})
	return active
}

func (d *desk) releaseList(found *releaseResults, selected *ui.Set[string], m *editDialog) {
	group := releaseFilter(found.groups)
	resolution := ui.NewSignal(0)
	if len(found.resolutions) > 1 {
		resolution = releaseFilter(found.resolutions)
	}
	rows := func() []releaseRow {
		g, z := group.Get(), resolution.Get()
		var rows []releaseRow
		for _, r := range found.rows {
			if (g == 0 || found.groups[g-1] == r.Group) && (z == 0 || found.resolutions[z-1] == r.resolution) {
				rows = append(rows, r)
			}
		}
		return rows
	}
	ui.Show(func() bool { return len(rows()) == 0 }, func() { ui.Text("未找到资源").Style(small) })
	list := ui.List(rows, func(r releaseRow) string { return r.Hash }, func(r releaseRow, _ ui.ListRow) {
		state := func() domain.DownloadState { return d.downloads.list.Get().states[r.Hash] }
		on := func() bool { return state() == "" && selected.Has(r.Hash) }
		ui.ButtonBase().Role(ui.RoleCheckBox).Checked(on).Label(r.Title).Disabled(func() bool { return m.busy.Get() || state() != "" }).OnClick(func() { selected.Toggle(r.Hash) }).Style(s.Width(s.Fill), s.Height(80), s.Padding(0, 10), s.Gap(12), s.Radius(10), s.Hover(s.Background(wash)), s.Checked(s.Background(picked)), s.Disabled(s.Opacity(1), s.TextColor(muted))).Children(func() {
			ui.DynamicOn(on, func(checked bool) {
				if checked {
					glyph(iconChecked, 18).Style(s.TextColor(accent))
				} else {
					glyph(iconCircle, 18).Style(s.TextColor(muted))
				}
			})
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4), s.TextAlign(s.Start)).Children(func() {
				ui.Text(r.Title).Style(strong, s.MaxLines(2), s.FixedLineHeight(19), s.TextAlign(s.Start)).TooltipTruncated()
				ui.Text(r.info).Style(small, cut, s.TextAlign(s.Start), s.FontFeatures("tnum"))
			})
			ui.Show(func() bool { return state() != "" }, func() {
				ui.Text(func() string { return downloadState(domain.Download{State: state()}) }).Style(small, s.NoShrink(true))
			})
		})
	}).RowHeight(80).Label("资源")
	list.Style(s.Width(s.Fill), s.Height(func() s.Length { return s.Px(max(140, min(400, d.c.Size().Get().Height-342))) }))
}
