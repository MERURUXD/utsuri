package desktop

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/danmaku"
	"utsuri/internal/library"
	"utsuri/internal/parser"
	"utsuri/internal/playback"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
	"utsuri/internal/store/sqlite"
)

type testRoundTripper func(*http.Request) (*http.Response, error)

func (f testRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fakeResponse(code int, body string, headers ...string) *http.Response {
	h := make(http.Header)
	for i := 0; i+1 < len(headers); i += 2 {
		h.Set(headers[i], headers[i+1])
	}
	return &http.Response{
		StatusCode: code,
		Status:     http.StatusText(code),
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func newOnlineRig(t *testing.T, rt http.RoundTripper, online bool, names ...string) *rig {
	t.Helper()
	var client *danmaku.Client
	if rt != nil {
		client = &danmaku.Client{
			AppID:  "test-id",
			Secret: "test-secret",
			Base:   "https://api.example",
			HTTP:   &http.Client{Transport: rt},
		}
	}
	return newDanmakuRig(t, client, nil, online, names...)
}

func newDanmakuRig(t *testing.T, client *danmaku.Client, bilibili *danmaku.Bilibili, online bool, names ...string) *rig {
	t.Helper()
	ctx, dir := t.Context(), t.TempDir()
	media := filepath.Join(dir, "media")
	n := 0
	for _, name := range names {
		folder := filepath.Join(media, name+" (2024)")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := range 3 {
			n++
			file := filepath.Join(folder, fmt.Sprintf("[组] %s - %02d [1080p].mkv", name, i+1))
			if err := os.WriteFile(file, []byte(strings.Repeat(fmt.Sprint(n, " "), 100)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	db, err := sqlite.Open(ctx, filepath.Join(dir, "library.db"), sqlite.Options{Key: parser.MatchKey})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	prefs, err := settings.Open(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if online {
		if err := prefs.Update(func(s *settings.Settings) {
			s.DanmakuOnline = true
			if client != nil {
				s.Dandanplay = settings.DandanplaySupplied
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := &rig{T: t, mocks: make(chan *playback.Mock, 4), prefs: prefs, dir: dir}
	deps := app.Deps{
		Catalog: db, Store: db, Prober: fakeProber{}, Logger: log, Bilibili: bilibili,
		Scanner: &library.Scanner{Store: db, Parse: parser.ParseFolder, Prober: fakeProber{}},
		Engine: func() (playback.Backend, error) {
			m := playback.NewMock()
			m.Duration = 24 * time.Minute
			r.mocks <- m
			return m, nil
		},
	}
	r.app = app.New(deps)
	var services Dandanplay
	if client != nil {
		deps.Danmaku = client
		services.Supplied = app.New(deps)
	}
	if len(names) > 0 {
		root, err := r.app.AddRoot(ctx, media)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.app.Scan(ctx, root.ID, nil); err != nil {
			t.Fatal(err)
		}
	}
	r.desk = New(Host{
		App: r.app, Settings: prefs, Logger: log, Dandanplay: services, Schedule: schedule.New(dir, &http.Client{Transport: testRoundTripper(func(req *http.Request) (*http.Response, error) {
			return nil, errors.New("unexpected schedule request")
		})}),
		Screen: func() Screen { return nil }, PickFolder: func() string { return "" }, PickSubtitle: func() string { return "" },
		Reveal: func(string) {}, ToggleFullScreen: func() {}, OpenSettings: func() {}, ShowMain: func() {},
	})
	r.Tester = ui.NewTester(r.desk.View, 1440, 900)
	t.Cleanup(func() {
		r.desk.Close()
		r.Tester.Close()
	})
	return r
}

func waitReady(r *rig, ready func() bool) {
	r.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		r.Advance(16 * time.Millisecond)
		if ready() {
			return
		}
		runtime.Gosched()
	}
	r.Fatalf("condition never met; window shows %q", r.Texts())
}

func waitChan(r *rig, ch <-chan struct{}) {
	r.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		select {
		case <-ch:
			return
		default:
		}
		r.Advance(16 * time.Millisecond)
		runtime.Gosched()
	}
	r.Fatalf("channel signal never arrived; window shows %q", r.Texts())
}

func startOnlinePlayer(t *testing.T, r *rig) *player {
	t.Helper()
	waitReady(r, func() bool { return r.HasText("开始播放") })
	r.press("开始播放")
	p := r.desk.player.Peek()
	waitReady(r, func() bool { return p.snap.Peek().State == playback.StatePlaying })
	// The series is read in the background, and advancing the clock takes no real
	// time: without this wait a search may start from the file name instead.
	waitReady(r, func() bool { b := p.bill.Peek(); return b != nil && b.series != nil })
	p.started.Set(true)
	r.Advance(time.Second)
	return p
}

func openDanmakuSettings(t *testing.T, d *Desk) *ui.Tester {
	t.Helper()
	w := ui.NewTester(d.SettingsView, 560, 620)
	t.Cleanup(w.Close)
	if err := w.Click("弹幕"); err != nil {
		t.Fatal(err)
	}
	w.Advance(time.Second)
	return w
}

func TestDanmakuOnlineConsentAndHiddenWithoutKeys(t *testing.T) {
	t.Run("without keys hides all online UI", func(t *testing.T) {
		r := newOnlineRig(t, nil, false, "星海")
		w := openDanmakuSettings(t, r.desk)
		if w.HasText("在线匹配弹幕") {
			t.Fatalf("settings showed online toggle without keys: %q", w.Texts())
		}
		p := startOnlinePlayer(t, r)
		waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady })
		openDanmakuMenu(r)
		for _, forbidden := range []string{"选择弹幕…", "未匹配到弹幕", "重新获取", "恢复自动匹配"} {
			if r.HasText(forbidden) {
				t.Errorf("online item %q shown without keys", forbidden)
			}
		}
		if !r.HasText("没有弹幕文件") {
			t.Errorf("missing offline empty label in %q", r.Texts())
		}
	})

	t.Run("off makes no request and manual link does not hide sidecar", func(t *testing.T) {
		failRT := testRoundTripper(func(req *http.Request) (*http.Response, error) {
			t.Errorf("unexpected HTTP request while DanmakuOnline is off: %s %s", req.Method, req.URL)
			return nil, errors.New("network disabled")
		})
		r := newOnlineRig(t, failRT, false, "星海")
		ep1 := filepath.Join(r.dir, "media", "星海 (2024)", "[组] 星海 - 01 [1080p].mkv")
		side := strings.TrimSuffix(ep1, ".mkv") + ".xml"
		if err := os.WriteFile(side, []byte(`<i><d p="1,1,25,16777215">本地弹幕</d></i>`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := r.app.LinkDanmaku(t.Context(), ep1, danmaku.Episode{ID: 99, Anime: "星海", Title: "第1话"}); err != nil {
			t.Fatal(err)
		}

		w := openDanmakuSettings(t, r.desk)
		if !w.HasText("在线匹配弹幕") || !w.HasText("优先发送 Bangumi 条目 ID，未匹配时发送文件名、大小、时长和前 16 MiB 的哈希值。搜索会发送番名和可用的集数。") {
			t.Fatalf("missing online toggle or disclosure: %q", w.Texts())
		}

		p := startOnlinePlayer(t, r)
		waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady })
		if p.danmaku.source.Peek() != app.DanmakuFile || len(p.danmaku.list.Peek().all) != 1 {
			t.Fatalf("expected sidecar while offline: source=%v list=%+v", p.danmaku.source.Peek(), p.danmaku.list.Peek())
		}
		openDanmakuMenu(r)
		if !r.HasText("本地文件") || !r.HasText("1 条") {
			t.Fatalf("menu did not show local source: %q", r.Texts())
		}
		if r.HasText("选择弹幕…") {
			t.Fatalf("online action shown while setting off: %q", r.Texts())
		}
	})
}

func TestDanmakuOnlineCandidateChoiceAndManualActions(t *testing.T) {
	var commentCalls atomic.Int32
	rt := testRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Path == "/api/v2/match":
			return fakeResponse(http.StatusOK, `{"isMatched":false,"matches":[{"episodeId":101,"animeTitle":"星海","episodeTitle":"第1话 启程"},{"episodeId":102,"animeTitle":"星海 OVA","episodeTitle":"第1话"}]}`), nil
		case req.URL.Path == "/api/v2/comment/101":
			if req.URL.Query().Get("withRelated") != "true" {
				t.Errorf("missing withRelated=true: %s", req.URL)
			}
			n := commentCalls.Add(1)
			if n == 1 {
				return fakeResponse(http.StatusOK, `{"comments":[{"p":"1,1,16777215,u","m":"第一条"},{"p":"2,1,16777215,u","m":"第二条"}]}`), nil
			}
			return fakeResponse(http.StatusOK, `{"comments":[{"p":"1,1,16777215,u","m":"第一条"},{"p":"2,1,16777215,u","m":"第二条"},{"p":"3,1,16777215,u","m":"刷新后"}]}`), nil
		}
		return fakeResponse(http.StatusNotFound, ""), nil
	})
	r := newOnlineRig(t, rt, true, "星海")
	p := startOnlinePlayer(t, r)
	waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady })

	openDanmakuMenu(r)
	for _, want := range []string{"未匹配到弹幕", "星海 第1话 启程", "星海 OVA 第1话", "选择弹幕…", "重新获取"} {
		if !r.HasText(want) {
			t.Fatalf("missing %q in %q", want, r.Texts())
		}
	}

	// Pick candidate: links manually and loads comments without interrupting playback.
	r.press("星海 第1话 启程")
	waitReady(r, func() bool {
		return p.danmaku.status.Peek() == danmakuReady && p.danmaku.source.Peek() == app.DanmakuOnline
	})
	if p.snap.Peek().State != playback.StatePlaying {
		t.Fatalf("choosing candidate interrupted playback: %v", p.snap.Peek().State)
	}
	if len(p.danmaku.list.Peek().all) != 2 {
		t.Fatalf("expected 2 comments, got %+v", p.danmaku.list.Peek())
	}

	// Reopen menu: shows title, count, and manual actions.
	openDanmakuMenu(r)
	for _, want := range []string{"星海 第1话 启程", "弹弹play，2 条", "选择弹幕…", "重新获取", "恢复自动匹配"} {
		if !r.HasText(want) {
			t.Fatalf("missing %q in %q", want, r.Texts())
		}
	}

	// Refresh fetches updated comments.
	r.press("重新获取")
	waitReady(r, func() bool { return p.danmaku.total.Peek() == 3 })
	if !r.HasText("弹弹play，3 条") {
		t.Fatalf("menu did not update after refresh: %q", r.Texts())
	}

	// Unlink removes manual link and returns to auto-match (unmatched here).
	r.press("恢复自动匹配")
	waitReady(r, func() bool {
		return p.danmaku.status.Peek() == danmakuReady && p.danmaku.source.Peek() == app.DanmakuNone
	})
	if r.HasText("恢复自动匹配") {
		t.Fatalf("unlink button stayed after unlinking: %q", r.Texts())
	}
	if !r.HasText("未匹配到弹幕") {
		t.Fatalf("expected unmatched after unlink: %q", r.Texts())
	}
}

func TestDanmakuOnlineSearchDialogKeyboardAndKeyIsolation(t *testing.T) {
	var mu sync.Mutex
	searchStep := 0
	var blockSearch chan struct{}
	searchEntered := make(chan struct{}, 4)

	rt := testRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Path == "/api/v2/match":
			return fakeResponse(http.StatusOK, `{"isMatched":false,"matches":[]}`), nil
		case req.URL.Path == "/api/v2/search/episodes":
			q := req.URL.Query().Get("anime")
			mu.Lock()
			step := searchStep
			searchStep++
			gate := blockSearch
			mu.Unlock()
			if gate != nil {
				searchEntered <- struct{}{}
				<-gate
			}
			if q == "星海" && step == 0 {
				return nil, errors.New("dial error")
			}
			if q == "星海" && step == 1 {
				return fakeResponse(http.StatusOK, `{"animes":[]}`), nil
			}
			return fakeResponse(http.StatusOK, `{"animes":[
				{"animeTitle":"银河传说","episodes":[{"episodeId":201,"episodeTitle":"第1话 相遇"},{"episodeId":202,"episodeTitle":"第2话 启航"}]},
				{"animeTitle":"银河剧场版","episodes":[{"episodeId":301,"episodeTitle":"剧场版"}]}
			]}`), nil
		case req.URL.Path == "/api/v2/comment/202":
			return fakeResponse(http.StatusOK, `{"comments":[{"p":"2,1,16777215,u","m":"选中的弹幕"}]}`), nil
		}
		return fakeResponse(http.StatusNotFound, ""), nil
	})

	r := newOnlineRig(t, rt, true, "星海")
	p := startOnlinePlayer(t, r)
	waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady })

	// Open search dialog from menu.
	openDanmakuMenu(r)
	r.press("选择弹幕…")
	waitReady(r, func() bool { return r.HasText("选择弹幕") })

	// Prefilled with series title and first auto-search failed with retry.
	waitReady(r, func() bool { return r.HasText("无法连接弹幕服务，请检查网络") && r.HasText("重试") })
	if !r.HasText("星海") {
		t.Fatalf("search field not prefilled with series title: %q", r.Texts())
	}

	// Retry returns empty state.
	r.press("重试")
	waitReady(r, func() bool { return r.HasText("没有找到相关弹幕") })

	// Key isolation in search field: typing "d" and space must not toggle danmaku or pause playback.
	clearAndType(r, "搜索弹幕", "d 银河")
	r.Frame()
	if !r.prefs.Get().Danmaku {
		t.Fatal("typing 'd' in search dialog toggled danmaku")
	}
	if p.snap.Peek().State != playback.StatePlaying {
		t.Fatalf("typing space in search dialog paused playback: %v", p.snap.Peek().State)
	}

	// Submit search while blocked to observe loading state, then release.
	gate := make(chan struct{})
	mu.Lock()
	blockSearch = gate
	mu.Unlock()
	r.Key(0, ui.KeyEnter)
	waitChan(r, searchEntered)
	waitReady(r, func() bool { return r.HasText("正在搜索") })
	close(gate)
	mu.Lock()
	blockSearch = nil
	mu.Unlock()

	// Grouped results appear with work headers and episodes.
	waitReady(r, func() bool {
		return r.HasText("银河传说 · 弹弹play") && r.HasText("第2话 启航") && r.HasText("银河剧场版 · 弹弹play")
	})

	// Keyboard navigation: Down from search input enters list and skips section headers.
	if err := r.Focus("搜索弹幕"); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeyDown) // focuses list, selects 201
	r.Frame()
	r.Key(0, ui.KeyDown) // selects 202
	r.Frame()
	r.Key(0, ui.KeyDown) // skips "银河剧场版" header, selects 301
	r.Frame()

	// Key isolation while focus is on the list (not text field).
	r.Key(0, ui.KeyD)
	r.Key(0, ui.KeySpace)
	r.Key(0, ui.KeyM)
	r.Frame()
	if !r.prefs.Get().Danmaku || p.snap.Peek().State != playback.StatePlaying || p.snap.Peek().Muted {
		t.Fatalf("player shortcuts acted while dialog open: danmaku=%v state=%v muted=%v",
			r.prefs.Get().Danmaku, p.snap.Peek().State, p.snap.Peek().Muted)
	}

	// Back up to 202 and press Enter to choose.
	r.Key(0, ui.KeyUp)
	r.Frame()
	r.Key(0, ui.KeyEnter)
	waitReady(r, func() bool {
		return !p.danmaku.picker.Peek() && p.danmaku.status.Peek() == danmakuReady && p.danmaku.source.Peek() == app.DanmakuOnline
	})
	if p.danmaku.title.Peek() != "银河传说 第2话 启航" {
		t.Fatalf("wrong episode linked: %q", p.danmaku.title.Peek())
	}
	if p.snap.Peek().State != playback.StatePlaying {
		t.Fatalf("choosing from dialog interrupted playback: %v", p.snap.Peek().State)
	}

	// Reopen dialog and press Escape: closes dialog, does not leave player.
	openDanmakuMenu(r)
	r.press("选择弹幕…")
	waitReady(r, func() bool { return p.danmaku.picker.Peek() })
	r.Key(0, ui.KeyEscape)
	waitReady(r, func() bool { return !p.danmaku.picker.Peek() })
	if r.desk.player.Peek() != p {
		t.Fatal("Escape in dialog exited the player")
	}
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("untracked signal reads: %q", missed)
	}
}

