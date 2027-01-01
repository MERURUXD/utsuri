package desktop

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

func writeSolidPNG(t *testing.T, dir, name string, w, h int, c color.NRGBA) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeHalfPNG(t *testing.T, dir, name string, w, h int, left, right color.NRGBA) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < w/2 {
				img.SetNRGBA(x, y, left)
			} else {
				img.SetNRGBA(x, y, right)
			}
		}
	}
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeTwoColorLogoPNG(t *testing.T, dir, name string, w, h int, c1, c2 color.NRGBA) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < w/2 {
				img.SetNRGBA(x, y, c1)
			} else {
				img.SetNRGBA(x, y, c2)
			}
		}
	}
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDetailThreeStatesAndBlurToggle(t *testing.T) {
	r := newRig(t, "夕凪来信")
	r.see("最近添加")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	eps, err := r.app.Episodes(t.Context(), id)
	if err != nil || len(eps) != 3 {
		t.Fatalf("episodes: %+v, %v", eps, err)
	}

	backdropPath := writeSolidPNG(t, r.dir, "backdrop.png", 320, 180, color.NRGBA{R: 120, G: 165, B: 230, A: 255})
	logoPath := writeSolidPNG(t, r.dir, "logo.png", 300, 90, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	stillPath := writeSolidPNG(t, r.dir, "still1.png", 160, 90, color.NRGBA{R: 200, G: 120, B: 60, A: 255})
	veiledPath := writeSolidPNG(t, r.dir, "still1_v.png", 160, 90, color.NRGBA{R: 40, G: 40, B: 50, A: 255})

	m := domain.Metadata{
		SeriesID: id, Origin: domain.OriginManual, CheckedAt: time.Now(),
		Subject: domain.Subject{
			ID: 101, Title: "夕凪来信", Original: "夕凪のレター", Kind: domain.SeriesTV,
			AirDate: "2026-07-04", Episodes: 3, Score: 8.1, Votes: 6214, Rank: 213,
			Counts: [10]int{10, 20, 30, 50, 100, 200, 500, 1000, 780, 500},
			Tags:   []string{"原创", "治愈", "海边", "日常"},
			Summary: "海边小镇的邮局每天傍晚会收到一封没有寄件人的信。" +
				"刚上任的见习邮递员澪决定把它们一封封送到该去的地方，也慢慢读懂了那些没能说出口的话。" +
				"风停下来的二十分钟，是镇上所有人都在等信的时间。" +
				"送信的路上，她认识了总是迟到的渡轮售票员美绪，还有守着旧灯塔、从不拆信的少年。" +
				"随着夏天过去，没有寄件人的信越来越少，澪才发现最后一封信上写着自己的名字。",
		},
		Episodes: []domain.SubjectEpisode{
			{ID: 1, Kind: domain.EpisodeRegular, Number: 1, Title: "风停的二十分钟", AirDate: "2026-07-04"},
			{ID: 2, Kind: domain.EpisodeRegular, Number: 2, Title: "红色邮筒", AirDate: "2026-07-11"},
			{ID: 3, Kind: domain.EpisodeRegular, Number: 3, Title: "第一封回信", AirDate: "2026-07-18"},
		},
	}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(ok, err)
	}

	var curArt domain.Artwork
	var mu sync.Mutex
	r.desk.requests.Wait()
	r.desk.calls.artwork = func(context.Context, domain.SeriesID) (domain.Artwork, error) {
		mu.Lock()
		defer mu.Unlock()
		return curArt, nil
	}

	// State M: no backdrop -> number cards, no blur toggle, original title shown as text.
	r.desk.openSeries(id, "library")
	r.see("夕凪のレター")
	r.see("风停的二十分钟")
	r.see("6214 人，第 213 名")
	r.see("展开")
	if _, ok := r.AccessNamed("模糊未看剧照"); ok {
		t.Fatal("state M must not show blur toggle")
	}
	// Expand and collapse summary.
	r.rest()
	r.press("展开")
	r.see("收起")
	r.rest()
	r.press("收起")
	r.see("展开")

	// State N: backdrop + logo, no stills -> logo accessible name, number cards, no blur toggle.
	r.desk.goBack()
	r.rest()
	mu.Lock()
	curArt = domain.Artwork{Backdrop: backdropPath, Logos: []string{logoPath}}
	mu.Unlock()
	r.desk.openSeries(id, "")
	r.until("logo rendered", func() bool { _, ok := r.AccessNamed("夕凪のレター"); return ok })
	r.see("风停的二十分钟")
	if _, ok := r.AccessNamed("模糊未看剧照"); ok {
		t.Fatal("state N must not show blur toggle")
	}

	// State A: backdrop + logo + stills -> still cards, blur toggle, row/grid toggle, arrows.
	r.desk.goBack()
	r.rest()
	mu.Lock()
	curArt = domain.Artwork{
		Backdrop: backdropPath,
		Logos:    []string{logoPath},
		Stills:   map[domain.EpisodeID]domain.Still{eps[0].Episode.ID: {File: stillPath, Veiled: veiledPath}},
	}
	mu.Unlock()
	r.desk.openSeries(id, "")
	r.see("第 1 集　风停的二十分钟")
	r.see("未看剧照已模糊")
	blurInfo, ok := r.AccessByRole(ui.RoleToggleButton, "模糊未看剧照")
	if !ok || !blurInfo.Checked {
		t.Fatalf("blur toggle state: %+v, ok=%v", blurInfo, ok)
	}
	// Hovering an unseen card never lifts the blur.
	if err := r.Hover("第 1 集 风停的二十分钟"); err != nil {
		t.Fatal(err)
	}
	r.rest()
	if !r.prefs.Get().BlurStills || !r.HasText("未看剧照已模糊") {
		t.Fatal("hover lifted blur")
	}
	// Toggle blur off -> "未看剧照已显示", pressed=false.
	r.press("模糊未看剧照")
	r.see("未看剧照已显示")
	blurInfo, _ = r.AccessByRole(ui.RoleToggleButton, "模糊未看剧照")
	if blurInfo.Checked || r.prefs.Get().BlurStills {
		t.Fatalf("blur should be off: %+v", blurInfo)
	}
	// Toggle to grid mode -> arrows disappear.
	if _, ok := r.AccessNamed("向前"); !ok {
		t.Fatal("expected prev arrow in row mode")
	}
	r.press("全部剧集")
	r.until("grid hides arrows", func() bool {
		_, prev := r.AccessNamed("向前")
		_, next := r.AccessNamed("向后")
		return !prev && !next
	})
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("untracked reads: %q", missed)
	}
}

