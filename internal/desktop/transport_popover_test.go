package desktop

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
	"utsuri/internal/settings"
)

func attachTestBar(r *rig) *testBar {
	b := &testBar{}
	r.desk.NewTransport = func(send func(BarEvent)) Transport {
		b.send = send
		return b
	}
	return b
}

func TestNativePopoverShowsLinkedEpisodeTitles(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{"星海/星海 - 01.mkv": "first", "星海/星海 - 02.mkv": "second"}, nil)
	b := attachTestBar(r)
	r.see("开始播放")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	_, err := r.app.SaveMetadata(t.Context(), domain.Metadata{
		SeriesID: id, Origin: domain.OriginManual, Season: 1,
		Subject: domain.Subject{ID: 13, Title: "星海", Episodes: 2},
		Episodes: []domain.SubjectEpisode{
			{ID: 101, Title: "星光", Number: 1, Sort: 1, Kind: domain.EpisodeRegular},
			{ID: 102, Title: "港口", Number: 2, Sort: 2, Kind: domain.EpisodeRegular},
		},
	}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := startOnlinePlayer(t, r)
	wakePlayerControls(r)
	b.press(BarEpisodes, 0)
	r.until("episode titles", func() bool { return b.panel.Episodes != nil })
	rows := b.panel.Episodes.Rows
	if len(rows) != 2 || rows[0].Title != "星光" || rows[1].Title != "港口" || p.bill.Peek().ep.Episode.Title != "星光" {
		t.Fatal(rows)
	}
}

func TestNativePopoverEpisodesAndVersions(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{
		"星海/[甲组] 星海 - 01 [1080p HEVC].mkv": "first version",
		"星海/[乙组] 星海 - 01 [720p AVC].mkv":   "second version",
		"星海/[乙组] 星海 - 02 [720p AVC].mkv":   "next episode",
	}, nil)
	b := attachTestBar(r)
	r.see("开始播放")
	r.press("开始播放")
	p, m := r.desk.player.Peek(), nextMock(r)
	r.until("first file", func() bool { return b.state.Playing && p.bill.Peek() != nil })
	wakePlayerControls(r)
	bill := p.bill.Peek()
	p.bill.Set(nil)
	b.press(BarEpisodes, 0)
	r.until("loading list", func() bool { return b.panel.Episodes != nil })
	if b.panel.Episodes.Message != "正在读取剧集" {
		t.Fatal("unresolved metadata reported a missing file")
	}
	p.bill.Set(&billing{key: bill.key})
	r.Frame()
	if b.panel.Episodes.Message != "文件待确认" {
		t.Fatal("unknown file has episode choices")
	}
	data := *bill
	active := *bill.ep
	active.Assets = slices.Clone(active.Assets)
	active.Assets[0].Asset.Release.Version = 2
	active.Assets[0].Asset.Fingerprint.Size = 450 << 20
	data.ep = &active
	data.eps = slices.Clone(bill.eps)
	data.eps[0].Watch.Watched = true
	data.eps[1].Episode.Title = "星光"
	data.eps[1].Assets = slices.Clone(data.eps[1].Assets)
	data.eps[1].Assets[0].Path = ""
	data.eps = append(data.eps, domain.EpisodeView{Episode: domain.Episode{ID: 101}})
	p.bill.Set(&data)
	r.Frame()
	list := b.panel.Episodes
	if len(list.Versions) != 2 || !strings.Contains(list.Versions[0].Detail, "v2") ||
		!strings.Contains(list.Versions[0].Detail, "450 MB") {
		t.Fatalf("missing release details = %+v", list.Versions)
	}
	if len(list.Rows) != 3 || !list.Rows[0].Watched || list.Rows[1].Title != "星光" ||
		list.Rows[1].Unavailable != "文件缺失" || list.Rows[2].Unavailable != "无文件" {
		t.Fatalf("episode states = %+v", list)
	}
	b.selectRow(BarEpisode, int64(list.Rows[1].ID))
	b.selectRow(BarVersion, 999)
	r.Frame()
	if b.state.Active != BarEpisodes || len(m.State().Opens) != 1 {
		t.Fatal("invalid choice affected playback")
	}
	p.bill.Set(bill)
	r.Frame()
	v := b.panel.Episodes.Versions
	if len(v) != 2 || v[0].Current == v[1].Current || !v[0].Available || !v[1].Available || v[0].Detail == v[1].Detail {
		t.Fatalf("versions = %+v", v)
	}
	body, err := json.Marshal(b.panel)
	if err != nil || strings.Contains(string(body), r.dir) {
		t.Fatalf("popover serialization leaked a file path: %v", err)
	}
	target := v[0]
	if target.Current {
		target = v[1]
	}
	first := b.panel
	b.selectRow(BarVersion, int64(target.ID))
	r.until("replacement", func() bool { return b.state.Playing && b.state.Generation > first.Generation && p.bill.Peek() != nil })
	if p.hold.Peek() != 0 || len(m.State().Opens) != 2 || p.snap.Peek().Item.Path == bill.key {
		t.Fatal("version selection did not switch the active file")
	}
	b.press(BarEpisodes, 0)
	r.until("reopened", func() bool { return b.state.Active == BarEpisodes })
	for _, row := range b.panel.Episodes.Versions {
		if row.Current != (row.ID == target.ID) {
			t.Fatal("wrong current version")
		}
	}
	b.send(BarEvent{Action: BarEpisode, Generation: first.Generation, Popover: first.ID, Value: int64(list.Rows[1].ID)})
	r.Frame()
	if b.state.Active != BarEpisodes || p.hold.Peek() != 1 {
		t.Fatal("late old generation changed the replacement")
	}
}

