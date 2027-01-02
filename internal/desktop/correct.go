package desktop

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
)

var episodeKinds = []string{
	string(domain.EpisodeRegular),
	string(domain.EpisodeMovie),
	string(domain.EpisodeSpecial),
	string(domain.EpisodeOVA),
	string(domain.EpisodeOAD),
	string(domain.EpisodeOpening),
	string(domain.EpisodeEnding),
	string(domain.EpisodeOther),
}

// assignForm holds the fields shared by the pending page and the correction
// dialog.
type assignForm struct {
	title  *ui.Signal[string]
	season *ui.Signal[string]
	number *ui.Signal[string]
	kind   *ui.Signal[string]
}

type assignTarget struct {
	title   string
	season  *int
	episode domain.Episode
}

func newAssignForm(title, season, number string, kind domain.EpisodeKind) *assignForm {
	if kind == "" {
		kind = domain.EpisodeRegular
	}
	return &assignForm{
		title:  ui.NewSignal(title),
		season: ui.NewSignal(season),
		number: ui.NewSignal(number),
		kind:   ui.NewSignal(string(kind)),
	}
}

func (f *assignForm) validate() (assignTarget, string) {
	n, err := strconv.ParseFloat(strings.TrimSpace(f.number.Peek()), 64)
	name := strings.TrimSpace(f.title.Peek())
	if name == "" || err != nil || !(n >= 0 && n < 1e5) {
		return assignTarget{}, "请填写番名和集数"
	}
	var in *int
	if text := strings.TrimSpace(f.season.Peek()); text != "" {
		v, err := strconv.Atoi(text)
		if err != nil || v < 0 || v > 999 {
			return assignTarget{}, "季只能填数字，可以留空"
		}
		in = &v
	}
	return assignTarget{
		title:   name,
		season:  in,
		episode: domain.Episode{Number: &n, Kind: domain.EpisodeKind(f.kind.Peek())},
	}, ""
}

func (d *desk) seriesTitles() []string {
	v := d.shelf.Get()
	if v == nil {
		return nil
	}
	// Autocomplete keys options by string, so duplicate titles must be collapsed.
	seen := make(map[string]bool, len(v.cards))
	out := make([]string, 0, len(v.cards))
	for _, c := range v.cards {
		if !seen[c.Series.Title] {
			seen[c.Series.Title] = true
			out = append(out, c.Series.Title)
		}
	}
	return out
}

// Build each control inside the same column as its caption. Adding a
// prebuilt element here would leave it outside the column in MyGo.
func assignField(text string, width float32, build func() ui.Element) {
	ui.Column().Style(s.Gap(6), s.MinWidth(0), s.When(width == 0, s.Grow(1), s.Basis(0)),
		s.When(width > 0, s.Width(width), s.NoShrink(true))).Children(func() {
		// The named control comes first in the focus tree. Its visual
		// caption sits above it and forwards a click to the control.
		in := build().Label(text).Style(s.Width(s.Fill), s.MinWidth(0), s.Focused(s.BorderColor(accent)))
		ui.Text(text).AccessHidden(true).OnClick(func() { in.Focus() }).Style(small, s.Order(-1), s.FontWeight(s.Medium))
	})
}

func (d *desk) assignTitleField(f *assignForm, send func()) *ui.TextInputElement {
	var in *ui.TextInputElement
	assignField("番剧", 0, func() ui.Element {
		in = ui.Autocomplete(f.title, d.seriesTitles).OnSubmit(send)
		return look(in.Element)
	})
	return in
}

func assignDetailFields(f *assignForm, send func()) {
	assignField("季", 72, func() ui.Element { return look(ui.TextInputBase(f.season).OnSubmit(send).Element) })
	assignField("集", 84, func() ui.Element { return look(ui.TextInputBase(f.number).OnSubmit(send).Element) })
	// The opening and ending labels differ only in their last character.
	assignField("类型", 104, func() ui.Element {
		return selectMenu(f.kind, func() []string { return episodeKinds }, kindName).Style(s.Margin(5, 0))
	})
}

func assignError(err error) string {
	if domain.CodeOf(err) == domain.CodeConflict {
		return "有多部同名番剧，请先重命名或合并"
	}
	return failure(err)
}

type correctReq struct {
	series domain.Series
	ep     domain.EpisodeView
	all    []domain.EpisodeView
}

// editDialog owns one modal layer for rename, merge and file-correction
// actions, mounted above dynamic subtrees so reloads do not dismiss it.
type editDialog struct {
	open    *ui.Signal[bool]
	busy    *ui.Signal[bool]
	rename  *domain.Series
	merge   *domain.SeriesCard
	correct *correctReq
}