func TestDetailDarkPictureInLightThemeAndLogoRules(t *testing.T) {
	r := newRig(t, "夜航")
	r.see("最近添加")
	id := r.desk.shelf.Peek().cards[0].Series.ID

	darkBackdrop := writeHalfPNG(t, r.dir, "dark_bp.png", 320, 180,
		color.NRGBA{R: 12, G: 18, B: 38, A: 255},
		color.NRGBA{R: 180, G: 190, B: 210, A: 255},
	)
	// First logo: two dark colors -> low contrast against dark wash (< 3), must be skipped.
	badLogo := writeTwoColorLogoPNG(t, r.dir, "bad_logo.png", 200, 60,
		color.NRGBA{R: 25, G: 15, B: 50, A: 255},
		color.NRGBA{R: 15, G: 40, B: 30, A: 255},
	)
	// Second logo: tall monochrome -> accepted and rendered tall with title at right.
	tallLogo := writeSolidPNG(t, r.dir, "tall_logo.png", 60, 200, color.NRGBA{R: 10, G: 10, B: 10, A: 255})

	m := domain.Metadata{
		SeriesID: id, Origin: domain.OriginManual, CheckedAt: time.Now(),
		Subject: domain.Subject{ID: 202, Title: "夜航", Original: "Night Flight", Kind: domain.SeriesTV},
	}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
	r.desk.requests.Wait()
	r.desk.calls.artwork = func(context.Context, domain.SeriesID) (domain.Artwork, error) {
		return domain.Artwork{Backdrop: darkBackdrop, Logos: []string{badLogo, tallLogo}}, nil
	}
	r.SetDark(false)
	r.desk.openSeries(id, "")
	// Until the logo is there the original title stands below as text.
	r.until("tall logo chosen", func() bool {
		logo, ok := r.AccessNamed("Night Flight")
		title, there := r.AccessByRole(ui.RoleHeading, "夜航")
		return ok && there && title.Bounds.X > logo.Bounds.X
	})
	r.rest()

	// Verify the left hero area stays dark in light theme while the area below hero is light ground.
	img := r.Image()
	heroPx := img.RGBAAt(260, 120)
	belowPx := img.RGBAAt(260, 750)
	heroLum := luminance(s.RGB(heroPx.R, heroPx.G, heroPx.B))
	belowLum := luminance(s.RGB(belowPx.R, belowPx.G, belowPx.B))
	if heroLum >= 0.25 {
		t.Fatalf("dark photo in light theme should keep hero dark, got %+v (lum %.3f)", heroPx, heroLum)
	}
	if belowLum <= 0.65 {
		t.Fatalf("page below dark hero in light theme should stay light ground, got %+v (lum %.3f)", belowPx, belowLum)
	}
	// The bar's icons stand on the dark picture and must be light.
	fold, ok := r.AccessNamed("切换侧栏")
	if !ok {
		t.Fatal("no fold button")
	}
	brightest := 0.0
	for y := int(fold.Bounds.Y); y < int(fold.Bounds.Y+fold.Bounds.H); y++ {
		for x := int(fold.Bounds.X); x < int(fold.Bounds.X+fold.Bounds.W); x++ {
			px := img.RGBAAt(x, y)
			brightest = max(brightest, luminance(s.RGB(px.R, px.G, px.B)))
		}
	}
	if brightest < 0.4 {
		t.Fatalf("bar icons are dark on a dark picture: %.3f", brightest)
	}
	// Tall logo stands to the left of the Chinese heading.
	logoInfo, _ := r.AccessNamed("Night Flight")
	titleInfo, ok := r.AccessByRole(ui.RoleHeading, "夜航")
	if !ok || titleInfo.Bounds.X <= logoInfo.Bounds.X {
		t.Fatalf("tall logo %+v should stand left of title %+v", logoInfo.Bounds, titleInfo.Bounds)
	}
}

