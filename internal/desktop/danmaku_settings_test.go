package desktop

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

func danmakuConsentRig(t *testing.T, hits *atomic.Int32) *rig {
	t.Helper()
	dd := &danmaku.Client{
		AppID: "fixture-id", Secret: "fixture-secret", Base: "https://fixture.invalid",
		HTTP: &http.Client{Transport: testRoundTripper(func(req *http.Request) (*http.Response, error) {
			hits.Add(1)
			switch req.URL.Path {
			case "/api/v2/match":
				return fakeResponse(http.StatusOK, `{"isMatched":true,"matches":[{"episodeId":31,"animeTitle":"星海","episodeTitle":"第1话"}]}`), nil
			case "/api/v2/comment/31":
				return fakeResponse(http.StatusOK, `{"comments":[{"p":"1,1,16777215,u","m":"Spoiler Alert!"},{"p":"2,1,16777215,u","m":"广告"},{"p":"3,1,16777215,u","m":"星光"}]}`), nil
			default:
				return fakeResponse(http.StatusOK, `{"animes":[]}`), nil
			}
		})},
	}
	b := &danmaku.Bilibili{Table: "10\t1\t无关番剧\n", HTTP: &http.Client{Transport: testRoundTripper(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected Bilibili request for an unlisted series")
		return nil, errors.New("unexpected request")
	})}}
	return newDanmakuRig(t, dd, b, false, "星海")
}

func clickSetting(t *testing.T, w *ui.Tester, name string) {
	t.Helper()
	if err := w.Click(name); err != nil {
		t.Fatalf("click %s: %v, settings %q", name, err, w.Texts())
	}
	w.Advance(time.Second)
}

func TestDanmakuLegacyConsentNeverUsesInjectedKeys(t *testing.T) {
	var hits atomic.Int32
	r := danmakuConsentRig(t, &hits)
	r.desk.set(func(s *settings.Settings) { s.DanmakuOnline = true })
	w := openDanmakuSettings(t, r.desk)
	if !w.HasText("弹弹play") || !w.HasText("已配置") || !w.HasText("B 站") || !w.HasText("已启用") {
		t.Fatalf("missing service state: %q", w.Texts())
	}
	p := startOnlinePlayer(t, r)
	waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady && p.danmaku.unlisted.Peek() })
	p.openDanmakuPicker()
	waitReady(r, func() bool { return r.HasText("没有找到相关弹幕") })
	r.Key(0, ui.KeyEscape)
	waitReady(r, func() bool { return !p.danmaku.picker.Peek() })
	p.refreshDanmaku()
	waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady })
	if hits.Load() != 0 || r.prefs.Get().Dandanplay != "" {
		t.Fatal("legacy consent allowed search or file matching by Dandanplay")
	}
	clickSetting(t, w, "启用")
	waitReady(r, func() bool { return p.danmaku.service.Peek() == domain.Dandanplay })
	if hits.Load() != 2 || !w.HasText("备选") || !w.HasText("首选") || r.prefs.Get().Dandanplay != settings.DandanplaySupplied {
		t.Fatalf("unexpected activation, %d requests, settings %q", hits.Load(), w.Texts())
	}
	clickSetting(t, w, "在线匹配弹幕")
	waitReady(r, func() bool { return !p.danmakuOnlinePeek() && p.danmaku.status.Peek() == danmakuReady })
	clickSetting(t, w, "在线匹配弹幕")
	waitReady(r, func() bool { return p.danmaku.unlisted.Peek() })
	if hits.Load() != 2 || r.prefs.Get().Dandanplay != "" {
		t.Fatal("toggling Bilibili restored file-matching consent")
	}
}

func TestDanmakuKeychainGrantDoesNotAuthorizeSuppliedCredentials(t *testing.T) {
	var hits atomic.Int32
	r := danmakuConsentRig(t, &hits)
	r.desk.set(func(s *settings.Settings) {
		s.DanmakuOnline = true
		s.Dandanplay = settings.DandanplayKeychain
	})
	p := startOnlinePlayer(t, r)
	waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady })
	w := openDanmakuSettings(t, r.desk)
	if hits.Load() != 0 || !w.HasText("已配置") || !w.HasText("已启用") {
		t.Fatalf("a different credential source inherited consent, requests %d, settings %q", hits.Load(), w.Texts())
	}
	clickSetting(t, w, "启用")
	waitReady(r, func() bool { return p.danmaku.service.Peek() == domain.Dandanplay })
	if hits.Load() != 2 || !w.HasText("首选") || r.prefs.Get().Dandanplay != settings.DandanplaySupplied {
		t.Fatal("explicit authorization did not activate supplied credentials")
	}
}