func TestNativePopoverSendsOnlyDiscreteChanges(t *testing.T) {
	r, p, _, b := barPlayer(t)
	b.press(BarEpisodes, 0)
	r.until("panel", func() bool { return b.panel.Episodes != nil })
	before := b.shown
	// The session coalesces engine samples. Drive the same UI update it
	// publishes, one per frame, to exercise every transport binding.
	for i := 1; i <= 30; i++ {
		s := p.snap.Peek()
		s.Position = time.Duration(i) * 200 * time.Millisecond
		p.apply(playback.Update{Snapshot: s, Kind: playback.UpdatePosition})
		r.Frame()
		if b.actual != s.Position {
			t.Fatal("time did not reach the transport")
		}
	}
	r.Resize(900, 600)
	r.SetTitleBar(ui.TitleBar{})
	r.Frame()
	if b.shown != before || !b.state.Fullscreen || b.state.Bottom != playerBottom(600) || p.hold.Peek() != 1 {
		t.Fatalf("time or resize resent episode list: %d -> %d", before, b.shown)
	}
	beforeSwitch := b.panel
	p.advance()
	r.until("new episode", func() bool { return b.state.Generation > beforeSwitch.Generation && b.state.Playing })
	if b.state.Active != BarNone || p.hold.Peek() != 0 || b.shown != before {
		t.Fatal("the previous list followed a new episode")
	}
}

func TestNativePopoverDismissalAndTab(t *testing.T) {
	r, p, _, b := barPlayer(t)
	b.reject = true
	b.press(BarEpisodes, 0)
	r.Frame()
	if b.shown == 0 || b.state.Active != BarNone || p.hold.Peek() != 0 {
		t.Fatal("failed show left the idle timer suspended")
	}
	b.reject = false
	for _, target := range []BarAction{BarDanmaku, BarUpscale} {
		b.press(BarDanmaku, 0)
		r.until("comments", func() bool { return b.state.Active == BarDanmaku })
		b.selectRow(BarDismiss, int64(target))
		r.Frame()
		if b.focused != target || b.state.Active != BarNone || p.hold.Peek() != 0 {
			t.Fatalf("focus after dismissal = %d, want %d", b.focused, target)
		}
	}
	prior := b.panel
	b.press(BarDanmaku, 0)
	r.Frame()
	b.send(BarEvent{Action: BarShowDanmaku, Generation: prior.Generation, Popover: prior.ID, Value: 0})
	b.send(BarEvent{Action: BarDismiss, Generation: prior.Generation, Popover: prior.ID})
	b.press(BarShowDanmaku, 0)
	r.Frame()
	if b.panel.ID == prior.ID || b.state.Active != BarDanmaku || !r.prefs.Get().Danmaku {
		t.Fatal("a previous presentation or an unscoped action edited the current one")
	}
	r.Key(0, ui.KeyTab)
	if b.focused != BarUpscale || p.hold.Peek() != 0 {
		t.Fatal("Tab during focus transfer did not continue past the panel")
	}
	b.press(BarEpisodes, 0)
	r.Frame()
	r.Key(ui.Shift, ui.KeyTab)
	if b.focused != BarEpisodes || p.hold.Peek() != 0 {
		t.Fatal("reverse Tab during focus transfer missed the trigger")
	}
	b.press(BarDanmaku, 0)
	r.Frame()
	r.press("返回")
	r.until("native detach", func() bool { return b.closed })
	b.selectRow(BarShowDanmaku, 0)
	r.Frame()
	if !r.prefs.Get().Danmaku || r.desk.player.Peek() != nil {
		t.Fatal("callback from a closed popover affected the next session")
	}
}