func TestDetailSeasonsExtrasCardsAndFolding(t *testing.T) {
	r := newRig(t, "长篇番")
	r.see("最近添加")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	eps, err := r.app.Episodes(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	// Mark ep1 watched, ep2 in progress, ep3 unstarted.
	if err := r.app.SetWatched(t.Context(), eps[0].Episode.ID, true); err != nil {
		t.Fatal(err)
	}
	eps, _ = r.app.Episodes(t.Context(), id)
	eps[1].Assets[0].Progress = &domain.PlaybackProgress{
		AssetID: eps[1].Assets[0].Asset.ID, Position: 12*time.Minute + 8*time.Second, Duration: 24 * time.Minute,
	}
	// Give ep3 two versions to test the versions popover.
	secondAsset := eps[2].Assets[0]
	secondAsset.Asset.ID = 999
	secondAsset.Asset.Release.Group = "另一字幕组"
	eps[2].Assets = append(eps[2].Assets, secondAsset)

	// Build 28 episodes for season 2 (to test folding at 24), plus unaired and no-file episodes, and extras tab.
	s2Eps := make([]app.SeasonEpisode, 0, 28)
	for i := 1; i <= 26; i++ {
		s2Eps = append(s2Eps, app.SeasonEpisode{
			Number: float64(i),
			Online: domain.SubjectEpisode{ID: 100 + i, Kind: domain.EpisodeRegular, Number: float64(i), Title: "旅途" + string(rune('A'+(i-1)%26)), AirDate: "2025-12-20"},
			Aired:  true,
		})
	}
	s2Eps = append(s2Eps, app.SeasonEpisode{
		Number: 27,
		Online: domain.SubjectEpisode{ID: 127, Kind: domain.EpisodeRegular, Number: 27, AirDate: "2027-01-03"},
		Aired:  false,
	})
	s1 := app.Season{
		Number:   1,
		Subjects: []domain.Subject{{ID: 301, Title: "长篇番 第一季", AirDate: "2024-04-01", Votes: 500}},
		Episodes: []app.SeasonEpisode{
			{Number: 1, Local: &eps[0], Online: domain.SubjectEpisode{Title: "第一话", AirDate: "2024-04-01"}, Aired: true},
			{Number: 2, Local: &eps[1], Online: domain.SubjectEpisode{Title: "第二话", AirDate: "2024-04-08"}, Aired: true},
			{Number: 3, Local: &eps[2], Online: domain.SubjectEpisode{Title: "第三话", AirDate: "2024-04-15"}, Aired: true},
		},
	}
	s2 := app.Season{
		Number:   2,
		Subjects: []domain.Subject{{ID: 302, Title: "长篇番 第二季", AirDate: "2029-01-01"}}, // future -> 开播后可以打分
		Episodes: s2Eps,
	}
	extras := app.Season{
		Number: 0,
		Episodes: []app.SeasonEpisode{
			{Number: 1, Online: domain.SubjectEpisode{Kind: domain.EpisodeSpecial, Number: 1, Title: "温泉篇"}, Aired: true},
		},
	}

	r.desk.calls.seasons = func([]domain.EpisodeView, domain.Metadata) []app.Season {
		return []app.Season{s1, s2, extras}
	}

	var revealed string
	r.desk.Reveal = func(p string) { revealed = p }

	r.desk.openSeries(id, "")
	r.see("第一季")
	r.see("第二季")
	r.see("特别篇")
	// Initial tab is season 1 (holds card.Next = ep2).
	r.see("看到 12:08")
	r.see("2 个版本")
	r.see("第一季评分")

	// The current season is told by its ink alone.
	r.rest()
	on, _ := r.AccessByRole(ui.RoleTab, "第一季")
	img := r.Image()
	if in, out := img.RGBAAt(int(on.Bounds.X)+1, int(on.Bounds.Y)+1), img.RGBAAt(int(on.Bounds.X)-4, int(on.Bounds.Y)+1); in != out {
		t.Fatalf("current season has a fill: %v on %v", in, out)
	}

	// Open the versions menu.
	drainDownloads(r) // a load that ends late rebuilds the page and closes the menu
	r.rest()
	r.openPopup("2 个版本")
	r.popupItem("另一字幕组")
	r.closePopup()

	// Context menu on local episode.
	r.rest()
	if err := r.RightClick("第 1 集 第一话"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.Menu(), "标记为未看") {
		t.Fatalf("context menu missing 标记为未看: %q", r.Menu())
	}
	if err := r.ChooseMenuItem("在访达中显示"); err != nil {
		t.Fatal(err)
	}
	if revealed == "" {
		t.Fatal("context menu reveal did not run")
	}

	// Switch to season 2 -> folded at 24, shows "显示后面 3 集", future subject says "开播后可以打分".
	r.press("第二季")
	r.see("第二季评分")
	r.see("开播后可以打分")
	r.see("12月20日　无文件")
	r.see("显示后面 3 集")
	if r.HasText("1月3日 播出") {
		t.Fatal("episode 27 should be folded initially")
	}
	r.Scroll(ui.Point{X: 700, Y: 700}, 0, 600)
	r.rest()
	r.press("显示后面 3 集")
	r.see("1月3日 播出")
	r.see("尚未播出")

	// Scroll back up to switch to extras tab -> no ratings heading.
	r.Scroll(ui.Point{X: 700, Y: 700}, 0, -600)
	r.rest()
	r.press("特别篇")
	r.see("温泉篇")
	if r.HasText("评分") {
		t.Fatal("extras tab must not show ratings")
	}
}

func TestDetailRatingsInteractionSyncAndPull(t *testing.T) {
	// Configure account available so local-only note shows while signed out.
	f := &accountFake{}
	r := newRigWith(t, func(deps *app.Deps, _ string) {
		deps.Vault = f
		deps.OAuth = bangumi.OAuth{ClientID: "id", ClientSecret: "sec", Transport: f}
	}, "评分测试")
	r.see("最近添加")
	id := r.desk.shelf.Peek().cards[0].Series.ID

	var mu sync.Mutex
	stored := map[int]int{}
	var rateErr error
	var syncCalls atomic.Int32
	var pullCalls atomic.Int32

	r.desk.calls.seasons = func(eps []domain.EpisodeView, _ domain.Metadata) []app.Season {
		return []app.Season{{
			Number: 1,
			Subjects: []domain.Subject{{
				ID: 401, Title: "评分测试", AirDate: "2024-01-01",
				Votes: 1200, Rank: 88, Counts: [10]int{2, 5, 10, 20, 40, 80, 200, 400, 300, 143},
			}},
		}}
	}
	r.desk.calls.rating = func(_ context.Context, sub int) (domain.Rating, error) {
		mu.Lock()
		defer mu.Unlock()
		return domain.Rating{Subject: sub, Score: stored[sub]}, nil
	}
	r.desk.calls.rate = func(_ context.Context, sub, sc int) error {
		mu.Lock()
		defer mu.Unlock()
		if rateErr != nil {
			return rateErr
		}
		stored[sub] = sc
		return nil
	}
	r.desk.calls.syncRatings = func(context.Context) error {
		syncCalls.Add(1)
		return nil
	}
	r.desk.calls.pullRating = func(_ context.Context, sub int) (bool, error) {
		pullCalls.Add(1)
		mu.Lock()
		defer mu.Unlock()
		if stored[sub] != 9 {
			stored[sub] = 9
			return true, nil
		}
		return false, nil
	}

	r.desk.openSeries(id, "")
	r.see("还没打分")
	r.see("1200 人，第 88 名")
	drainDownloads(r) // a load that ends late rebuilds the page and takes the press with it
	r.rest()

	// Hover preview shows "7 分，推荐".
	if err := r.Hover("打 7 分，推荐"); err != nil {
		t.Fatal(err)
	}
	r.see("7 分，推荐")

	// Click 8 -> saves at once, shows "我的评分 8，力荐", "清除", "只存在本机", "登录并同步", calls SyncRatings.
	r.press("打 8 分，力荐")
	r.see("我的评分 8，力荐")
	r.see("清除")
	r.see("只存在本机")
	r.see("登录并同步")
	r.until("sync called", func() bool { return syncCalls.Load() >= 1 })
	if !r.Checked("打 8 分，力荐") {
		t.Fatal("radio 8 should be checked")
	}

	// Keyboard navigation with arrow keys in the radio group updates focus preview.
	if err := r.Focus("打 8 分，力荐"); err != nil {
		t.Fatal(err)
	}
	r.MoveTo(ui.Point{X: 10, Y: 10}) // move mouse away so focus drives preview
	r.Key(0, ui.KeyRight)
	r.see("9 分，神作")

	// Save failure tells the user and reverts.
	mu.Lock()
	rateErr = domain.E(domain.CodeInternal, "rate", nil)
	mu.Unlock()
	r.press("打 6 分，还行")
	r.see("出错了，请重试")
	r.MoveTo(ui.Point{X: 10, Y: 10})
	r.desk.c.Blur()
	r.see("我的评分 8，力荐")
	if !r.Checked("打 8 分，力荐") {
		t.Fatal("rating should revert to 8 on save failure")
	}
	mu.Lock()
	rateErr = nil
	mu.Unlock()

	// Clear rating.
	r.press("清除")
	r.see("还没打分")
	r.until("cleared in store", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return stored[401] == 0
	})

	// Signed in -> pulls rating on season open and updates score.
	r.desk.account.Set(accountView{me: domain.Account{ID: 42, Nickname: "晴空"}})
	r.until("pulled rating", func() bool { return pullCalls.Load() >= 1 })
	r.see("我的评分 9，神作")
	if r.HasText("只存在本机") {
		t.Fatal("signed-in user should not see local-only note")
	}
}