func TestDanmakuOnlineFollowingEpisodes(t *testing.T) {
	var searches atomic.Int32
	rt := testRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Path == "/api/v2/match":
			return fakeResponse(http.StatusOK, `{"isMatched":false,"matches":[{"episodeId":401,"animeTitle":"星海物语","episodeTitle":"第1话"}]}`), nil
		case req.URL.Path == "/api/v2/search/episodes":
			searches.Add(1)
			if req.URL.Query().Get("anime") != "星海物语" {
				t.Errorf("unexpected search anime=%q", req.URL.Query().Get("anime"))
			}
			return fakeResponse(http.StatusOK, `{"animes":[
				{"animeTitle":"星海物语 第二季","episodes":[{"episodeId":902,"episodeTitle":"第2话"}]},
				{"animeTitle":"星海物语","episodes":[{"episodeId":401,"episodeTitle":"第1话"},{"episodeId":402,"episodeTitle":"第2话 潮汐"}]}
			]}`), nil
		case req.URL.Path == "/api/v2/comment/401":
			return fakeResponse(http.StatusOK, `{"comments":[{"p":"1,1,16777215,u","m":"ep1"}]}`), nil
		case req.URL.Path == "/api/v2/comment/402":
			return fakeResponse(http.StatusOK, `{"comments":[{"p":"1,1,16777215,u","m":"ep2"}]}`), nil
		}
		return fakeResponse(http.StatusNotFound, ""), nil
	})
	r := newOnlineRig(t, rt, true, "星海")
	p := startOnlinePlayer(t, r)
	waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady })

	// Manually link episode 1.
	openDanmakuMenu(r)
	r.press("星海物语 第1话")
	waitReady(r, func() bool {
		return p.danmaku.source.Peek() == app.DanmakuOnline && p.danmaku.title.Peek() == "星海物语 第1话"
	})
	if searches.Load() != 0 {
		t.Fatalf("bulk search happened on manual link: %d", searches.Load())
	}

	// Advance to episode 2: follows automatically using exact work title + episode 2.
	p.advance()
	waitReady(r, func() bool {
		return p.snap.Peek().Index == 1 && p.danmaku.status.Peek() == danmakuReady && p.danmaku.source.Peek() == app.DanmakuOnline
	})
	if p.danmaku.title.Peek() != "星海物语 第2话 潮汐" {
		t.Fatalf("ep 2 did not follow: %q", p.danmaku.title.Peek())
	}
	if searches.Load() != 1 {
		t.Fatalf("expected 1 follow search, got %d", searches.Load())
	}
	openDanmakuMenu(r)
	if !r.HasText("星海物语 第2话 潮汐") || !r.HasText("弹弹play，1 条") {
		t.Fatalf("menu missing followed info: %q", r.Texts())
	}
	if r.HasText("恢复自动匹配") {
		t.Fatalf("followed automatic link should not show unlink: %q", r.Texts())
	}
}