func TestDanmakuKeychainGrantDuringPlayback(t *testing.T) {
	var hits, reads atomic.Int32
	r := danmakuConsentRig(t, &hits)
	core := r.desk.Dandanplay.Supplied
	r.desk.Dandanplay = Dandanplay{ReadKeychain: func(context.Context) (*app.App, error) {
		reads.Add(1)
		return core, nil
	}}
	w := openDanmakuSettings(t, r.desk)
	if b, ok := w.AccessByRole(ui.RoleButton, "使用钥匙串…"); !ok || !b.Disabled || !strings.Contains(b.Description, "登录钥匙串") || !strings.Contains(b.Description, "文件名") {
		t.Fatalf("keychain requires online consent and disclosure: %+v", b)
	}
	clickSetting(t, w, "在线匹配弹幕")
	p := startOnlinePlayer(t, r)
	waitReady(r, func() bool { return p.danmaku.unlisted.Peek() })
	if reads.Load() != 0 || hits.Load() != 0 {
		t.Fatal("opening settings or enabling Bilibili accessed the keychain")
	}
	clickSetting(t, w, "使用钥匙串…")
	waitReady(r, func() bool { return p.danmaku.service.Peek() == domain.Dandanplay })
	w.Advance(time.Second)
	if !w.HasText("首选 · 钥匙串") || !w.HasText("备选") || reads.Load() != 1 || hits.Load() != 2 {
		t.Fatalf("activation read %d times, requested %d times: %q", reads.Load(), hits.Load(), w.Texts())
	}
	path := filepath.Join(r.dir, "settings.json")
	reopened, err := settings.Open(path)
	if err != nil || reopened.Get().Dandanplay != settings.DandanplayKeychain {
		t.Fatal("missing saved keychain grant")
	}
	if raw, err := os.ReadFile(path); err != nil || strings.Contains(string(raw), "fixture-") {
		t.Fatal("preferences must contain only the grant")
	}
	clickSetting(t, w, "字幕和音轨")
	if w.HasText("显示弹幕") || w.HasText("在线匹配弹幕") {
		t.Fatal("danmaku settings still in the subtitle tab")
	}
	clickSetting(t, w, "弹幕")
	clickSetting(t, w, "停用")
	waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady && p.danmaku.unlisted.Peek() })
	if !r.prefs.Get().DanmakuOnline || r.prefs.Get().Dandanplay != "" || r.desk.keychain.Peek().core != nil || hits.Load() != 2 || reads.Load() != 1 {
		t.Fatal("revoking the keychain grant did not leave Bilibili alone")
	}
	if len(w.Untracked()) != 0 || len(w.StaticEffects()) != 0 {
		t.Fatal(w.Untracked(), w.StaticEffects())
	}
}

func TestDanmakuKeychainSavedGrant(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		reads int32
	}{
		{"", 0}, {settings.DandanplaySupplied, 0}, {settings.DandanplayKeychain, 1},
	} {
		t.Run("mode="+tc.mode, func(t *testing.T) {
			var hits, reads atomic.Int32
			r := danmakuConsentRig(t, &hits)
			core := r.desk.Dandanplay.Supplied
			r.desk.Dandanplay = Dandanplay{ReadKeychain: func(context.Context) (*app.App, error) {
				reads.Add(1)
				return core, nil
			}}
			r.desk.set(func(s *settings.Settings) { s.DanmakuOnline = true; s.Dandanplay = tc.mode })
			p := startOnlinePlayer(t, r)
			waitReady(r, func() bool {
				return p.danmaku.status.Peek() == danmakuReady && (p.danmaku.unlisted.Peek() || p.danmaku.service.Peek() == domain.Dandanplay)
			})
			if writes := r.OwnedWrites(); len(writes) != 0 {
				t.Errorf("player wrote during render: %v", writes)
			}
			if reads.Load() != tc.reads || hits.Load() != 2*tc.reads {
				t.Fatalf("got %d reads and %d requests, want %d reads", reads.Load(), hits.Load(), tc.reads)
			}
		})
	}
}

