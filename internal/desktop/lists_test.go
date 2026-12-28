package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

func TestHistoryRowsPlayAndClear(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{
		"海雾与口琴/[组] 海雾与口琴 - 01 [1080p].mkv": "matched ep1",
	}, nil)

	// Put a pending video in a second root so we can test both normal playAsset
	// and offline playAsset failure.
	extraDir := filepath.Join(r.dir, "extra")
	pendingPath := filepath.Join(extraDir, "loose_clip.mkv")
	if err := os.MkdirAll(extraDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pendingPath, []byte("unmatched clip"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	extraRoot, err := r.app.AddRoot(ctx, extraDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Scan(ctx, extraRoot.ID, nil); err != nil {
		t.Fatal(err)
	}

	s1 := seriesByTitle(t, r.app, "海雾与口琴")
	saveProgress(t, r, app.PlayRequest{SeriesID: s1.Series.ID}, 45*time.Second)
	saveProgress(t, r, app.PlayRequest{Path: pendingPath}, 90*time.Second)
	r.desk.c.Post(r.desk.reload)

	r.press("观看历史")
	r.see("今天")
	r.see("海雾与口琴")
	r.see("第 1 集")
	r.see("loose_clip.mkv")
	r.see("待确认")
	r.see("看了")
	r.rest()

	// Clicking play on a matched history row opens that episode.
	r.press("播放 海雾与口琴")
	m := <-r.mocks
	r.until("played matched history row", func() bool {
		opens := m.State().Opens
		return len(opens) == 1 && strings.Contains(opens[0].Path, "海雾与口琴")
	})
	r.press("返回")
	r.until("closed matched playback", func() bool { return m.State().Closed && r.desk.player.Peek() == nil })
	r.rest()

	// Clicking play on a pending history row invokes playAsset and opens the file.
	r.press("播放 loose_clip.mkv")
	m2 := nextMock(r)
	r.until("playAsset opened pending file", func() bool {
		opens := m2.State().Opens
		return len(opens) == 1 && opens[0].Path == pendingPath
	})
	r.press("返回")
	r.until("closed pending playback", func() bool { return m2.State().Closed && r.desk.player.Peek() == nil })
	r.rest()

	// Unplug the root holding loose_clip.mkv: playAsset reports that the disk is disconnected.
	if err := os.RemoveAll(extraDir); err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Scan(ctx, extraRoot.ID, nil); err != nil {
		t.Fatal(err)
	}
	r.desk.c.Post(r.desk.reload)
	r.until("extra root offline", func() bool {
		v := r.desk.shelf.Peek()
		return v != nil && len(v.offline()) == 1
	})
	r.press("播放 loose_clip.mkv")
	r.see("找不到文件，请检查硬盘是否连接")

	// Delete one history entry, then clear the rest through the confirmation dialog.
	before, err := r.app.History(ctx, 50, 0)
	if err != nil || len(before) < 2 {
		t.Fatalf("expected at least 2 history items, got %d, %v", len(before), err)
	}
	r.press("删除记录")
	r.until("one history row removed", func() bool {
		now, err := r.app.History(ctx, 50, 0)
		return err == nil && len(now) == len(before)-1
	})

	r.press("清空")
	r.see("清空观看历史？")
	r.press("清空")
	r.see("没有观看记录")
	if left, err := r.app.History(ctx, 50, 0); err != nil || len(left) != 0 {
		t.Fatalf("history not empty after clear: %+v, %v", left, err)
	}
}

func TestKindName(t *testing.T) {
	cases := []struct {
		kind domain.EpisodeKind
		want string
	}{
		{domain.EpisodeRegular, "正片"},
		{"", "正片"},
		{domain.EpisodeMovie, "剧场版"},
		{domain.EpisodeSpecial, "特别篇"},
		{domain.EpisodeOVA, "OVA"},
		{domain.EpisodeOAD, "OAD"},
		{domain.EpisodeOpening, "无字幕片头"},
		{domain.EpisodeEnding, "无字幕片尾"},
		{domain.EpisodeOther, "其他"},
	}
	for _, tc := range cases {
		if got := kindName(string(tc.kind)); got != tc.want {
			t.Errorf("kindName(%q) = %q, want %q", tc.kind, got, tc.want)
		}
	}
}

func TestEpisodeName(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	cases := []struct {
		ep   domain.Episode
		want string
	}{
		{domain.Episode{Kind: domain.EpisodeRegular, Number: f(1)}, "第 1 集"},
		{domain.Episode{Kind: domain.EpisodeRegular, Number: f(12.5)}, "第 12.5 集"},
		{domain.Episode{Kind: domain.EpisodeRegular, Absolute: f(24)}, "第 24 集"},
		{domain.Episode{Kind: domain.EpisodeRegular}, "未编号"},
		{domain.Episode{Kind: domain.EpisodeMovie, Number: f(1)}, "剧场版"},
		{domain.Episode{Kind: domain.EpisodeMovie, Number: f(2)}, "剧场版 2"},
		{domain.Episode{Kind: domain.EpisodeSpecial}, "特别篇"},
		{domain.Episode{Kind: domain.EpisodeSpecial, Number: f(3)}, "特别篇 3"},
		{domain.Episode{Kind: domain.EpisodeOVA, Number: f(1)}, "OVA"},
		{domain.Episode{Kind: domain.EpisodeOVA, Number: f(2)}, "OVA 2"},
		{domain.Episode{Kind: domain.EpisodeOAD, Number: f(2)}, "OAD 2"},
		{domain.Episode{Kind: domain.EpisodeOpening, Number: f(1)}, "无字幕片头"},
		{domain.Episode{Kind: domain.EpisodeOpening, Number: f(2)}, "无字幕片头 2"},
		{domain.Episode{Kind: domain.EpisodeEnding, Number: f(2)}, "无字幕片尾 2"},
		{domain.Episode{Kind: domain.EpisodeOther, Number: f(4)}, "其他 4"},
	}
	for _, tc := range cases {
		if got := episodeName(tc.ep); got != tc.want {
			t.Errorf("episodeName(%+v) = %q, want %q", tc.ep, got, tc.want)
		}
	}
}

func TestWordsTimeAndFormatting(t *testing.T) {
	spentCases := []struct {
		d    time.Duration
		want string
	}{
		{0, "看了不到 1 分钟"},
		{59 * time.Second, "看了不到 1 分钟"},
		{time.Minute, "看了 1 分钟"},
		{90 * time.Second, "看了 2 分钟"},
		{24 * time.Minute, "看了 24 分钟"},
	}
	for _, tc := range spentCases {
		if got := spent(tc.d); got != tc.want {
			t.Errorf("spent(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}

	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 10, 15, 14, 0, 0, 0, loc) // Thursday
	dayCases := []struct {
		t        time.Time
		dayWant  string
		seenWant string
	}{
		{now.Add(2 * time.Hour), "今天", "今天"},
		{time.Date(2026, 10, 15, 9, 0, 0, 0, loc), "今天", "今天"},
		{time.Date(2026, 10, 14, 10, 0, 0, 0, loc), "昨天", "昨天"},
		{time.Date(2026, 10, 14, 21, 0, 0, 0, loc), "昨天", "昨晚"},
		{time.Date(2026, 10, 13, 12, 0, 0, 0, loc), "前天", "前天"},
		{time.Date(2026, 10, 12, 12, 0, 0, 0, loc), "周一", "周一"},
		{time.Date(2026, 10, 9, 12, 0, 0, 0, loc), "周五", "周五"},
		{time.Date(2026, 10, 1, 12, 0, 0, 0, loc), "10 月 1 日", "10 月 1 日"},
		{time.Date(2025, 12, 31, 23, 0, 0, 0, loc), "2025 年 12 月 31 日", "2025 年 12 月 31 日"},
	}
	for _, tc := range dayCases {
		if got := dayName(now, tc.t); got != tc.dayWant {
			t.Errorf("dayName(%v) = %q, want %q", tc.t, got, tc.dayWant)
		}
		if got := lastSeen(now, tc.t); got != tc.seenWant {
			t.Errorf("lastSeen(%v) = %q, want %q", tc.t, got, tc.seenWant)
		}
	}

	i := func(v int) *int { return &v }
	seasonCases := []struct {
		s    *domain.Season
		want string
	}{
		{nil, "剧集"},
		{&domain.Season{Title: "最终季"}, "最终季"},
		{&domain.Season{}, "剧集"},
		{&domain.Season{Number: i(0)}, "特别篇"},
		{&domain.Season{Number: i(1)}, "第一季"},
		{&domain.Season{Number: i(10)}, "第十季"},
		{&domain.Season{Number: i(11)}, "第 11 季"},
	}
	for _, tc := range seasonCases {
		if got := seasonName(tc.s); got != tc.want {
			t.Errorf("seasonName(%+v) = %q, want %q", tc.s, got, tc.want)
		}
	}

	if got := clock(-5 * time.Second); got != "0:00" {
		t.Errorf("clock(-5s) = %q", got)
	}
	if got := clock(time.Hour + 2*time.Minute + 3*time.Second); got != "1:02:03" {
		t.Errorf("clock(1h2m3s) = %q", got)
	}

	if got := release(domain.Release{Source: "BDRip"}, domain.MediaInfo{Height: 1080, VideoCodec: "hevc"}); got != "1080p · BDRip · HEVC" {
		t.Errorf("release = %q", got)
	}
	if got := languages([]string{"zh-Hans", "cht", "jpn", "en-US", "ko", "und", "fr"}); got != "简体、繁体、日语、英语、韩语、fr" {
		t.Errorf("languages = %q", got)
	}
}

func TestFailureMessages(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{domain.E(domain.CodeNotFound, "op", nil), "找不到内容"},
		{domain.E(domain.CodeUnavailable, "op", nil), "找不到文件，请检查硬盘是否连接"},
		{domain.E(domain.CodeOpenFailed, "op", nil), "文件可能已损坏或未下载完"},
		{domain.E(domain.CodeBackendUnavailable, "op", nil), "缺少播放组件 libmpv"},
		{domain.E(domain.CodeTimeout, "op", nil), "请求超时"},
		{domain.E(domain.CodeConflict, "op", nil), "有多部同名番剧，请填写完整番名"},
		{domain.E(domain.CodeInvalidArgument, "op", nil), "内容有误，请检查"},
		{domain.E(domain.CodeInternal, "op", nil), "出错了，请重试"},
		{errors.New("plain error"), "出错了，请重试"},
	}
	for _, tc := range cases {
		if got := failure(tc.err); got != tc.want {
			t.Errorf("failure(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestDownloadStateAndFailure(t *testing.T) {
	stateCases := []struct {
		dl   domain.Download
		want string
	}{
		{domain.Download{State: domain.DownloadQueued}, "等待中"},
		{domain.Download{State: domain.DownloadFetching}, "获取信息"},
		{domain.Download{State: domain.DownloadChecking}, "检查文件"},
		{domain.Download{State: domain.DownloadPaused}, "已暂停"},
		{domain.Download{State: domain.DownloadRunning}, "正在下载"},
		{domain.Download{State: domain.DownloadDone}, "已完成"},
		{domain.Download{State: domain.DownloadFailed, Code: domain.CodeConflict}, "已有同名文件，请移走后重试"},
		{domain.Download{State: domain.DownloadFailed, Code: domain.CodeUnavailable}, "无法写入，请检查硬盘连接和空间"},
		{domain.Download{State: domain.DownloadFailed, Code: domain.CodeTimeout}, "连接超时，请重试"},
	}
	for _, tc := range stateCases {
		if got := downloadState(tc.dl); got != tc.want {
			t.Errorf("downloadState(%+v) = %q, want %q", tc.dl, got, tc.want)
		}
	}

	failCases := []struct {
		code domain.Code
		want string
	}{
		{domain.CodeConflict, "已在下载列表中，请查看下载"},
		{domain.CodeInvalidArgument, "资源无效，请更换资源"},
		{domain.CodeTimeout, "连接超时，请重试"},
		{domain.CodeUnavailable, "资源不可用，请重试"},
		{domain.CodeOpenFailed, "无法打开文件，请检查下载位置"},
		{domain.CodeNotFound, "找不到文件，请检查下载位置"},
		{domain.CodeUnsupported, "不支持此资源，请更换资源"},
		{domain.CodeInternal, "下载失败，请重试"},
	}
	for _, tc := range failCases {
		if got := downloadFailure(tc.code); got != tc.want {
			t.Errorf("downloadFailure(%v) = %q, want %q", tc.code, got, tc.want)
		}
	}
}