func TestDanmakuOnlineFailureStatesAndNoRetryLoop(t *testing.T) {
	cases := []struct {
		name     string
		rt       testRoundTripper
		wantText string
		wantSrc  app.DanmakuSource
		wantSt   danmakuStatus
	}{
		{
			name:     "not reachable",
			rt:       func(*http.Request) (*http.Response, error) { return nil, errors.New("connection refused") },
			wantText: "无法连接弹幕服务，请检查网络",
			wantSt:   danmakuFailed,
		},
		{
			name: "credentials rejected",
			rt: func(*http.Request) (*http.Response, error) {
				return fakeResponse(http.StatusForbidden, "", "X-Error-Message", "Invalid Signature"), nil
			},
			wantText: "弹幕服务拒绝了请求，暂时无法使用",
			wantSt:   danmakuFailed,
		},
		{
			name: "rate limited",
			rt: func(*http.Request) (*http.Response, error) {
				return fakeResponse(http.StatusTooManyRequests, ""), nil
			},
			wantText: "弹幕请求过于频繁，请稍后再试",
			wantSt:   danmakuFailed,
		},
		{
			name: "matched with zero comments is not an error",
			rt: func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/api/v2/match" {
					return fakeResponse(http.StatusOK, `{"isMatched":true,"matches":[{"episodeId":501,"animeTitle":"星海","episodeTitle":"第1话"}]}`), nil
				}
				return fakeResponse(http.StatusOK, `{"comments":[]}`), nil
			},
			wantText: "弹弹play，0 条",
			wantSrc:  app.DanmakuOnline,
			wantSt:   danmakuReady,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var matchCalls atomic.Int32
			r := newOnlineRig(t, testRoundTripper(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/api/v2/match" {
					matchCalls.Add(1)
				}
				return tc.rt(req)
			}), true, "星海")
			p := startOnlinePlayer(t, r)
			waitReady(r, func() bool { return p.danmaku.status.Peek() == tc.wantSt })
			// Advance time to ensure no background automatic retry loop runs.
			r.Advance(3 * time.Second)
			if p.snap.Peek().State != playback.StatePlaying {
				t.Fatalf("failure interrupted playback: %v", p.snap.Peek().State)
			}
			if got := matchCalls.Load(); got != 1 {
				t.Fatalf("expected exactly 1 automatic match request, got %d", got)
			}
			openDanmakuMenu(r)
			if !r.HasText(tc.wantText) {
				t.Fatalf("missing %q in %q", tc.wantText, r.Texts())
			}
			if tc.wantSt == danmakuFailed && !r.HasText("重试") {
				t.Fatalf("failure menu missing 重试: %q", r.Texts())
			}
			if tc.wantSt == danmakuReady && r.HasText("无法连接") {
				t.Fatalf("zero comments shown as failure: %q", r.Texts())
			}
		})
	}
}