func TestDanmakuKeychainCanceledPromptAndRetry(t *testing.T) {
	var hits, reads atomic.Int32
	r := danmakuConsentRig(t, &hits)
	core := r.desk.Dandanplay.Supplied
	entered := make(chan struct{})
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	r.desk.Dandanplay = Dandanplay{ReadKeychain: func(ctx context.Context) (*app.App, error) {
		switch reads.Add(1) {
		case 1:
			close(entered)
			<-gate // A system prompt may ignore cancellation.
			if ctx.Err() == nil {
				t.Error("read was not canceled")
			}
			return core, nil
		case 2:
			return nil, domain.E(domain.CodeNotFound, "fixture", nil)
		default:
			return core, nil
		}
	}}
	w := openDanmakuSettings(t, r.desk)
	clickSetting(t, w, "在线匹配弹幕")
	clickSetting(t, w, "使用钥匙串…")
	waitChan(r, entered)
	if r.prefs.Get().Dandanplay != "" {
		t.Fatal("persisted a pending authorization")
	}
	clickSetting(t, w, "取消")
	clickSetting(t, w, "使用钥匙串…")
	if reads.Load() != 1 || !r.desk.keychain.Peek().busy {
		t.Error("retry overlapped a canceled prompt")
	}
	release()
	waitReady(r, func() bool { return r.desk.keychain.Peek().problem == domain.CodeNotFound })
	r.desk.requests.Wait()
	r.Frame()
	w.Advance(time.Second)
	if r.prefs.Get().Dandanplay != "" || !w.HasText("未找到凭证") || !w.HasText("已启用") || hits.Load() != 0 {
		t.Fatalf("late result superseded a failed retry: %q", w.Texts())
	}
	clickSetting(t, w, "通用")
	clickSetting(t, w, "弹幕")
	if reads.Load() != 2 {
		t.Fatal("a failed prompt repeated without a retry")
	}
	clickSetting(t, w, "重试")
	waitReady(r, func() bool { return r.desk.keychain.Peek().core == core })
	if reads.Load() != 3 || r.prefs.Get().Dandanplay != settings.DandanplayKeychain {
		t.Fatal("retry did not authorize the preferred service")
	}
}

func TestDanmakuKeywordEditsDoNotRefetch(t *testing.T) {
	var hits atomic.Int32
	r := danmakuConsentRig(t, &hits)
	r.desk.set(func(s *settings.Settings) { s.DanmakuOnline = true; s.Dandanplay = settings.DandanplaySupplied })
	p := startOnlinePlayer(t, r)
	waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady })
	w := openDanmakuSettings(t, r.desk)
	w.Scroll(ui.Point{X: 300, Y: 450}, 0, 640)
	w.Advance(time.Second)
	field, ok := w.AccessByRole(ui.RoleTextField, "屏蔽关键词")
	if !ok || field.Offscreen || field.Disabled {
		t.Fatalf("unusable keyword field: %+v", field)
	}
	w.ClickAt(field.Bounds.Center())
	w.Type("spoiler alert，广告")
	w.Key(0, ui.KeyEnter)
	waitReady(r, func() bool { return len(p.danmaku.list.Peek().all) == 1 })
	if list := p.danmaku.list.Peek(); list.all[0].text != "星光" || p.danmaku.total.Peek() != 3 || hits.Load() != 2 {
		t.Fatal("keyword edit lost a visible comment, changed the raw count or reloaded the service")
	}
	w.Key(ui.Cmd, ui.KeyA)
	w.Key(0, ui.KeyBackspace)
	w.Key(0, ui.KeyTab)
	waitReady(r, func() bool { return len(p.danmaku.list.Peek().all) == 3 })
	if r.prefs.Get().DanmakuKeywords != "" || hits.Load() != 2 {
		t.Fatal("clearing the filter should restore all comments without network access")
	}
	if len(w.Untracked()) != 0 || len(w.StaticEffects()) != 0 {
		t.Fatal(w.Untracked(), w.StaticEffects())
	}
}