func (d *desk) newEditDialog() *editDialog {
	return d.dialog(func(m *editDialog, panel ui.Element) {
		switch {
		case m.rename != nil:
			d.renameBody(panel, m, *m.rename)
		case m.merge != nil:
			d.mergeBody(panel, m, *m.merge)
		case m.correct != nil:
			d.correctBody(panel, m, *m.correct)
		}
	})
}

func (d *desk) dialog(body func(*editDialog, ui.Element)) *editDialog {
	m := &editDialog{open: ui.NewSignal(false), busy: ui.NewSignal(false)}
	// Keep the dialog open while a write is in flight.
	ui.Watch(m.open.Get, func(on, _ bool) {
		if !on && m.busy.Peek() {
			m.open.Set(true)
		}
	})
	ui.DialogBase(m.open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Align(s.Center), s.Justify(s.Center), s.Padding(24), s.Background(shade))
		panel.Style(
			s.MaxWidth(func() s.Length { return s.Px(max(280, d.c.Size().Get().Width-48)) }),
			s.Padding(24), s.Gap(16), s.Radius(20),
			s.Background(surface), s.BorderWidth(1), s.BorderColor(border), s.Shadow(lift), s.TextColor(ink),
			ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: menuTime, Ease: arrive}, ExitDuration: exitTime, ExitEase: ui.EaseIn}),
			s.Enter(s.Opacity(0), s.Scale(0.96)), s.Exit(s.Opacity(0), s.Scale(0.98)),
		)
		body(m, panel)
	})
	return m
}

func (m *editDialog) openRename(v domain.Series) {
	m.busy.Set(false)
	m.rename, m.merge, m.correct = &v, nil, nil
	m.open.Set(true)
}

func (m *editDialog) openMerge(c domain.SeriesCard) {
	m.busy.Set(false)
	m.rename, m.merge, m.correct = nil, &c, nil
	m.open.Set(true)
}

func (m *editDialog) openCorrect(v *detail, e domain.EpisodeView) {
	m.busy.Set(false)
	m.rename, m.merge, m.correct = nil, nil, &correctReq{series: v.card.Series, ep: e, all: v.eps}
	m.open.Set(true)
}

func (m *editDialog) close() {
	if !m.busy.Peek() {
		m.open.Set(false)
	}
}

func (d *desk) mergeUnavailable() bool {
	v := d.shelf.Peek()
	return v != nil && len(v.cards) < 2
}

func dialogError(msg *ui.Signal[string]) {
	ui.Show(func() bool { return msg.Get() != "" }, func() {
		ui.Text(msg.Get).Role(ui.RoleAlert).Style(s.FontSize(13), s.TextColor(danger), s.FixedLineHeight(19))
	})
}

func (d *desk) renameBody(panel ui.Element, m *editDialog, v domain.Series) {
	panel.Label("重命名").Style(s.Width(420))
	name := ui.NewSignal(v.Title)
	errMsg := ui.NewSignal("")
	initial := strings.TrimSpace(v.Title)
	canSave := func() bool {
		t := strings.TrimSpace(name.Get())
		return !m.busy.Get() && t != "" && t != initial
	}
	ui.Watch(name.Get, func(_, _ string) { errMsg.Set("") })
	save := func() {
		if m.busy.Peek() {
			return
		}
		trimmed := strings.TrimSpace(name.Peek())
		if trimmed == "" || trimmed == initial {
			return
		}
		m.busy.Set(true)
		errMsg.Set("")
		d.run(func(ctx context.Context) func() {
			err := d.App.RenameSeries(ctx, v.ID, trimmed)
			return func() {
				m.busy.Set(false)
				if err != nil {
					d.Logger.Error("rename series", "error", err)
					errMsg.Set(failure(err))
					return
				}
				m.open.Set(false)
				d.reload()
			}
		})
	}
	ui.Text("重命名").Role(ui.RoleHeading).Style(h2)
	in := ui.TextInput(name).OnSubmit(save)
	look(in.Element).Label("番名").Style(s.Width(s.Fill), s.Focused(s.BorderColor(accent)))
	in.Focus()
	in.SetTextSelection(0, utf8.RuneCountInString(v.Title))
	dialogError(errMsg)
	ui.Row().Style(s.Gap(8), s.Justify(s.End), s.MarginTop(4)).Children(func() {
		plainButton("取消", nil, m.close).Disabled(m.busy.Get)
		accentButton("保存", nil, save).Disabled(func() bool { return !canSave() })
	})
}