func TestDetailFollowRowStatusAndSmallWindow(t *testing.T) {
	fr := newFollowRig(t, followRigOpts{
		names: []string{"海风"},
		follows: []domain.Follow{{
			Subject: domain.Subject{ID: 501, Title: "海风", Kind: domain.SeriesTV},
			Rule:    domain.FollowRule{Group: "甲组", From: 1},
			Episodes: []domain.FollowEpisode{{
				Number: 4, State: domain.FollowOffered,
				Candidates: []domain.TorrentRelease{{Title: "[甲组] 海风 - 04 [1080p]", Hash: "aaa111"}},
			}},
		}},
	})
	id := fr.desk.shelf.Peek().cards[0].Series.ID
	m := domain.Metadata{
		SeriesID: id, Origin: domain.OriginManual, CheckedAt: time.Now(),
		Subject: domain.Subject{ID: 501, Title: "海风", Kind: domain.SeriesTV},
	}
	if ok, err := fr.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(ok, err)
	}

	// Normal window: follow pill shows label and offer button opens offer dialog.
	fr.Resize(1440, 900)
	fr.desk.openSeries(id, "")
	fr.see("追更中")
	fr.see("第 4 集待选择")
	fr.rest()
	fr.press("第 4 集待选择")
	fr.see("[甲组] 海风 - 04 [1080p]")
	fr.press("取消")
	fr.rest()

	// Small window (900x600 with 80 rail): follow collapses to icon button (still named "追更中"), offer still shown!
	fr.desk.set(func(v *settings.Settings) { v.SidebarHidden = true })
	fr.Resize(900, 600)
	fr.rest()
	info, ok := fr.AccessNamed("追更中")
	if !ok {
		t.Fatalf("compact follow button missing accessible name; window: %q", fr.Texts())
	}
	if info.Bounds.W > 50 {
		t.Fatalf("small window follow should collapse to 44px icon button, got width %v", info.Bounds.W)
	}
	if !fr.HasText("第 4 集待选择") {
		t.Fatal("follow offer should remain visible in small window")
	}
}

