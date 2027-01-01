package desktop

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
	"utsuri/internal/settings"
)

// Generation identifies a file. ID distinguishes repeated presentations for
// that file, including a close that arrives after its replacement opened.
type BarPopover struct {
	ID         uint64              `json:"id"`
	Generation playback.Generation `json:"generation"`
	Episodes   *barEpisodes        `json:"episodes,omitempty"`
	Danmaku    *barDanmaku         `json:"danmaku,omitempty"`
}

type barPanel struct {
	id         uint64
	generation playback.Generation
	action     BarAction
}

type barEpisodes struct {
	Message  string       `json:"message"`
	Versions []barVersion `json:"versions"`
	Rows     []barEpisode `json:"rows"`
}

type barVersion struct {
	ID        domain.AssetID `json:"id"`
	Title     string         `json:"title"`
	Detail    string         `json:"detail"`
	Current   bool           `json:"current"`
	Available bool           `json:"available"`
}

type barEpisode struct {
	ID          domain.EpisodeID `json:"id"`
	Name        string           `json:"name"`
	Title       string           `json:"title"`
	Current     bool             `json:"current"`
	Watched     bool             `json:"watched"`
	Unavailable string           `json:"unavailable"`
}

type barDanmaku struct {
	Show       bool           `json:"show"`
	Area       int            `json:"area"`
	Scale      int            `json:"scale"`
	Opacity    int            `json:"opacity"`
	Fixed      bool           `json:"fixed"`
	Merge      bool           `json:"merge"`
	Title      string         `json:"title"`
	Detail     string         `json:"detail"`
	Failure    string         `json:"failure"`
	Loading    bool           `json:"loading"`
	Online     bool           `json:"online"`
	Refresh    bool           `json:"refresh"`
	Manual     bool           `json:"manual"`
	Candidates []barCandidate `json:"candidates"`
}

type barCandidate struct {
	Key   int64  `json:"key"`
	Label string `json:"label"`
	ep    app.DanmakuEpisode
}

func (b *barBinding) setPanel(action BarAction) {
	old := b.panel.Peek().action
	if old == action {
		return
	}
	b.candidates = nil
	if action == BarNone {
		b.panel.Set(barPanel{})
		if b.anchor.Focused() {
			b.p.c.Blur()
		}
		b.p.keep(false)
		return
	}
	if old == BarNone {
		b.p.keep(true)
	}
	b.panel.Set(barPanel{b.request, b.p.snap.Peek().Generation, action})
	b.anchor.Focus()
}

func (b *barBinding) popoverContent() *BarPopover {
	opened := b.panel.Get()
	v := &BarPopover{ID: opened.id, Generation: opened.generation}
	switch opened.action {
	case BarEpisodes:
		v.Episodes = b.p.episodeChoices()
	case BarDanmaku:
		v.Danmaku = b.p.commentChoices()
	default:
		return nil
	}
	return v
}

func (b *barBinding) showPopover(v BarPopover) {
	// Providers can use the same episode ID. Never interpret a late
	// selection as the same row number in a replacement set of results.
	if d := v.Danmaku; d != nil {
		if !slices.EqualFunc(b.candidates, d.Candidates, func(a, b barCandidate) bool { return a.ep == b.ep }) {
			b.candidates = slices.Clone(d.Candidates)
			for i := range b.candidates {
				b.choice++
				b.candidates[i].Key = b.choice
			}
		}
		data := *d
		data.Candidates = b.candidates
		v.Danmaku = &data
	}
	if !b.view.Popover(v) {
		// An invisible or detached anchor cannot show a system popover.
		b.setPanel(BarNone)
	}
}