func TestNativePopoverPreferencesAndConsent(t *testing.T) {
	r, p, _, b := barPlayer(t)
	b.press(BarDanmaku, 0)
	r.until("offline", func() bool { return b.panel.Danmaku != nil && !b.panel.Danmaku.Loading })
	if b.panel.Danmaku.Online || b.panel.Danmaku.Title != "没有弹幕文件" {
		t.Fatalf("offline state = %+v", b.panel.Danmaku)
	}
	for action, value := range map[BarAction]int64{
		BarDanmakuScale: 125, BarDanmakuOpacity: 35, BarDanmakuArea: 100, BarDanmakuFixed: 0, BarDanmakuMerge: 0,
	} {
		b.selectRow(action, value)
		r.Frame()
	}
	s := r.prefs.Get()
	if s.DanmakuScale != 125 || s.DanmakuOpacity != 35 || s.DanmakuArea != 100 || s.DanmakuFixed || s.DanmakuMerge {
		t.Fatalf("saved settings = %+v", s)
	}
	reopened, err := settings.Open(filepath.Join(r.dir, "settings.json"))
	if err != nil || reopened.Get() != s {
		t.Fatalf("settings did not survive reopening: %v", err)
	}
	b.selectRow(BarDanmakuArea, 13)
	b.selectRow(BarDanmakuOpacity, 1)
	b.selectRow(BarDanmakuScale, 210)
	b.selectRow(BarDanmakuSearch, 0)
	b.selectRow(BarDanmakuRefresh, 0)
	r.Frame()
	if r.prefs.Get() != s || p.danmaku.picker.Peek() {
		t.Fatal("invalid value or offline search changed player state")
	}
	b.selectRow(BarShowDanmaku, 0)
	b.selectRow(BarDanmakuScale, 150)
	r.Frame()
	if b.panel.Danmaku.Show || r.prefs.Get().DanmakuScale != 125 {
		t.Fatal("disabled comments still accept style changes")
	}
	p.set(func(s *settings.Settings) { s.Danmaku, s.DanmakuScale = true, 95 })
	r.Frame()
	if !b.panel.Danmaku.Show || b.panel.Danmaku.Scale != 95 {
		t.Fatal("popover missed a separate settings change")
	}
	settingsOpened := false
	p.OpenSettings = func() { settingsOpened = true }
	b.selectRow(BarDanmakuSettings, 0)
	r.Frame()
	if !settingsOpened || p.settingsTab.Peek() != danmakuTab || p.hold.Peek() != 0 || b.state.Active != BarNone {
		t.Fatal("settings handoff kept the popover open")
	}
}

