package desktop

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
)

// failingSubBackend wraps playback.Mock so tests can fail external subtitle
// loads without touching product code.
type failingSubBackend struct {
	*playback.Mock
	subErr error
}

func (b *failingSubBackend) AddSubtitle(ctx context.Context, path, title, lang string, selected bool) error {
	if b.subErr != nil {
		return b.subErr
	}
	return b.Mock.AddSubtitle(ctx, path, title, lang, selected)
}

func TestTrackName(t *testing.T) {
	cases := []struct {
		track playback.Track
		want  string
	}{
		{playback.Track{Language: "ja"}, "日语"},
		{playback.Track{Language: "zh-Hans", Title: "简中特效"}, "简体，简中特效"},
		{playback.Track{Language: "zh-Hant", Title: "zh-Hant"}, "繁体"},
		{playback.Track{Language: "und", Title: "Commentary"}, "Commentary"},
		{playback.Track{Language: "", Title: ""}, "未知语言"},
		{playback.Track{Language: "fr", Title: "Français"}, "fr，Français"},
		{playback.Track{Language: "fr", Title: "fr"}, "fr"},
	}
	for _, tc := range cases {
		if got := trackName(tc.track); got != tc.want {
			t.Errorf("trackName(%+v) = %q, want %q", tc.track, got, tc.want)
		}
	}
}