func (p *player) episodeChoices() *barEpisodes {
	v := &barEpisodes{Versions: []barVersion{}, Rows: []barEpisode{}}
	bill := p.bill.Get()
	if bill == nil {
		v.Message = "正在读取剧集"
		return v
	}
	if bill.series == nil || bill.ep == nil {
		v.Message = "文件待确认"
		return v
	}
	lib := p.shelf.Get()
	if len(bill.ep.Assets) > 1 {
		for _, a := range bill.ep.Assets {
			who, info, status := p.versionInfo(a)
			if a.Path == "" && status == "" {
				status = missingWord(false)
			}
			// A group can publish several encodes of the same resolution.
			if rev := a.Asset.Release.Version; rev > 0 {
				info = strings.Trim("v"+strconv.Itoa(rev)+" · "+info, " ·")
			}
			detail := strings.Trim(info+" · "+status, " ·")
			if n := a.Asset.Fingerprint.Size; n > 0 {
				detail = strings.Trim(detail+" · "+dataSize(n), " ·")
			}
			v.Versions = append(v.Versions, barVersion{
				ID: a.Asset.ID, Title: cmp.Or(who, "未命名版本"),
				Detail:  detail,
				Current: a.Path != "" && a.Path == bill.key, Available: a.Path != "",
			})
		}
	}
	eps := bill.eps
	if len(eps) == 0 {
		eps = []domain.EpisodeView{*bill.ep}
	}
	multiSeason := slices.ContainsFunc(eps, func(e domain.EpisodeView) bool {
		a, b := e.Episode.SeasonID, bill.ep.Episode.SeasonID
		if a == nil || b == nil {
			return a != b
		}
		return *a != *b
	})
	for _, e := range eps {
		row := barEpisode{
			ID: e.Episode.ID, Name: episodeName(e.Episode), Title: e.Episode.Title,
			Current: e.Episode.ID == bill.ep.Episode.ID, Watched: e.Watch.Watched,
		}
		if multiSeason && e.Season != nil {
			row.Name = seasonName(e.Season) + " " + row.Name
		}
		if local(e) == nil {
			row.Unavailable = lib.missingEpisode(&e)
			if len(e.Assets) == 0 {
				row.Unavailable = "无文件"
			}
		}
		v.Rows = append(v.Rows, row)
	}
	return v
}

func (p *player) commentChoices() *barDanmaku {
	d, prefs := &p.danmaku, p.prefs.Get()
	status, source, title := d.status.Get(), d.source.Get(), d.title.Get()
	v := &barDanmaku{
		Show: prefs.Danmaku, Area: prefs.DanmakuArea, Scale: prefs.DanmakuScale,
		Opacity: prefs.DanmakuOpacity, Fixed: prefs.DanmakuFixed, Merge: prefs.DanmakuMerge,
		Online: p.danmakuOnline(), Loading: status == danmakuLoading,
	}
	v.Manual = v.Online && d.origin.Get() == domain.OriginManual
	v.Refresh = v.Online || source == app.DanmakuFile || status == danmakuFailed
	if status == danmakuFailed {
		if v.Online {
			v.Failure = danmakuFailure(d.err.Get())
		} else {
			v.Failure = "无法读取弹幕文件"
		}
	}
	switch {
	case source == app.DanmakuFile:
		v.Title, v.Detail = "本地文件", plural(d.total.Get(), "条")
	case v.Online && source == app.DanmakuOnline:
		service := serviceName(d.service.Get())
		v.Title, v.Detail = cmp.Or(title, service), plural(d.total.Get(), "条")
		if title != "" {
			v.Detail = service + " · " + v.Detail
		}
	case !v.Online && p.keychain.Get().busy:
		v.Title = "正在读取钥匙串"
		v.Loading = true
	case v.Loading:
		v.Title = "正在获取弹幕"
	case status == danmakuFailed:
		v.Title = cmp.Or(title, "获取弹幕失败")
	case !v.Online:
		v.Title = "没有弹幕文件"
		if p.App.DanmakuAvailable() || p.Dandanplay.Supplied != nil || p.Dandanplay.ReadKeychain != nil {
			v.Detail = "在线匹配已关闭"
		}
	case d.unlisted.Get():
		v.Title = "B 站没有这部番剧"
	default:
		v.Title = "未匹配到弹幕"
		for _, ep := range d.candidates.Get() {
			if label := candidateLabel(ep); ep.ID > 0 && label != "" {
				v.Candidates = append(v.Candidates, barCandidate{Label: label + " · " + serviceName(ep.Service), ep: ep})
			}
		}
	}
	return v
}