func TestDanmakuOnlineSwitchDuringPlayback(t *testing.T) {
	var allowNet atomic.Bool
	rt := testRoundTripper(func(req *http.Request) (*http.Response, error) {
		if !allowNet.Load() {
			t.Errorf("unexpected HTTP request while offline: %s", req.URL)
			return nil, errors.New("offline")
		}
		if req.URL.Path == "/api/v2/comment/701" {
			return fakeResponse(http.StatusOK, `{"comments":[{"p":"1,1,16777215,u","m":"在线弹幕"}]}`), nil
		}
		return fakeResponse(http.StatusNotFound, ""), nil
	})
	r := newOnlineRig(t, rt, false, "星海")
	ep1 := filepath.Join(r.dir, "media", "星海 (2024)", "[组] 星海 - 01 [1080p].mkv")
	side := strings.TrimSuffix(ep1, ".mkv") + ".xml"
	if err := os.WriteFile(side, []byte(`<i><d p="1,1,25,16777215">本地弹幕</d></i>`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.app.LinkDanmaku(t.Context(), ep1, danmaku.Episode{ID: 701, Anime: "星海", Title: "第1话"}); err != nil {
		t.Fatal(err)
	}

	p := startOnlinePlayer(t, r)
	waitReady(r, func() bool {
		return p.danmaku.status.Peek() == danmakuReady && p.danmaku.source.Peek() == app.DanmakuFile
	})

	// Turn ON in settings while playing: takes effect immediately without interrupting playback.
	w := openDanmakuSettings(t, r.desk)
	allowNet.Store(true)
	if err := w.Click("在线匹配弹幕"); err != nil {
		t.Fatal(err)
	}
	if err := w.Click("启用"); err != nil {
		t.Fatal(err)
	}
	waitReady(r, func() bool {
		return p.danmaku.status.Peek() == danmakuReady && p.danmaku.source.Peek() == app.DanmakuOnline
	})
	if p.danmaku.list.Peek().all[0].text != "在线弹幕" {
		t.Fatalf("expected online comment after enabling: %+v", p.danmaku.list.Peek().all)
	}
	if p.snap.Peek().State != playback.StatePlaying {
		t.Fatalf("enabling online interrupted playback: %v", p.snap.Peek().State)
	}

	// Turn OFF in settings while playing: drops online immediately, restores sidecar with zero requests.
	allowNet.Store(false)
	if err := w.Click("在线匹配弹幕"); err != nil {
		t.Fatal(err)
	}
	waitReady(r, func() bool {
		return p.danmaku.status.Peek() == danmakuReady && p.danmaku.source.Peek() == app.DanmakuFile
	})
	if p.danmaku.list.Peek().all[0].text != "本地弹幕" {
		t.Fatalf("expected sidecar restored after disabling: %+v", p.danmaku.list.Peek().all)
	}
}

func TestDanmakuOnlineRacesAndStaleResults(t *testing.T) {
	t.Run("late automatic result never replaces manual choice", func(t *testing.T) {
		matchEntered := make(chan struct{}, 1)
		matchCanceled := make(chan struct{}, 1)
		releaseMatch := make(chan struct{})

		rt := testRoundTripper(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/api/v2/match":
				matchEntered <- struct{}{}
				<-req.Context().Done()
				matchCanceled <- struct{}{}
				<-releaseMatch
				// Return a late successful response even though ctx was canceled to verify UI guard too.
				return fakeResponse(http.StatusOK, `{"isMatched":true,"matches":[{"episodeId":801,"animeTitle":"旧自动","episodeTitle":"第1话"}]}`), nil
			case "/api/v2/comment/802":
				return fakeResponse(http.StatusOK, `{"comments":[{"p":"1,1,16777215,u","m":"手动弹幕"}]}`), nil
			}
			return fakeResponse(http.StatusNotFound, ""), nil
		})
		r := newOnlineRig(t, rt, true, "星海")
		p := startOnlinePlayer(t, r)
		waitChan(r, matchEntered)

		// User chooses manually while automatic match is in flight.
		p.chooseDanmaku(app.DanmakuEpisode{ID: 802, Anime: "手动番", Title: "第1话"})
		waitChan(r, matchCanceled)
		close(releaseMatch)
		waitReady(r, func() bool {
			return p.danmaku.status.Peek() == danmakuReady && p.danmaku.source.Peek() == app.DanmakuOnline
		})
		r.Advance(100 * time.Millisecond)
		if p.danmaku.title.Peek() != "手动番 第1话" || p.danmaku.list.Peek().all[0].text != "手动弹幕" {
			t.Fatalf("late automatic result replaced manual choice: title=%q comments=%+v", p.danmaku.title.Peek(), p.danmaku.list.Peek().all)
		}
	})

	t.Run("turning setting off cancels in-flight request", func(t *testing.T) {
		matchEntered := make(chan struct{}, 1)
		matchCanceled := make(chan struct{}, 1)
		rt := testRoundTripper(func(req *http.Request) (*http.Response, error) {
			matchEntered <- struct{}{}
			<-req.Context().Done()
			matchCanceled <- struct{}{}
			return nil, req.Context().Err()
		})
		r := newOnlineRig(t, rt, true, "星海")
		p := startOnlinePlayer(t, r)
		waitChan(r, matchEntered)

		r.desk.set(func(s *settings.Settings) { s.DanmakuOnline = false })
		waitChan(r, matchCanceled)
		waitReady(r, func() bool {
			return p.danmaku.status.Peek() == danmakuReady && p.danmaku.source.Peek() == app.DanmakuNone
		})
	})

	t.Run("item change cancels in-flight request and drops stale result", func(t *testing.T) {
		var first atomic.Bool
		firstEntered := make(chan struct{}, 1)
		firstCanceled := make(chan struct{}, 1)
		rt := testRoundTripper(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/api/v2/match" && first.CompareAndSwap(false, true) {
				firstEntered <- struct{}{}
				<-req.Context().Done()
				firstCanceled <- struct{}{}
				return nil, req.Context().Err()
			}
			if req.URL.Path == "/api/v2/match" {
				return fakeResponse(http.StatusOK, `{"isMatched":true,"matches":[{"episodeId":902,"animeTitle":"星海","episodeTitle":"第2话"}]}`), nil
			}
			if req.URL.Path == "/api/v2/comment/902" {
				return fakeResponse(http.StatusOK, `{"comments":[{"p":"1,1,16777215,u","m":"第二集弹幕"}]}`), nil
			}
			return fakeResponse(http.StatusNotFound, ""), nil
		})
		r := newOnlineRig(t, rt, true, "星海")
		p := startOnlinePlayer(t, r)
		waitChan(r, firstEntered)

		p.advance()
		waitChan(r, firstCanceled)
		waitReady(r, func() bool {
			return p.snap.Peek().Index == 1 && p.danmaku.status.Peek() == danmakuReady && p.danmaku.source.Peek() == app.DanmakuOnline
		})
		if p.danmaku.list.Peek().all[0].text != "第二集弹幕" {
			t.Fatalf("stale result landed on episode 2: %+v", p.danmaku.list.Peek().all)
		}
	})

	t.Run("closing search dialog cancels in-flight search", func(t *testing.T) {
		searchEntered := make(chan struct{}, 1)
		searchCanceled := make(chan struct{}, 1)
		rt := testRoundTripper(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/api/v2/match" {
				return fakeResponse(http.StatusOK, `{"isMatched":false,"matches":[]}`), nil
			}
			if req.URL.Path == "/api/v2/search/episodes" {
				searchEntered <- struct{}{}
				<-req.Context().Done()
				searchCanceled <- struct{}{}
				return nil, req.Context().Err()
			}
			return fakeResponse(http.StatusNotFound, ""), nil
		})
		r := newOnlineRig(t, rt, true, "星海")
		p := startOnlinePlayer(t, r)
		waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady })

		openDanmakuMenu(r)
		r.press("选择弹幕…")
		waitChan(r, searchEntered)
		r.Key(0, ui.KeyEscape)
		waitReady(r, func() bool { return !p.danmaku.picker.Peek() })
		waitChan(r, searchCanceled)
	})
}