func (d *desk) mergeBody(panel ui.Element, m *editDialog, from domain.SeriesCard) {
	panel.Label("合并到其他番剧").Style(s.Width(504))
	query := ui.NewSignal("")
	chosen := ui.NewSignal[domain.SeriesID](0)
	dest := ui.NewSignal[*domain.SeriesCard](nil)
	errMsg := ui.NewSignal("")

	candidates := func() []domain.SeriesCard {
		v := d.shelf.Get()
		if v == nil {
			return nil
		}
		return filterMergeCards(v.cards, from.Series.ID, query.Get())
	}
	peekCandidates := func() []domain.SeriesCard {
		v := d.shelf.Peek()
		if v == nil {
			return nil
		}
		return filterMergeCards(v.cards, from.Series.ID, query.Peek())
	}
	pickChosen := func() *domain.SeriesCard {
		id := chosen.Peek()
		if id == 0 {
			return nil
		}
		for _, c := range peekCandidates() {
			if c.Series.ID == id {
				cc := c
				return &cc
			}
		}
		return nil
	}
	ui.Watch(query.Get, func(_, _ string) {
		if chosen.Peek() != 0 && pickChosen() == nil {
			chosen.Set(0)
		}
	})
	doMerge := func(target domain.SeriesCard) {
		if m.busy.Peek() {
			return
		}
		m.busy.Set(true)
		errMsg.Set("")
		d.run(func(ctx context.Context) func() {
			err := d.App.MergeSeries(ctx, target.Series.ID, from.Series.ID)
			return func() {
				m.busy.Set(false)
				if err != nil {
					d.Logger.Error("merge series", "error", err)
					errMsg.Set(failure(err))
					return
				}
				m.open.Set(false)
				d.afterMerge(from.Series.ID, target.Series.ID)
			}
		})
	}

	ui.DynamicOn(dest.Get, func(target *domain.SeriesCard) {
		if target != nil {
			fromName, toName := from.Series.Title, target.Series.Title
			if fromName == toName {
				fromName += "（" + mergeRowMeta(from) + "）"
				toName += "（" + mergeRowMeta(*target) + "）"
			}
			title := fmt.Sprintf("将“%s”合并到“%s”？", fromName, toName)
			panel.Label(title)
			ui.Column().Style(s.MaxHeight(240), s.Overflow(s.Scroll)).Children(func() {
				ui.Text(title).Role(ui.RoleHeading).Style(h3, s.NoShrink(true))
			})
			ui.Row().Role(ui.RoleAlert).Style(s.TextColor(danger), s.Gap(8)).Children(func() {
				glyph(iconAlert, 16)
				ui.Text("合并后原番剧会被删除，无法撤销").Style(s.FontSize(14), s.FixedLineHeight(20))
			})
			dialogError(errMsg)
			ui.Row().Style(s.Gap(8), s.Justify(s.End), s.MarginTop(4)).Children(func() {
				cancel := plainButton("取消", nil, m.close).Disabled(m.busy.Get)
				cancel.Focus()
				drawnButton("合并", dressing{dress: secondary, size: medium36}, func() { doMerge(*target) }).Style(s.TextColor(danger)).Disabled(m.busy.Get)
			})
			return
		}
		panel.Label("合并到其他番剧")
		ui.Text("合并到其他番剧").Role(ui.RoleHeading).Style(h2)
		var listEl ui.Element
		search := ui.TextInput(query).Placeholder("搜索番剧")
		search.OnTextKey(func(k ui.TextKey) bool {
			switch k.Key {
			case ui.KeyDown:
				list := peekCandidates()
				if len(list) == 0 {
					return false
				}
				if chosen.Peek() == 0 {
					chosen.Set(list[0].Series.ID)
				}
				if listEl.Valid() {
					listEl.Focus()
				}
				return true
			case ui.KeyEnter:
				if c := pickChosen(); c != nil {
					errMsg.Set("")
					dest.Set(c)
					return true
				}
				if list := peekCandidates(); len(list) == 1 {
					c := list[0]
					chosen.Set(c.Series.ID)
					errMsg.Set("")
					dest.Set(&c)
					return true
				}
			}
			return false
		})
		look(search.Element).Label("搜索番剧").Style(s.Width(s.Fill), s.Focused(s.BorderColor(accent)))
		search.Focus()

		ui.DynamicOn(func() int {
			if len(candidates()) == 0 {
				if strings.TrimSpace(query.Get()) != "" {
					return 1
				}
				return 2
			}
			return 0
		}, func(empty int) {
			if empty > 0 {
				text := "没有其他番剧"
				if empty == 1 {
					text = "没有匹配的番剧"
				}
				ui.Row().Style(center, s.Height(240), s.Width(s.Fill)).Children(func() {
					ui.Text(text).Style(s.FontSize(14), s.TextColor(muted))
				})
				return
			}
			list := ui.List(candidates, func(c domain.SeriesCard) domain.SeriesID { return c.Series.ID },
				func(c domain.SeriesCard, r ui.ListRow) {
					ui.Row().Style(s.Height(48), s.Padding(0, 12), s.Gap(12), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						ring(r.Selected)
						ui.Text(c.Series.Title).Style(strong, cut, s.Grow(1), s.MinWidth(0)).TooltipTruncated()
						ui.Text(mergeRowMeta(c)).Style(small, s.NoShrink(true), s.FontFeatures("tnum"))
					})
				}).
				RowHeight(48).Select(chosen).SelectionColor(picked).SelectionTextColor(ink).
				RowStyle(s.Radius(10)).RowLabel(mergeRowLabel).Label("选择目标番剧").
				OnActivate(func(c domain.SeriesCard) {
					chosen.Set(c.Series.ID)
					errMsg.Set("")
					cc := c
					dest.Set(&cc)
				})
			list.Style(s.Width(s.Fill), s.Height(240))
			listEl = list.Element
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.End), s.MarginTop(4)).Children(func() {
			plainButton("取消", nil, m.close)
			accentButton("继续", nil, func() {
				if c := pickChosen(); c != nil {
					errMsg.Set("")
					dest.Set(c)
				}
			}).Disabled(func() bool { return chosen.Get() == 0 })
		})
	})
}