func TestArtworkConsentSettingsAndCancel(t *testing.T) {
	r := newRig(t, "星海")
	r.see("最近添加")
	id := r.desk.shelf.Peek().cards[0].Series.ID

	var fetchCalls atomic.Int32
	var started, canceled atomic.Bool
	r.desk.calls.artworkAvailable = func() bool { return true }
	r.desk.calls.fetchArtwork = func(ctx context.Context, _ domain.SeriesID) (bool, error) {
		fetchCalls.Add(1)
		started.Store(true)
		<-ctx.Done()
		canceled.Store(true)
		return false, ctx.Err()
	}

	// Combined consent strip when ArtworkAvailable is true and neither asked.
	r.desk.open(route{page: pageLibrary})
	r.see("向 Bangumi 发送番名，并从 TMDB 获取横图和剧照")

	// With consent off, opening series page must NOT call FetchArtwork.
	r.desk.openSeries(id, "")
	r.see("播放第 1 集")
	r.rest()
	if fetchCalls.Load() != 0 {
		t.Fatalf("FetchArtwork called %d times with consent off", fetchCalls.Load())
	}

	// Settings page shows TMDB switch (disabled while Metadata is off) and attribution.
	w := ui.NewTester(r.desk.SettingsView, 560, 720)
	defer w.Close()
	w.Scroll(ui.Point{X: 300, Y: 440}, 0, 600)
	w.Advance(time.Second)
	if !w.HasText("TMDB 横图和剧照") {
		t.Fatalf("missing TMDB switch in settings: %q", w.Texts())
	}
	if !w.HasText("This product uses the TMDB API but is not endorsed or certified by TMDB.") {
		t.Fatal("missing TMDB attribution in settings")
	}
	sw, ok := w.AccessByRole(ui.RoleSwitch, "TMDB 横图和剧照")
	if !ok || !sw.Disabled {
		t.Fatalf("TMDB switch should be disabled without Metadata: %+v, ok=%v", sw, ok)
	}

	// Existing Bangumi user (Metadata=true, MetadataAsked=true, Artwork=false, ArtworkAsked=false) sees TMDB-only strip.
	r.desk.set(func(v *settings.Settings) { v.Metadata = true; v.MetadataAsked = true })
	r.desk.open(route{page: pageLibrary})
	r.see("从 TMDB 获取横图、Logo 和剧照")
	r.rest()
	r.press("开启")
	if !r.prefs.Get().Artwork || !r.prefs.Get().ArtworkAsked {
		t.Fatal("TMDB consent not saved")
	}

	m := domain.Metadata{SeriesID: id, Origin: domain.OriginManual, CheckedAt: time.Now(), Subject: domain.Subject{ID: 61, Title: "星海"}}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
	// Leaving the page cancels what it was fetching.
	r.desk.openSeries(id, "")
	r.until("FetchArtwork started", started.Load)
	r.desk.goBack()
	r.until("leaving cancels", canceled.Load)
	r.rest()
	started.Store(false)
	canceled.Store(false)

	// Opening series now calls FetchArtwork, and turning Artwork off cancels it.
	r.desk.openSeries(id, "")
	r.until("FetchArtwork started", started.Load)
	r.desk.set(func(v *settings.Settings) { v.Artwork = false })
	r.until("FetchArtwork canceled", canceled.Load)
	// Agreeing again on the open page fetches again.
	started.Store(false)
	r.desk.set(func(v *settings.Settings) { v.Artwork = true })
	r.until("FetchArtwork restarted", started.Load)
	// Stills need the episode list, which may arrive while the page is open.
	started.Store(false)
	m.More = []domain.SeasonSubject{{Season: 2, Subject: domain.Subject{ID: 62, Title: "星海 2"}, CheckedAt: time.Now()}}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
	r.desk.reload()
	r.until("FetchArtwork after a list", started.Load)
}

