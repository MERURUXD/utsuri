package desktop

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

// The user's range survives a change of version, including gaps. Only
// resolved, checked cells contribute bytes or requests to the submitted list.
type episodeSelection struct {
	version   domain.DownloadVersion
	wanted    map[int]bool
	overrides map[int]domain.DownloadVersion
	anchor    int // index into the immutable, ascending episode table
}

type episodePicker struct {
	plan      *ui.Signal[*app.DownloadChoices]
	selection *ui.Signal[*episodeSelection]
	remember  *ui.Signal[bool]
	view      *ui.Memo[*episodeView]
	target    int // Bangumi episode ID, zero when opened from the header
}

type episodeCell struct {
	number           float64
	status           string
	options          map[domain.DownloadVersion]domain.TorrentRelease
	version          domain.DownloadVersion
	checked, changed bool
}

type episodeView struct {
	cells            []episodeCell
	groups           []string
	versions         map[string][]domain.DownloadVersion
	coverage         map[domain.DownloadVersion]int
	available, total int
	items            []domain.TorrentRelease
	gaps, chosen     []float64
	focus            int
}

func newEpisodePicker(d *desk, target int) *episodePicker {
	p := &episodePicker{
		plan:      ui.NewSignal[*app.DownloadChoices](nil),
		selection: ui.NewSignal[*episodeSelection](nil),
		remember:  ui.NewSignal(true), target: target,
	}
	inventory := ui.NewMemo(func() *[]episodeCell {
		plan := p.plan.Get()
		if plan == nil {
			return nil
		}
		cells := episodeCells(plan, d.downloads.list.Get().items)
		return &cells
	})
	p.view = ui.NewMemo(func() *episodeView {
		cells := inventory.Get()
		if cells == nil || p.selection.Get() == nil {
			return nil
		}
		return selectedEpisodes(*cells, p.selection.Get())
	})
	return p
}

func episodeCells(plan *app.DownloadChoices, downloads []domain.Download) []episodeCell {
	queued := plan.Queued(downloads)
	failed := make(map[string]bool)
	for _, d := range downloads {
		if d.FailedTransfer() {
			failed[d.Hash] = true
		}
	}
	cells := make([]episodeCell, len(plan.Episodes))
	for i, e := range plan.Episodes {
		cell := &cells[i]
		cell.number = e.Number
		switch {
		case e.File == domain.FileReady:
			cell.status = "已入库"
		case e.File == domain.FileOffline:
			cell.status = "硬盘离线"
		case queued[e.Number] != "":
			cell.status = downloadState(domain.Download{State: queued[e.Number]})
		case e.Upcoming:
			cell.status = "未播出"
		}
		cell.options = make(map[domain.DownloadVersion]domain.TorrentRelease)
		for _, o := range e.Options {
			if cell.options[o.Version].Hash == "" && !failed[o.Release.Hash] {
				cell.options[o.Version] = o.Release
			}
		}
		if cell.status == "" && len(e.Options) > 0 && len(cell.options) == 0 {
			cell.status = "下载失败"
		}
	}
	return cells
}

func (p *episodePicker) load(plan *app.DownloadChoices, downloads []domain.Download, saved domain.DownloadVersion, rule domain.FollowRule) bool {
	if plan == nil || len(plan.Episodes) == 0 {
		return false
	}
	cells := episodeCells(plan, downloads)
	s := &episodeSelection{wanted: make(map[int]bool), overrides: make(map[int]domain.DownloadVersion), anchor: -1}
	for i, c := range cells {
		if c.status == "" && (p.target == 0 || p.target == plan.Episodes[i].ID) {
			s.wanted[i] = true
			if p.target > 0 {
				s.anchor = i
			}
		}
	}
	view := selectedEpisodes(cells, s)
	if len(view.groups) == 0 {
		return false
	}
	s.version = view.versions[view.groups[0]][0]
	// A deliberately remembered version applies to manual picks only.
	// Use an existing follow as the initial choice until there is one.
	if saved.Group == "" && rule.Group != "" {
		s.version = domain.DownloadVersion{Group: rule.Group, Resolution: rule.Resolution, Languages: rule.Language}
		for _, g := range view.groups {
			if app.SameDownloadGroup(g, rule.Group) {
				s.version.Group = g
				for _, v := range view.versions[g] {
					if app.MatchesRule(v, rule) {
						s.version = v
						break
					}
				}
				break
			}
		}
	} else if saved.Group != "" {
		s.version = saved
		for _, g := range view.groups {
			if app.SameDownloadGroup(g, saved.Group) {
				s.version.Group = g
				break
			}
		}
	}
	p.plan.Set(plan)
	p.selection.Set(s)
	return true
}