func filterMergeCards(cards []domain.SeriesCard, exclude domain.SeriesID, query string) []domain.SeriesCard {
	q := strings.ToLower(strings.TrimSpace(query))
	var out []domain.SeriesCard
	for _, c := range cards {
		if c.Series.ID == exclude {
			continue
		}
		if q != "" && !seriesMatches(c.Series, q) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func seriesMatches(v domain.Series, q string) bool {
	if strings.Contains(strings.ToLower(v.Title), q) || strings.Contains(strings.ToLower(v.OriginalTitle), q) {
		return true
	}
	for _, a := range v.Aliases {
		if strings.Contains(strings.ToLower(a), q) {
			return true
		}
	}
	return false
}

func mergeRowMeta(c domain.SeriesCard) string {
	ep := fmt.Sprintf("%d 集", c.Episodes)
	if c.Series.Year > 0 {
		return fmt.Sprintf("%d 年，%s", c.Series.Year, ep)
	}
	return ep
}

func mergeRowLabel(c domain.SeriesCard) string {
	return c.Series.Title + "，" + mergeRowMeta(c)
}

func (d *desk) afterMerge(from, into domain.SeriesID) {
	delete(d.details, from)
	delete(d.details, into)
	delete(d.scrolls, seriesScroll(from))
	d.trail = slices.DeleteFunc(d.trail, func(r route) bool {
		return r.page == pageSeries && r.series == from
	})
	if now := d.at.Peek(); now.page == pageSeries && now.series == from {
		if n := len(d.trail); n > 0 && d.trail[n-1].page == pageSeries && d.trail[n-1].series == into {
			d.trail = d.trail[:n-1]
		}
		d.back.Set(len(d.trail))
		d.turn = pageIn
		d.at.Set(route{page: pageSeries, series: into})
	} else {
		d.back.Set(len(d.trail))
	}
	d.reload()
}

func (d *desk) leaveMissingSeries(id domain.SeriesID) {
	delete(d.details, id)
	delete(d.scrolls, seriesScroll(id))
	d.trail = slices.DeleteFunc(d.trail, func(r route) bool {
		return r.page == pageSeries && r.series == id
	})
	d.back.Set(len(d.trail))
	if now := d.at.Peek(); now.page == pageSeries && now.series == id {
		if len(d.trail) > 0 {
			d.goBack()
		} else {
			d.open(route{page: pageLibrary})
		}
	}
}

func (d *desk) correctBody(panel ui.Element, m *editDialog, req correctReq) {
	panel.Label("更正识别").Style(s.Width(480))
	initial := req.ep.Assets[0].Asset.ID
	if a := local(req.ep); a != nil {
		initial = a.Asset.ID
	}
	pickedAsset := ui.NewSignal(initial)

	season := ""
	if req.ep.Season != nil && req.ep.Season.Number != nil {
		season = strconv.Itoa(*req.ep.Season.Number)
	}
	num := ""
	if req.ep.Episode.Number != nil {
		num = number(*req.ep.Episode.Number)
	} else if req.ep.Episode.Absolute != nil {
		num = number(*req.ep.Episode.Absolute)
	}
	form := newAssignForm(req.series.Title, season, num, req.ep.Episode.Kind)
	errMsg := ui.NewSignal("")
	ui.Watch(func() [5]string {
		return [5]string{form.title.Get(), form.season.Get(), form.number.Get(), form.kind.Get(), strconv.FormatInt(int64(pickedAsset.Get()), 10)}
	}, func(_, _ [5]string) { errMsg.Set("") })

	save := func() {
		if m.busy.Peek() {
			return
		}
		target, msg := form.validate()
		if msg != "" {
			errMsg.Set(msg)
			return
		}
		assetID := pickedAsset.Peek()
		m.busy.Set(true)
		errMsg.Set("")
		d.run(func(ctx context.Context) func() {
			err := d.App.AssignByTitle(ctx, assetID, target.title, target.episode, target.season)
			return func() {
				m.busy.Set(false)
				if err != nil {
					d.Logger.Error("assign asset", "error", err)
					errMsg.Set(assignError(err))
					return
				}
				m.open.Set(false)
				d.reload()
			}
		})
	}

	ui.Text("更正识别").Role(ui.RoleHeading).Style(h2)
	if len(req.ep.Assets) == 1 {
		a := req.ep.Assets[0]
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(a.Asset.OriginalName).TruncateMiddle().Tooltip(home(a.Path)).Style(body, s.TextColor(muted), cut, s.Grow(1), s.MinWidth(0))
			ui.DynamicOn(func() string { return d.shelf.Get().assetProblem(a.Asset.ID) }, func(problem string) {
				if problem != "" {
					ui.Text(problem).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(muted), s.NoShrink(true))
				}
			})
		})
	} else {
		ui.Column().Style(s.Gap(4), s.MaxHeight(160), s.Overflow(s.Scroll)).Children(func() {
			for _, av := range req.ep.Assets {
				id := av.Asset.ID
				d.assetOption(av, func() bool { return pickedAsset.Get() == id }, func() { pickedAsset.Set(id) }).Tooltip(av.Asset.OriginalName)
			}
		})
	}
	ui.DynamicOn(func() int {
		return len(coveredEpisodes(req.all, pickedAsset.Get()))
	}, func(n int) {
		if n > 1 {
			ui.Row().Role(ui.RoleAlert).Style(s.Gap(8), s.Align(s.Center), s.Padding(10, 12), s.Radius(10), s.Background(wash), s.TextColor(danger)).Children(func() {
				glyph(iconAlert, 16)
				ui.Text(fmt.Sprintf("当前对应 %d 集，保存后只保留 1 集", n)).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Grow(1), s.MinWidth(0))
			})
		}
	})
	ui.Column().Style(s.Gap(12), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Width(s.Fill)).Children(func() {
			d.assignTitleField(form, save).Focus()
		})
		ui.Row().Style(s.Gap(12), s.Width(s.Fill)).Children(func() {
			assignDetailFields(form, save)
		})
	})
	dialogError(errMsg)
	ui.Row().Style(s.Gap(8), s.Justify(s.End), s.MarginTop(4)).Children(func() {
		plainButton("取消", nil, m.close).Disabled(m.busy.Get)
		accentButton("保存", nil, save).Disabled(m.busy.Get)
	})
}