func TestDanmakuConsentWriteFailure(t *testing.T) {
	var hits atomic.Int32
	r := danmakuConsentRig(t, &hits)
	d := r.desk
	d.set(func(s *settings.Settings) { s.DanmakuOnline = true })
	w := openDanmakuSettings(t, d)
	path := filepath.Join(r.dir, "settings.json")
	// A directory at the destination makes the atomic replacement fail
	// consistently, even when tests have elevated filesystem privileges.
	block := func() {
		t.Helper()
		if err := os.Rename(path, path+".saved"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	restore := func() {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".saved", path); err != nil {
			t.Fatal(err)
		}
	}
	block()
	clickSetting(t, w, "启用")
	if ui.Untrack(d.danmakuCore) != d.App || d.prefs.Peek().Dandanplay != "" {
		t.Fatal("a failed write granted access to Dandanplay")
	}
	restore()
	clickSetting(t, w, "启用")
	block()
	clickSetting(t, w, "停用")
	d.set(func(v *settings.Settings) { v.DanmakuScale = 120 })
	if ui.Untrack(d.danmakuCore) != d.App || !d.unsavedConsent.Peek() || !w.HasText("已停用，但未能保存，重启后会恢复原设置") {
		t.Fatal("a failed write reactivated Dandanplay or hid the failure")
	}
	restore()
	clickSetting(t, w, "重试")
	reopened, err := settings.Open(path)
	if err != nil || d.unsavedConsent.Peek() || reopened.Get().Dandanplay != "" || !reopened.Get().DanmakuOnline {
		t.Fatal("retry failed to persist Bilibili-only access")
	}
}

func TestDanmakuRevokeDuringFileMatch(t *testing.T) {
	entered, canceled := make(chan struct{}), make(chan struct{})
	dd := &danmaku.Client{
		AppID: "fixture-id", Secret: "fixture-secret", Base: "https://fixture.invalid",
		HTTP: &http.Client{Transport: testRoundTripper(func(req *http.Request) (*http.Response, error) {
			close(entered)
			<-req.Context().Done()
			close(canceled)
			return nil, req.Context().Err()
		})},
	}
	b := &danmaku.Bilibili{Table: "10\t1\t无关番剧\n", HTTP: &http.Client{Transport: testRoundTripper(func(*http.Request) (*http.Response, error) {
		t.Error("unlisted series made a request")
		return nil, errors.New("unexpected request")
	})}}
	r := newDanmakuRig(t, dd, b, true, "星海")
	p := startOnlinePlayer(t, r)
	waitChan(r, entered)
	w := openDanmakuSettings(t, r.desk)
	clickSetting(t, w, "停用")
	waitChan(r, canceled)
	waitReady(r, func() bool { return p.danmaku.status.Peek() == danmakuReady && p.danmaku.unlisted.Peek() })
	if !p.danmakuOnlinePeek() || r.prefs.Get().Dandanplay != "" {
		t.Fatal("stopping a file match must keep Bilibili available")
	}
}

func TestDanmakuKeywordsApplyToLocalFileBeforeMerge(t *testing.T) {
	r, p := danmakuPlayer(t, `<i><d p="0,1,25,16711680">剧透</d><d p="2,5,25,0">剧透</d><d p="10,1,25,0">海风</d><d p="11,1,25,0">海风</d></i>`)
	r.desk.set(func(s *settings.Settings) { s.DanmakuKeywords = "剧透" })
	waitReady(r, func() bool { return p.danmaku.list.Peek().keywords == "剧透" })
	if v := p.danmaku.list.Peek(); len(v.all) != 2 || len(v.merged) != 1 || v.merged[0].text != "海风 ×2" || len(v.scroll) != 1 || p.danmaku.total.Peek() != 4 {
		t.Fatal("local filtering changed the raw count or merged hidden comments")
	}
	// Reapplying a different filter must not lose the original hidden data.
	r.desk.set(func(s *settings.Settings) { s.DanmakuKeywords = "海风" })
	waitReady(r, func() bool { return p.danmaku.list.Peek().keywords == "海风" })
	if v := p.danmaku.list.Peek(); len(v.all) != 2 || len(v.merged) != 1 || v.merged[0].text != "剧透 ×2" || len(v.scroll) != 1 || v.scroll[0].text != "剧透" {
		t.Fatal("changing a filter did not recover fixed and scrolling variants")
	}
}

func TestDanmakuSettingsResumeOnceOnOpen(t *testing.T) {
	var hits, reads atomic.Int32
	r := danmakuConsentRig(t, &hits)
	core := r.desk.Dandanplay.Supplied
	r.desk.Dandanplay = Dandanplay{ReadKeychain: func(context.Context) (*app.App, error) {
		reads.Add(1)
		return core, nil
	}}
	r.desk.set(func(s *settings.Settings) { s.DanmakuOnline = true; s.Dandanplay = settings.DandanplayKeychain })
	w := openDanmakuSettings(t, r.desk)
	r.until("loaded credentials", func() bool { return r.desk.keychain.Peek().core == core })
	w.Advance(time.Second)
	if reads.Load() != 1 || hits.Load() != 0 || !w.HasText("首选 · 钥匙串") || len(w.OwnedWrites()) > 0 {
		t.Fatal(reads.Load(), hits.Load(), w.OwnedWrites(), w.Texts())
	}
}