func selectedEpisodes(cells []episodeCell, choice *episodeSelection) *episodeView {
	v := &episodeView{cells: slices.Clone(cells), versions: make(map[string][]domain.DownloadVersion), coverage: make(map[domain.DownloadVersion]int), focus: -1}
	count := make(map[domain.DownloadVersion]int)
	if choice.version.Group != "" {
		count[choice.version] = 0
	}
	for i := range v.cells {
		c := &v.cells[i]
		if c.status == "" {
			v.available++
		}
		requested := choice.wanted[i] && c.status == ""
		for key := range c.options {
			count[key]++
			if requested {
				v.coverage[key]++
			}
		}
		c.version, c.changed = choice.overrides[i]
		if !c.changed {
			c.version = choice.version
		}
		if !requested {
			continue
		}
		v.total++
		if r, ok := c.options[c.version]; ok {
			c.checked = true
			v.items = append(v.items, r)
			v.chosen = append(v.chosen, c.number)
		} else {
			v.gaps = append(v.gaps, c.number)
			if v.focus < 0 || i == choice.anchor || len(v.cells[v.focus].options) == 0 {
				v.focus = i
			}
		}
	}
	if i := choice.anchor; i >= 0 && choice.wanted[i] && v.cells[i].status == "" && v.focus < 0 {
		v.focus = i
	}
	if v.total == 0 {
		v.coverage = count
	}
	for version := range count {
		if len(v.versions[version.Group]) == 0 {
			v.groups = append(v.groups, version.Group)
		}
		v.versions[version.Group] = append(v.versions[version.Group], version)
	}
	for _, g := range v.groups {
		slices.SortFunc(v.versions[g], func(a, b domain.DownloadVersion) int {
			return cmp.Or(cmp.Compare(v.coverage[b], v.coverage[a]), compareVersions(a, b))
		})
	}
	slices.SortFunc(v.groups, func(a, b string) int {
		av, bv := v.versions[a][0], v.versions[b][0]
		return cmp.Or(cmp.Compare(v.coverage[bv], v.coverage[av]), cmp.Compare(a, b))
	})
	return v
}

// Prefer a known high resolution, bilingual text tracks and soft subtitles
// only after comparing actual coverage. Stable ties make reloads predictable.
func compareVersions(a, b domain.DownloadVersion) int {
	score := func(v domain.DownloadVersion) int {
		n, _ := strconv.Atoi(strings.TrimSuffix(v.Resolution, "p"))
		n *= 100
		if strings.Contains(v.Languages, "zh-Hans") {
			n += 20
		}
		if strings.Contains(v.Languages, "zh-Hant") {
			n += 10
		}
		if v.Subtitles == "soft" {
			n += 5
		}
		if v.Languages != "" {
			n++
		}
		return n
	}
	return cmp.Or(
		cmp.Compare(score(b), score(a)),
		cmp.Compare(a.Resolution, b.Resolution),
		cmp.Compare(a.Languages, b.Languages),
		cmp.Compare(a.Subtitles, b.Subtitles),
		cmp.Compare(a.VideoCodec, b.VideoCodec),
		cmp.Compare(a.Source, b.Source),
		cmp.Compare(a.BitDepth, b.BitDepth),
		cmp.Compare(a.Group, b.Group),
	)
}

func (p *episodePicker) edit(change func(*episodeSelection)) {
	s := *p.selection.Peek()
	s.wanted = maps.Clone(s.wanted)
	s.overrides = maps.Clone(s.overrides)
	change(&s)
	p.selection.Set(&s)
}