func (d *desk) assetOption(a domain.AssetView, on func() bool, do func()) ui.Element {
	who := a.Asset.Release.Group
	if who == "" {
		who = a.Asset.OriginalName
	}
	rel := release(a.Asset.Release, a.Asset.Info)
	lang := languages(a.Asset.Release.SubtitleLangs)
	text := ui.NewMemo(func() string {
		if problem := d.shelf.Get().assetProblem(a.Asset.ID); problem != "" {
			return problem
		}
		return lang
	})
	label := who
	if rel != "" {
		label += "，" + rel
	}
	return option(who, on, do, func() {
		if rel != "" {
			ui.Text(rel).Style(small, s.NoShrink(true))
		}
		ui.Show(func() bool { return text.Get() != "" }, func() {
			ui.Text(text.Get).Style(s.FontSize(12), s.FontWeight(s.Medium), s.NoShrink(true), s.TextColor(ink))
		})
	}).Label(func() string {
		if sub := text.Get(); sub != "" {
			return label + "，" + sub
		}
		return label
	})
}

func coveredEpisodes(eps []domain.EpisodeView, id domain.AssetID) []domain.EpisodeView {
	var out []domain.EpisodeView
	for _, ep := range eps {
		for _, a := range ep.Assets {
			if a.Asset.ID == id {
				out = append(out, ep)
				break
			}
		}
	}
	return out
}