func TestDetailEmptyAndNoMetadataStates(t *testing.T) {
	r := newRig(t, "无资料番")
	r.see("最近添加")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	r.desk.calls.seasons = func([]domain.EpisodeView, domain.Metadata) []app.Season { return nil }
	r.desk.openSeries(id, "")
	r.see("无资料番")
	r.see("本地")
	r.rest()
	r.Image()
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("untracked reads: %q", missed)
	}
}

func TestAccentPrefersBackdropOverCover(t *testing.T) {
	r := newRig(t, "取色测试")
	r.see("最近添加")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	// Green backdrop -> green accent hue (~120 deg) when AccentFromCover is enabled.
	greenBP := writeSolidPNG(t, r.dir, "green_bp.png", 160, 90, color.NRGBA{R: 30, G: 210, B: 60, A: 255})
	// Home can still be reading artwork when its titles first appear.
	r.desk.requests.Wait()
	r.desk.calls.artwork = func(context.Context, domain.SeriesID) (domain.Artwork, error) {
		return domain.Artwork{Backdrop: greenBP}, nil
	}
	r.desk.set(func(v *settings.Settings) { v.AccentFromCover = true })
	r.desk.openSeries(id, "")
	r.until("accent switched to green backdrop hue", func() bool {
		h, _, _ := toHSL(r.desk.shades.Peek().light)
		return h >= 90 && h <= 160
	})
}