func (p *episodePicker) choose(v domain.DownloadVersion) {
	if p.selection.Peek().version == v {
		return
	}
	p.edit(func(s *episodeSelection) {
		s.version = v
		clear(s.overrides)
	})
}

func (p *episodePicker) fill(all bool) {
	p.edit(func(s *episodeSelection) {
		clear(s.wanted)
		s.anchor = -1
		if !all {
			clear(s.overrides)
			return
		}
		for i, c := range p.view.Peek().cells {
			if c.status == "" {
				s.wanted[i] = true
			}
		}
	})
}

func (p *episodePicker) toggle(i int, extend bool) {
	cells := p.view.Peek().cells
	if cells[i].status != "" {
		return
	}
	p.edit(func(s *episodeSelection) {
		if extend && s.anchor >= 0 {
			for j := min(i, s.anchor); j <= max(i, s.anchor); j++ {
				if cells[j].status == "" {
					s.wanted[j] = true
				}
			}
		} else if cells[i].checked {
			delete(s.wanted, i)
			delete(s.overrides, i)
		} else {
			s.wanted[i] = true
		}
		s.anchor = i
	})
}

func (p *episodePicker) replace(i int, v domain.DownloadVersion) {
	c := p.view.Peek().cells[i]
	if c.status != "" || (v.Group != "" && c.options[v].Hash == "") {
		return
	}
	p.edit(func(s *episodeSelection) {
		s.anchor = i
		s.wanted[i] = true
		if v.Group == "" || v == s.version {
			delete(s.overrides, i)
		} else {
			s.overrides[i] = v
		}
	})
}

func (p *episodePicker) retryOnly(remaining map[string]bool) {
	cells := p.view.Peek().cells
	p.edit(func(s *episodeSelection) {
		s.anchor = -1
		for i := range s.wanted {
			if !remaining[cells[i].options[cells[i].version].Hash] {
				delete(s.wanted, i)
				delete(s.overrides, i)
			} else if s.anchor < 0 || i < s.anchor {
				s.anchor = i
			}
		}
	})
}

func versionLabel(v domain.DownloadVersion) string {
	var parts []string
	if v.Resolution != "" {
		parts = append(parts, v.Resolution)
	}
	langs := ""
	for _, tag := range []struct{ code, label string }{{"zh-Hans", "简"}, {"zh-Hant", "繁"}, {"zh", "中"}, {"ja", "日"}, {"en", "英"}} {
		if slices.Contains(strings.Split(v.Languages, ","), tag.code) {
			langs += tag.label
		}
	}
	switch langs {
	case "简", "繁":
		langs += "体"
	case "中", "日", "英":
		langs += "文"
	}
	switch v.Subtitles {
	case "soft":
		langs += "内封"
	case "hard":
		langs += "内嵌"
	case "external":
		langs += "外挂"
	}
	if langs != "" {
		parts = append(parts, langs)
	}
	if v.Source != "" {
		parts = append(parts, v.Source)
	}
	codec := strings.ToUpper(v.VideoCodec)
	if v.BitDepth > 0 {
		codec = strings.TrimSpace(fmt.Sprintf("%s %dbit", codec, v.BitDepth))
	}
	if codec != "" {
		parts = append(parts, codec)
	}
	return cmp.Or(strings.Join(parts, " · "), "未标注")
}

func episodeRanges(numbers []float64) string {
	var parts []string
	for i := 0; i < len(numbers); i++ {
		first := i
		for i+1 < len(numbers) && numbers[i]+1 == numbers[i+1] {
			i++
		}
		text := number(numbers[first])
		if i > first {
			text += "–" + number(numbers[i])
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "、")
}

func downloadLabel(items []domain.TorrentRelease, unit string) string {
	if len(items) == 0 {
		return "下载"
	}
	text := fmt.Sprintf("下载 %d %s", len(items), unit)
	var total int64
	for _, r := range items {
		if r.Size <= 0 || total+r.Size < total {
			return text
		}
		total += r.Size
	}
	return text + " · " + dataSize(total)
}