func TestDanmakuFromBilibili(t *testing.T) {
	b := &danmaku.Bilibili{Table: "10\t1\t别的番\n", HTTP: &http.Client{Transport: testRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch req.URL.RequestURI() {
		case "/pgc/view/web/season?season_id=9":
			return fakeResponse(http.StatusOK, `{"code":0,"result":{"season_id":9,"title":"星海","episodes":[
				{"cid":11,"title":"1","long_title":"启程","duration":1440000},{"cid":12,"title":"2","long_title":"潮汐","duration":1440000}]}}`), nil
		case "/11.xml":
			return fakeResponse(http.StatusOK, `<i><d p="1,1,25,16777215">一</d><d p="2,1,25,16777215">二</d></i>`), nil
		case "/12.xml":
			return fakeResponse(http.StatusPreconditionFailed, ""), nil
		}
		t.Errorf("unexpected request: %s", req.URL)
		return fakeResponse(http.StatusNotFound, ""), nil
	})}}
	r := newDanmakuRig(t, nil, b, true, "星海")
	w := openDanmakuSettings(t, r.desk)
	if !w.HasText("在线匹配弹幕") || !w.HasText("请求所看番剧的分集和弹幕，不发送文件信息") {
		t.Fatalf("missing disclosure: %q", w.Texts())
	}

	p := startOnlinePlayer(t, r)
	waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady })
	openDanmakuMenu(r)
	if !r.HasText("B 站没有这部番剧") {
		t.Fatalf("absence not told: %q", r.Texts())
	}

	r.press("选择弹幕…")
	waitReady(r, func() bool { return r.HasText("没有找到相关弹幕") })
	clearAndType(r, "搜索弹幕", "https://www.bilibili.com/bangumi/play/ss9")
	r.Key(0, ui.KeyEnter)
	waitReady(r, func() bool { return r.HasText("星海 · B 站") && r.HasText("第1话 启程") })
	if err := r.Focus("搜索弹幕"); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeyDown)
	r.Frame()
	r.Key(0, ui.KeyEnter)
	waitReady(r, func() bool { return p.danmaku.source.Peek() == app.DanmakuOnline && p.danmaku.total.Peek() == 2 })
	openDanmakuMenu(r)
	if !r.HasText("星海 第1话 启程") || !r.HasText("B 站，2 条") {
		t.Fatalf("source not named: %q", r.Texts())
	}

	// The next episode follows, and being turned away does not stop it.
	p.advance()
	waitReady(r, func() bool { return p.snap.Peek().Index == 1 && p.danmaku.status.Peek() == danmakuFailed })
	if p.snap.Peek().State != playback.StatePlaying || danmakuFailure(p.danmaku.err.Peek()) != "弹幕请求过于频繁，请稍后再试" {
		t.Fatal(p.snap.Peek().State, p.danmaku.err.Peek())
	}
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("untracked signal reads: %q", missed)
	}
}