func TestNativePopoverCandidatesRetriesAndSearch(t *testing.T) {
	var calls atomic.Int32
	rt := testRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v2/match":
			return fakeResponse(200, `{"isMatched":false,"matches":[{"episodeId":101,"animeTitle":"星海","episodeTitle":"第1话"}]}`), nil
		case "/api/v2/comment/101":
			switch calls.Add(1) {
			case 1:
				return fakeResponse(200, `{"comments":[{"p":"1,1,16777215,u","m":"甲"}]}`), nil
			case 2:
				return nil, errors.New("offline")
			default:
				return fakeResponse(200, `{"comments":[{"p":"1,1,16777215,u","m":"甲"},{"p":"2,1,16777215,u","m":"乙"}]}`), nil
			}
		case "/api/v2/search/episodes":
			return fakeResponse(200, `{"animes":[]}`), nil
		}
		t.Errorf("unexpected request: %s", req.URL.Path)
		return fakeResponse(404, ""), nil
	})
	r := newOnlineRig(t, rt, true, "星海")
	b := attachTestBar(r)
	p := startOnlinePlayer(t, r)
	wakePlayerControls(r)
	b.press(BarDanmaku, 0)
	r.until("candidates", func() bool { return b.panel.Danmaku != nil && len(b.panel.Danmaku.Candidates) == 1 })
	first := b.panel.Danmaku.Candidates[0].Key
	p.danmaku.candidates.Set([]app.DanmakuEpisode{
		{ID: 101, Service: domain.Bilibili, Anime: "星海", Title: "第 2 集"},
		{ID: 101, Service: domain.Dandanplay, Anime: "星海", Title: "第 1 集"},
	})
	r.Frame()
	options := b.panel.Danmaku.Candidates
	if len(options) != 2 || options[0].Key == options[1].Key || options[0].Key == first || !strings.Contains(options[0].Label, "B 站") {
		t.Fatalf("ambiguous choices: %+v", options)
	}
	b.selectRow(BarDanmakuCandidate, first)
	r.Frame()
	if p.danmaku.status.Peek() != danmakuReady || calls.Load() != 0 {
		t.Fatal("late candidate was applied to new results")
	}
	b.selectRow(BarDanmakuCandidate, options[1].Key)
	r.until("manual", func() bool { return b.panel.Danmaku.Manual && !b.panel.Danmaku.Loading })
	if b.panel.Danmaku.Title != "星海 第 1 集" || b.panel.Danmaku.Detail != "弹弹play · 1 条" {
		t.Fatalf("manual state = %+v", b.panel.Danmaku)
	}
	b.selectRow(BarDanmakuRefresh, 0)
	r.until("failure", func() bool { return b.panel.Danmaku.Failure != "" })
	if !b.panel.Danmaku.Manual || b.panel.Danmaku.Detail != "弹弹play · 1 条" {
		t.Fatal("failed refresh destroyed the last good result")
	}
	b.selectRow(BarDanmakuRefresh, 0)
	r.until("retry", func() bool { return b.panel.Danmaku.Detail == "弹弹play · 2 条" && b.panel.Danmaku.Failure == "" })
	b.selectRow(BarDanmakuRestore, 0)
	r.until("unlinked", func() bool { return !b.panel.Danmaku.Manual && len(b.panel.Danmaku.Candidates) == 1 })
	b.selectRow(BarDanmakuSearch, 0)
	r.until("search", func() bool { return p.danmaku.picker.Peek() && !b.state.Available && r.HasText("选择弹幕") })
	if p.hold.Peek() != 1 {
		t.Fatal("search dialog should be the only remaining hold")
	}
	r.Key(0, ui.KeyEscape)
	r.until("search closed", func() bool { return b.state.Available && p.hold.Peek() == 0 })
	if b.state.Active != BarNone || p.leaving || b.focused != BarDanmaku {
		t.Fatal("canceling the search failed to return to the danmaku trigger")
	}
}

func TestNativePopoverFailedWriteRestoresControl(t *testing.T) {
	r, p, _, b := barPlayer(t)
	b.press(BarDanmaku, 0)
	r.until("danmaku", func() bool { return b.panel.Danmaku != nil && !b.panel.Danmaku.Loading })
	// An unwritable destination even when running as a privileged user.
	blocked := filepath.Join(t.TempDir(), "settings.json")
	store, err := settings.Open(blocked)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	p.Settings = store
	before := b.shown
	b.selectRow(BarShowDanmaku, 0)
	r.Frame()
	if b.shown != before+1 || !b.panel.Danmaku.Show || !store.Get().Danmaku {
		t.Fatal("native control was not restored after a failed write")
	}
}

func TestNativePopoverLocalReloadStaysOffline(t *testing.T) {
	rt := testRoundTripper(func(req *http.Request) (*http.Response, error) {
		t.Errorf("local reload reached %s", req.URL.Path)
		return nil, errors.New("network disabled")
	})
	r := newOnlineRig(t, rt, false, "星海")
	b := attachTestBar(r)
	path := filepath.Join(r.dir, "media", "星海 (2024)", "[组] 星海 - 01 [1080p].xml")
	write := func(lines string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("<i>"+lines+"</i>"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const line = `<d p="1,1,25,16777215">星光</d>`
	write(line)
	p := startOnlinePlayer(t, r)
	wakePlayerControls(r)
	b.press(BarDanmaku, 0)
	r.until("local file", func() bool { return b.panel.Danmaku != nil && b.panel.Danmaku.Title == "本地文件" })
	if v := b.panel.Danmaku; v.Detail != "1 条" || !v.Refresh || v.Online {
		t.Fatalf("local source = %+v", v)
	}
	write(line + line)
	b.selectRow(BarDanmakuRefresh, 0)
	r.until("updated local file", func() bool { return b.panel.Danmaku.Detail == "2 条" })
	if p.hold.Peek() != 1 || b.state.Active != BarDanmaku || p.danmaku.picker.Peek() {
		t.Fatal("local reload lost the active panel")
	}
}

func TestNativePopoverLoadingDuringEpisodeChange(t *testing.T) {
	var first atomic.Bool
	started, canceled := make(chan struct{}), make(chan struct{})
	rt := testRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/v2/match" {
			t.Errorf("unexpected request: %s", req.URL.Path)
			return fakeResponse(404, ""), nil
		}
		if first.CompareAndSwap(false, true) {
			close(started)
			<-req.Context().Done()
			close(canceled)
			return fakeResponse(200, `{"isMatched":false,"matches":[{"episodeId":77,"animeTitle":"星海","episodeTitle":"上一集"}]}`), nil
		}
		return fakeResponse(200, `{"isMatched":false,"matches":[{"episodeId":88,"animeTitle":"星海","episodeTitle":"新一集"}]}`), nil
	})
	r := newOnlineRig(t, rt, true, "星海")
	b := attachTestBar(r)
	p := startOnlinePlayer(t, r)
	wakePlayerControls(r)
	waitChan(r, started)
	b.press(BarDanmaku, 0)
	r.until("waiting for match", func() bool { return b.panel.Danmaku != nil && b.panel.Danmaku.Loading })
	old := b.panel
	p.advance()
	waitChan(r, canceled)
	r.until("next file", func() bool { return b.state.Generation != old.Generation && b.state.Playing })
	if b.state.Active != BarNone || p.hold.Peek() != 0 {
		t.Fatal("loading popover survived the file change")
	}
	b.press(BarDanmaku, 0)
	r.until("new match", func() bool { return b.panel.ID != old.ID && len(b.panel.Danmaku.Candidates) == 1 })
	b.send(BarEvent{Action: BarDanmakuSearch, Popover: old.ID, Generation: old.Generation})
	r.Frame()
	if !strings.Contains(b.panel.Danmaku.Candidates[0].Label, "新一集") || p.danmaku.picker.Peek() || p.hold.Peek() != 1 {
		t.Fatal("the old response or queued action reached the next file")
	}
}