func (b *barBinding) receivePopover(e BarEvent) {
	opened := b.panel.Peek()
	if e.Popover == 0 || opened.id != e.Popover || opened.generation != e.Generation {
		return
	}
	switch {
	case e.Action == BarDismiss:
		b.setPanel(BarNone)
		if e.Value == int64(opened.action) || e.Value == int64(opened.action+1) {
			b.view.Focus(BarAction(e.Value))
		}
	case opened.action == BarEpisodes:
		b.selectEpisode(e)
	case opened.action == BarDanmaku:
		b.adjustComments(e)
	}
}

func (b *barBinding) selectEpisode(e BarEvent) {
	p := b.p
	bill := p.bill.Peek()
	if bill == nil || bill.ep == nil || bill.series == nil || bill.key != p.snap.Peek().Item.Path || e.Value <= 0 {
		return
	}
	switch e.Action {
	case BarEpisode:
		if domain.EpisodeID(e.Value) == bill.ep.Episode.ID {
			b.setPanel(BarNone)
			return
		}
		for _, ep := range bill.eps {
			if ep.Episode.ID == domain.EpisodeID(e.Value) && local(ep) != nil {
				b.setPanel(BarNone)
				p.jump(ep)
				return
			}
		}
	case BarVersion:
		for _, a := range bill.ep.Assets {
			if a.Asset.ID == domain.AssetID(e.Value) && a.Path != "" && a.Path != bill.key {
				b.setPanel(BarNone)
				p.doFor(e.Generation, func(ctx context.Context, pb *app.Playback) error {
					return pb.SwitchVersion(ctx, a.Asset.ID)
				})
				return
			}
		}
	}
}

func (b *barBinding) adjustComments(e BarEvent) {
	p := b.p
	d := &p.danmaku
	if e.Action >= BarShowDanmaku && e.Action <= BarDanmakuMerge {
		before := p.prefs.Peek()
		if e.Action != BarShowDanmaku && !before.Danmaku {
			return
		}
		p.set(func(s *settings.Settings) {
			switch n := int(e.Value); {
			case e.Action == BarShowDanmaku && (n == 0 || n == 1):
				s.Danmaku = n != 0
			case e.Action == BarDanmakuArea && n >= 25 && n <= 100 && n%25 == 0:
				s.DanmakuArea = n
			case e.Action == BarDanmakuScale && n >= 50 && n <= 200:
				s.DanmakuScale = n
			case e.Action == BarDanmakuOpacity && n >= 20 && n <= 100:
				s.DanmakuOpacity = n
			case e.Action == BarDanmakuFixed && (n == 0 || n == 1):
				s.DanmakuFixed = n != 0
			case e.Action == BarDanmakuMerge && (n == 0 || n == 1):
				s.DanmakuMerge = n != 0
			}
		})
		if p.prefs.Peek() == before {
			// A failed write leaves the settings signal unchanged, but the
			// platform has already moved the thumb or flipped the switch.
			b.panel.Notify()
		}
		return
	}
	if e.Action == BarDanmakuSettings && p.OpenSettings != nil {
		b.setPanel(BarNone)
		p.openDanmakuSettings()
		return
	}
	if d.path == "" || d.path != p.snap.Peek().Item.Path {
		return
	}
	if !p.danmakuOnlinePeek() {
		if e.Action == BarDanmakuRefresh && d.status.Peek() != danmakuLoading &&
			(d.source.Peek() == app.DanmakuFile || d.status.Peek() == danmakuFailed) {
			p.loadDanmaku(false, nil)
		}
		return
	}
	switch e.Action {
	case BarDanmakuSearch:
		b.picker = e.Generation
		b.setPanel(BarNone)
		p.openDanmakuPicker()
	case BarDanmakuRefresh:
		if d.status.Peek() != danmakuLoading {
			p.refreshDanmaku()
		}
	case BarDanmakuRestore:
		if d.status.Peek() != danmakuLoading && d.origin.Peek() == domain.OriginManual {
			p.unlinkDanmaku()
		}
	case BarDanmakuCandidate:
		if d.status.Peek() != danmakuReady || d.source.Peek() != app.DanmakuNone {
			return
		}
		for _, c := range b.candidates {
			if c.Key == e.Value && slices.Contains(d.candidates.Peek(), c.ep) {
				p.chooseDanmaku(c.ep)
				return
			}
		}
	}
}