func TestSettingsHidesTMDBWhenUnavailable(t *testing.T) {
	r := newRig(t, "无图源")
	r.see("最近添加")
	w := ui.NewTester(r.desk.SettingsView, 560, 720)
	defer w.Close()
	w.Scroll(ui.Point{X: 300, Y: 440}, 0, 600)
	w.Advance(time.Second)
	if slices.Contains(w.Texts(), "TMDB 横图和剧照") || strings.Contains(strings.Join(w.Texts(), " "), "TMDB API") {
		t.Fatal("TMDB setting must be hidden when ArtworkAvailable is false")
	}
}

func TestKnownEpisodes(t *testing.T) {
	season := func(number, listed, rows int) app.Season {
		sn := app.Season{Number: number, Episodes: make([]app.SeasonEpisode, rows)}
		if listed > 0 {
			sn.Subjects = []domain.Subject{{ID: number, Episodes: listed}}
		}
		return sn
	}
	for name, c := range map[string]struct {
		seasons []app.Season
		n       int
		whole   bool
	}{
		"nothing listed":      {[]app.Season{season(1, 0, 4)}, 4, false},
		"more than files":     {[]app.Season{season(1, 12, 6)}, 12, true},
		"extras do not count": {[]app.Season{season(1, 12, 12), season(0, 0, 3)}, 12, true},
		"one season unknown":  {[]app.Season{season(1, 12, 12), season(2, 0, 3)}, 15, false},
		"first unknown":       {[]app.Season{season(1, 0, 3), season(2, 12, 12)}, 15, false},
	} {
		if n, whole := knownEpisodes(&detail{seasons: c.seasons}); n != c.n || whole != c.whole {
			t.Errorf("%s: %d %v", name, n, whole)
		}
	}
}