func TestTrackMenuAudioSubtitlesAndDelay(t *testing.T) {
	var r *rig
	r = newRigWith(t, func(d *app.Deps, media string) {
		// Place an English sidecar beside episode 1; default subtitle preference
		// is zh-Hans, so the English sidecar stays listed as an unattached option.
		sidecar := filepath.Join(media, "灯塔来信 (2024)", "[组] 灯塔来信 - 01 [1080p].en.ass")
		if err := os.WriteFile(sidecar, []byte("[Script Info]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		d.Engine = func() (playback.Backend, error) {
			m := playback.NewMock()
			m.Duration = 24 * time.Minute
			m.Streams = []playback.Track{
				{Kind: playback.TrackAudio, ID: "a1", Language: "jpn", Selected: true},
				{Kind: playback.TrackAudio, ID: "a2", Language: "eng", Title: "配音"},
				{Kind: playback.TrackSubtitle, ID: "s1", Language: "zh-Hans", Title: "简体", Selected: true},
				{Kind: playback.TrackSubtitle, ID: "s2", Language: "ja", Title: "日文"},
			}
			r.mocks <- m
			return m, nil
		}
	}, "灯塔来信")

	h := listen(r)
	_, m := startMedia(r, h)
	r.rest()

	// Open the track menu and inspect both subtitle and audio sections.
	r.openPopup("字幕和音轨")
	r.popupItem("简体，简体")
	r.popupItem("日语，日文")
	r.popupItem("英语（外挂）")
	r.popupItem("音轨")
	r.popupItem("英语，配音")

	// Switch subtitle to Japanese.
	r.choosePopup("日语，日文")
	r.until("Japanese subtitle selected", func() bool {
		ts, _ := m.Tracks(t.Context())
		return slices.ContainsFunc(ts, func(tr playback.Track) bool { return tr.ID == "s2" && tr.Selected })
	})

	// Turn subtitles off.
	r.openPopup("字幕和音轨")
	r.choosePopup("关闭")
	r.until("subtitles turned off", func() bool {
		ts, _ := m.Tracks(t.Context())
		return !slices.ContainsFunc(ts, func(tr playback.Track) bool { return tr.Kind == playback.TrackSubtitle && tr.Selected })
	})
	ep1 := seriesByTitle(t, r.app, "灯塔来信")
	eps, err := r.app.Episodes(t.Context(), ep1.Series.ID)
	if err != nil {
		t.Fatal(err)
	}
	assetID := eps[0].Assets[0].Asset.ID
	r.until("SubtitleOff saved in store", func() bool {
		pr, err := r.app.Prefs(t.Context(), assetID)
		return err == nil && pr.SubtitleOff
	})

	// Attach the discovered English external sidecar.
	r.openPopup("字幕和音轨")
	r.choosePopup("英语（外挂）")
	r.until("external sidecar loaded", func() bool {
		ts, _ := m.Tracks(t.Context())
		return slices.ContainsFunc(ts, func(tr playback.Track) bool { return tr.External && tr.Selected && tr.Language == "en" })
	})
	r.until("sidecar path persisted", func() bool {
		pr, err := r.app.Prefs(t.Context(), assetID)
		return err == nil && !pr.SubtitleOff && strings.HasSuffix(pr.SubtitlePath, ".en.ass")
	})

	// Switch audio track to English.
	r.openPopup("字幕和音轨")
	r.choosePopup("英语，配音")
	r.until("English audio selected", func() bool {
		ts, _ := m.Tracks(t.Context())
		return slices.ContainsFunc(ts, func(tr playback.Track) bool { return tr.ID == "a2" && tr.Selected })
	})
	r.until("audio language persisted", func() bool {
		pr, err := r.app.Prefs(t.Context(), assetID)
		return err == nil && pr.AudioLang == "eng"
	})

	// Nudge subtitle delay forward twice (+0.2 s) and back once (+0.1 s).
	r.openPopup("字幕和音轨")
	r.choosePopup("字幕延后")
	r.choosePopup("字幕延后")
	r.popupItem("字幕延迟　0.2 秒")
	r.until("delay +200ms in engine", func() bool { return m.State().SubtitleDelay == 200*time.Millisecond })

	r.choosePopup("字幕提前")
	r.popupItem("字幕延迟　0.1 秒")
	r.closePopup()
	r.until("delay +100ms in engine", func() bool { return m.State().SubtitleDelay == 100*time.Millisecond })
	r.until("delay persisted in store", func() bool {
		pr, err := r.app.Prefs(t.Context(), assetID)
		return err == nil && pr.SubtitleDelay == 100*time.Millisecond
	})
}

func TestTrackMenuFollowsFile(t *testing.T) {
	for _, change := range []string{"episode", "sidecar"} {
		t.Run(change, func(t *testing.T) {
			r, p, m := heldPlayer(t, playback.Track{Kind: playback.TrackAudio, ID: "a1", Language: "en"})
			items := p.open.Peek().Playlist()
			sidecar := func(i int, ext string) string {
				return strings.TrimSuffix(items[i].Path, ".mkv") + ".en." + ext
			}
			for i := range 2 {
				if err := os.WriteFile(sidecar(i, "ass"), []byte("[Script Info]"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			wakePlayerControls(r)
			r.openPopup("字幕和音轨")
			r.popupItem("英语（外挂）")
			r.popupItem("音轨")
			var want string
			switch change {
			case "episode":
				r.choosePopup("字幕延后")
				r.until("first delay", func() bool { return m.State().SubtitleDelay == 100*time.Millisecond })
				r.closePopup()
				r.Key(0, ui.KeyN)
				r.until("second file opening", func() bool { return len(m.State().Opens) == 2 && p.snap.Peek().Index == 1 })
				if v := p.tracks.Peek(); p.hold.Peek() != 0 || len(v.files) != 0 || len(v.tracks) != 0 || p.delay.Peek() != 0 {
					t.Errorf("old track menu during open: hold=%d streams=%+v delay=%v", p.hold.Peek(), v, p.delay.Peek())
				}
				emitPlayerEvent(t, m, playback.EventLoaded, playback.OutcomeNone)
				want = sidecar(1, "ass")
			case "sidecar":
				// Same count and display name. The click must use the new path.
				want = sidecar(0, "srt")
				if err := os.Rename(sidecar(0, "ass"), want); err != nil {
					t.Fatal(err)
				}
				emitPlayerEvent(t, m, playback.EventTracksChanged, playback.OutcomeNone)
			}
			r.until("updated sidecar", func() bool {
				files := p.tracks.Peek().files
				return len(files) == 1 && files[0].Path == want && p.bill.Peek() != nil && p.bill.Peek().key == p.snap.Peek().Item.Path
			})
			if change == "sidecar" {
				// The open system menu is a snapshot. Ignore its stale path.
				r.choosePopup("英语（外挂）")
				r.Key(0, ui.KeyM)
				r.until("commands drained", func() bool { return m.State().Muted })
				if ts, _ := m.Tracks(t.Context()); slices.ContainsFunc(ts, func(t playback.Track) bool { return t.External }) {
					t.Fatal("attached the old sidecar")
				}
			}
			r.openPopup("字幕和音轨")
			r.choosePopup("英语（外挂）")
			id := p.bill.Peek().ep.Assets[0].Asset.ID
			var saved domain.AssetPrefs
			r.until("subtitle choice saved", func() bool {
				saved, _ = r.app.Prefs(t.Context(), id)
				return saved.SubtitlePath != ""
			})
			if saved.SubtitlePath != want {
				t.Fatalf("attached %q, want %q", saved.SubtitlePath, want)
			}
		})
	}
}

func TestTrackMenuLatePicker(t *testing.T) {
	r, p := danmakuPlayer(t, "")
	m := <-r.mocks
	path := filepath.Join(r.dir, "first.srt")
	if err := os.WriteFile(path, []byte("1\n00:00:01,000 --> 00:00:02,000\nhello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var release func()
	r.desk.PickSubtitle = func() string {
		// The next command reaches the engine while the picker is open.
		// Its result is queued before the window learns of the new file.
		p.advance()
		release = holdPlayerCommands(p)
		return path
	}
	r.openPopup("字幕和音轨")
	r.choosePopup("添加字幕文件…")
	r.until("second episode playing", func() bool { return p.playing() && p.snap.Peek().Index == 1 })
	release()
	r.Key(0, ui.KeyM)
	r.until("picker command drained", func() bool { return m.State().Muted })
	if tracks, err := m.Tracks(t.Context()); err != nil || len(tracks) != 0 {
		t.Fatalf("old picker changed the second file: %+v, %v", tracks, err)
	}
}

func TestTrackMenuSubtitlePickerEdges(t *testing.T) {
	var failNext error
	var picked string
	var r *rig
	r = newRigWith(t, func(d *app.Deps, _ string) {
		d.Engine = func() (playback.Backend, error) {
			m := playback.NewMock()
			m.Duration = 24 * time.Minute
			r.mocks <- m
			return &failingSubBackend{Mock: m, subErr: failNext}, nil
		}
	}, "灯塔来信")
	r.desk.PickSubtitle = func() string { return picked }

	h := listen(r)
	_, m := startMedia(r, h)
	r.rest()

	r.openPopup("字幕和音轨")

	// Cancelled picker returns "" and adds nothing.
	picked = ""
	r.choosePopup("添加字幕文件…")
	r.Advance(100 * time.Millisecond)
	if ts, _ := m.Tracks(t.Context()); len(ts) != 0 {
		t.Fatalf("cancelled picker added tracks: %+v", ts)
	}

	// Selecting a real file attaches it as an external subtitle.
	subFile := filepath.Join(r.dir, "extra.srt")
	if err := os.WriteFile(subFile, []byte("1\n00:00:01,000 --> 00:00:02,000\nhello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	picked = subFile
	r.openPopup("字幕和音轨")
	r.choosePopup("添加字幕文件…")
	r.until("picked subtitle loaded", func() bool {
		ts, _ := m.Tracks(t.Context())
		return slices.ContainsFunc(ts, func(tr playback.Track) bool { return tr.External && tr.Title == "extra.srt" && tr.Selected })
	})
	r.press("返回")
	r.until("first engine closed", func() bool { return m.State().Closed })

	// When loading a subtitle fails, the error toast explains the failure and
	// no broken track is added.
	failNext = domain.E(domain.CodeOpenFailed, "bad subtitle", nil)
	_, m2 := startMedia(r, h)
	wakePlayerControls(r)
	r.openPopup("字幕和音轨")
	r.choosePopup("添加字幕文件…")
	r.see("文件可能已损坏或未下载完")
	if ts, _ := m2.Tracks(t.Context()); len(ts) != 0 {
		t.Fatalf("failed subtitle load added track: %+v", ts)
	}
}

func TestDetailVersionsAndPlayFirst(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{
		"海雾与口琴/[甲组] 海雾与口琴 - 01 [1080p HEVC].mkv": "version 1080p",
		"海雾与口琴/海雾与口琴 - 01 [720p AVC].mkv":        "version 720p no group",
		"海雾与口琴/[甲组] 海雾与口琴 - 02 [1080p HEVC].mkv": "episode 2",
	}, nil)
	ctx := t.Context()

	// Add a third version of episode 1 on a removable root, then unplug it so
	// the versions menu shows an unavailable disabled entry too.
	usbDir := filepath.Join(r.dir, "usb-ver")
	offlineVer := filepath.Join(usbDir, "海雾与口琴", "[丙组] 海雾与口琴 - 01 [480p].mkv")
	if err := os.MkdirAll(filepath.Dir(offlineVer), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(offlineVer, []byte("version 480p offline"), 0o644); err != nil {
		t.Fatal(err)
	}
	usbRoot, err := r.app.AddRoot(ctx, usbDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Scan(ctx, usbRoot.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(usbDir); err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Scan(ctx, usbRoot.ID, nil); err != nil {
		t.Fatal(err)
	}
	r.desk.c.Post(r.desk.reload)
	r.until("offline version root in shelf", func() bool {
		v := r.desk.shelf.Peek()
		return v != nil && len(v.offline()) == 1
	})

	// Mark episode 1 watched so the primary button advances to episode 2 and
	// "从第 1 集重看" in the More menu exercises playFirst.
	card := seriesByTitle(t, r.app, "海雾与口琴")
	eps, err := r.app.Episodes(ctx, card.Series.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.app.SetWatched(ctx, eps[0].Episode.ID, true); err != nil {
		t.Fatal(err)
	}
	r.desk.c.Post(r.desk.reload)

	r.press("追番")
	r.until("series poster ready", func() bool { _, ok := r.AccessNamed("海雾与口琴，1 / 2"); return ok })
	r.rest()
	r.press("海雾与口琴，1 / 2")
	r.see("播放第 2 集")
	r.see("3 个版本")
	drainDownloads(r) // a load that ends late rebuilds the page and closes the menu
	r.rest()

	// Pick the 720p version (without a release group, falls back to filename)
	// and verify the offline version is disabled with "硬盘未连接".
	r.openPopup("3 个版本")
	if item := r.popupItem("甲组"); !strings.Contains(item.Subtitle, "1080p") {
		t.Fatal("missing quality", item)
	}
	if item := r.popupItem("丙组"); !item.Disabled || !strings.Contains(item.Subtitle, "硬盘未连接") {
		t.Fatal("missing offline status", item)
	}
	r.choosePopup("海雾与口琴 - 01 [720p AVC].mkv")
	m := <-r.mocks
	r.until("opened 720p version", func() bool {
		opens := m.State().Opens
		return len(opens) == 1 && strings.Contains(opens[0].Path, "720p")
	})
	r.rest() // The mock can open before the player controls have appeared.
	r.press("返回")
	r.until("closed after version play", func() bool { return m.State().Closed && r.desk.player.Peek() == nil })
	drainDownloads(r)
	r.rest()

	// Use More -> 从第 1 集重看 (playFirst) to restart from episode 1 at 0:00.
	r.press("更多")
	r.chooseMenu("从第 1 集重看")
	m2 := <-r.mocks
	r.until("playFirst opened episode 1 from start", func() bool {
		opens := m2.State().Opens
		return len(opens) == 1 && strings.Contains(opens[0].Path, "- 01 ") && opens[0].Start == 0
	})
}

func TestPlayerListMenuJumpAndSwitchVersion(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{
		"海雾与口琴/[甲组] 海雾与口琴 - 01 [1080p HEVC].mkv": "version 1080p",
		"海雾与口琴/[乙组] 海雾与口琴 - 01 [720p AVC].mkv":   "version 720p",
		"海雾与口琴/[甲组] 海雾与口琴 - 02 [1080p HEVC].mkv": "episode 2",
		"海雾与口琴/[甲组] 海雾与口琴 - 03 [1080p HEVC].mkv": "episode 3",
	}, nil)
	r.see("最近添加")
	r.press("追番")
	r.until("poster ready", func() bool { _, ok := r.AccessNamed("海雾与口琴，未看"); return ok })
	r.rest()
	r.press("海雾与口琴，未看")
	r.see("第 3 集")
	r.rest()

	// Start from episode 2 so the playlist contains [ep2, ep3].
	h := listen(r)
	r.press("第 2 集")
	m := <-r.mocks
	r.until("playing ep 2", func() bool { return h.info.Artist == "第 2 集" })
	wakePlayerControls(r)

	// Jump forward to episode 3 via 选集 (in-playlist jump reuses the same engine).
	r.press("选集")
	r.Advance(menuTime)
	r.press("第 3 集")
	r.until("jumped in playlist to ep 3", func() bool {
		return h.info.Artist == "第 3 集" && len(m.State().Opens) == 2
	})

	// Jump back to episode 1 (not in [ep2, ep3], so jump restarts with a new engine).
	r.press("选集")
	r.Advance(menuTime)
	r.press("第 1 集")
	m2 := nextMock(r)
	r.until("restarted on ep 1", func() bool {
		return h.info.Artist == "第 1 集" && len(m2.State().Opens) == 1 && r.desk.player.Peek().playing()
	})
	wakePlayerControls(r)

	// Episode 1 has two versions; switch between them inside 选集.
	firstPath := m2.State().Opens[0].Path
	wantGroup := "乙组"
	wantSubstr := "720p"
	if strings.Contains(firstPath, "720p") {
		wantGroup = "甲组"
		wantSubstr = "1080p"
	}
	r.press("选集")
	r.Advance(menuTime)
	r.see("版本")
	r.press(wantGroup)
	r.until("switched version in player", func() bool {
		opens := m2.State().Opens
		return len(opens) == 2 && strings.Contains(opens[1].Path, wantSubstr)
	})

	// Pending/unidentified file shows "文件待确认" in 选集.
	p := r.desk.player.Peek()
	p.c.Post(func() { p.restart(app.PlayRequest{Path: filepath.Join(r.dir, "unknown.mkv")}) })
	nextMock(r)
	r.until("playing pending file", func() bool { return h.info.Title == "unknown.mkv" })
	wakePlayerControls(r)
	r.press("选集")
	r.Advance(menuTime)
	r.see("文件待确认")
}

func TestTrackMenuDoesNotOpenAfterFocusMoves(t *testing.T) {
	r, p, m := heldPlayer(t)
	wakePlayerControls(r)
	release := holdPlayerCommands(p)
	r.press("字幕和音轨")
	if err := r.Focus("倍速"); err != nil {
		t.Fatal(err)
	}
	release()
	r.Key(0, ui.KeyM)
	r.until("commands drained", func() bool { return m.State().Muted })
	r.Frame()
	if r.popup.close != nil || p.hold.Peek() != 0 || !r.Focused("倍速") {
		t.Fatal("late track list opened over another control")
	}
}

func TestTrackMenuIgnoresPreviousEpisode(t *testing.T) {
	r, p, m := heldPlayer(t)
	wakePlayerControls(r)
	r.openPopup("字幕和音轨")
	p.advance()
	r.until("next file", func() bool { return len(m.State().Opens) == 2 && p.snap.Peek().Index == 1 })
	emitPlayerEvent(t, m, playback.EventLoaded, playback.OutcomeNone)
	r.until("playing", p.playing)
	r.choosePopup("字幕延后")
	r.closePopup()
	r.Key(0, ui.KeyM)
	r.until("commands drained", func() bool { return m.State().Muted })
	if p.delay.Peek() != 0 || m.State().SubtitleDelay != 0 || p.hold.Peek() != 0 {
		t.Fatal("old menu changed the next episode")
	}
}