func TestNativeTransportUnavailableFallsBackToWindow(t *testing.T) {
	r := newRig(t, "星海")
	r.desk.NewTransport = func(func(BarEvent)) Transport { return nil }
	r.see("开始播放")
	r.press("开始播放")
	p := r.desk.player.Peek()
	r.until("ready", func() bool { return p.bill.Peek() != nil && p.playing() })
	wakePlayerControls(r)
	openDanmakuMenu(r)
	r.see("字号")
	r.Key(0, ui.KeyEscape)
	r.Advance(menuTime)
	r.press("选集")
	r.see("第 2 集")
	r.Key(0, ui.KeyEscape)
	if p.hold.Peek() != 0 || p.leaving {
		t.Fatal("fallback lost control of the player")
	}
}

func TestDanmakuFailedSwitchKeepsOnlyTheNewLink(t *testing.T) {
	r := newOnlineRig(t, testRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v2/match":
			return fakeResponse(200, `{"isMatched":true,"matches":[{"episodeId":31,"animeTitle":"星海","episodeTitle":"第一集"}]}`), nil
		case "/api/v2/comment/31":
			return fakeResponse(200, `{"comments":[{"p":"1,1,16777215,u","m":"星光"}]}`), nil
		case "/api/v2/comment/32":
			return fakeResponse(404, ""), nil
		default:
			t.Errorf("unexpected request %s", req.URL.Path)
			return fakeResponse(404, ""), nil
		}
	}), true, "星海")
	p := startOnlinePlayer(t, r)
	d := &p.danmaku
	waitReady(r, func() bool { return d.total.Peek() == 1 })
	p.chooseDanmaku(app.DanmakuEpisode{Service: domain.Dandanplay, ID: 32, Work: 3, Anime: "新版", Title: "第一集"})
	waitFailed := func() {
		t.Helper()
		waitReady(r, func() bool { return d.status.Peek() == danmakuFailed })
		state := ui.Untrack(p.commentChoices)
		if d.list.Peek() != nil || d.total.Peek() != 0 || d.source.Peek() != app.DanmakuNone || !state.Manual || state.Title != "新版 第一集" {
			t.Errorf("failed selection mixed source and link, state %+v, total %d", state, d.total.Peek())
		}
	}
	waitFailed()
	w := openDanmakuSettings(t, r.desk)
	clickSetting(t, w, "停用")
	waitReady(r, func() bool { return !p.danmakuOnlinePeek() && d.status.Peek() == danmakuReady })
	clickSetting(t, w, "启用")
	waitFailed()
	openDanmakuMenu(r)
	r.press("恢复自动匹配")
	waitReady(r, func() bool { return d.total.Peek() == 1 && d.status.Peek() == danmakuReady })
	if ui.Untrack(p.commentChoices).Manual || r.HasText("恢复自动匹配") {
		t.Fatal("manual link survived restoring automatic matching")
	}
}
