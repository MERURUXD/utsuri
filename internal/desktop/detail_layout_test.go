package desktop

import (
	"context"
	"image/color"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

func TestDetailCompactResume(t *testing.T) {
	r := newFollowRig(t, followRigOpts{names: []string{"纸船"}}).rig
	id := r.desk.shelf.Peek().cards[0].Series.ID
	saveProgress(t, r, app.PlayRequest{SeriesID: id}, 8*time.Minute)
	const title = "在夏日尽头的海边小镇，和你一起等最后一班回家的渡轮"
	sub := domain.Subject{ID: 121, Kind: domain.SeriesTV, Title: title, Original: "The Last Ferry Home", Summary: strings.Repeat("小镇又下起了雨。", 24)}
	m := domain.Metadata{SeriesID: id, Subject: sub, Origin: domain.OriginManual}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
	r.desk.openSeries(id, "")
	r.see("继续第 1 集")
	r.see("展开")
	drainDownloads(r)
	r.Resize(900, 600)
	r.rest()
	h, ok := r.AccessByRole(ui.RoleHeading, title)
	if !ok || h.Bounds.H <= 44 {
		t.Errorf("long heading should wrap and keep its full name: %+v", h)
	}
	poster := r.desk.heroMetricsPeek().coverLeft
	for _, name := range []string{title, "继续第 1 集", "追更", "喜欢", "下载", "更多"} {
		box := r.at(name)
		if box.W == 0 || box.H == 0 || box.X+box.W > poster || box.Y+box.H > 600 {
			t.Errorf("%q at %+v should remain visible to the left of the poster at %v", name, box, poster)
		}
	}
	if !r.HasText("还剩 16 分钟") {
		t.Error("narrowing the page hid the time left to watch")
	}
}

func TestDetailStableSeasonTabs(t *testing.T) {
	r := newRig(t, "纸船")
	r.see("最近添加")
	r.desk.calls.seasons = func([]domain.EpisodeView, domain.Metadata) []app.Season {
		return []app.Season{{Number: 1}, {Number: 2}, {Number: 0}}
	}
	r.desk.openSeries(r.desk.shelf.Peek().cards[0].Series.ID, "")
	r.see("特别篇")
	r.rest()
	first, second := r.at("第一季"), r.at("第二季")
	r.press("第二季")
	r.rest()
	if !r.Checked("第二季") || r.at("第一季") != first || r.at("第二季") != second {
		t.Errorf("tabs moved on selection: %v %v -> %v %v", first, second, r.at("第一季"), r.at("第二季"))
	}
}

func TestDetailNightImageBehindExpandedSummary(t *testing.T) {
	r := newRig(t, "夜航")
	r.see("最近添加")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	file := writeSolidPNG(t, r.dir, "night.png", 320, 180, color.NRGBA{R: 8, G: 12, B: 40, A: 255})
	r.desk.requests.Wait()
	r.desk.calls.artwork = func(context.Context, domain.SeriesID) (domain.Artwork, error) {
		return domain.Artwork{Backdrop: file}, nil
	}
	sub := domain.Subject{ID: 122, Title: "夜航", Summary: strings.Repeat("远处灯塔的光扫过海面。", 48)}
	m := domain.Metadata{SeriesID: id, Subject: sub, Origin: domain.OriginManual}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
	r.SetDark(false)
	r.Resize(900, 1200)
	r.desk.openSeries(id, "")
	r.see("展开")
	r.until("dark hero", func() bool { return r.desk.darkHero.Peek() == id })
	drainDownloads(r)
	r.press("展开")
	r.rest()
	play := r.at("播放第 1 集")
	if play.Y < r.desk.heroMetricsPeek().heroH || play.Y+play.H > 1200 {
		t.Fatalf("expected the button below the picture: %+v", play)
	}
	// The button and the text keep their dark theme after expanding.
	pixel := r.Image().RGBAAt(int(play.X)-8, int(play.Y))
	if luminance(s.RGB(pixel.R, pixel.G, pixel.B)) > 0.25 {
		t.Fatalf("light text now lies on light ground: %+v", pixel)
	}
	r.press("收起")
	r.rest()
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("untracked reads: %q", missed)
	}
}

func TestDetailActiveSeasonRemainsVisible(t *testing.T) {
	r := newRig(t, "旅途")
	r.see("最近添加")
	r.desk.calls.seasons = func(eps []domain.EpisodeView, _ domain.Metadata) []app.Season {
		seasons := make([]app.Season, 16)
		for i := range seasons {
			seasons[i].Number = i + 1
		}
		seasons[14].Episodes = []app.SeasonEpisode{{Local: &eps[0], Aired: true}}
		return seasons
	}
	r.desk.openSeries(r.desk.shelf.Peek().cards[0].Series.ID, "")
	r.see("第 15 季")
	drainDownloads(r)
	r.Resize(900, 600)
	r.rest()
	tab, ok := r.AccessByRole(ui.RoleTab, "第 15 季")
	if !ok || !tab.Selected || tab.Offscreen || tab.Bounds.W < tab.UnclippedBounds.W-1 {
		t.Fatalf("active season missing or clipped: %+v", tab)
	}
	if err := r.Focus(tab.Name); err != nil {
		t.Fatal(err)
	}
	r.Key(0, ui.KeyRight)
	r.Key(0, ui.KeySpace)
	r.rest()
	next, ok := r.AccessByRole(ui.RoleTab, "第 16 季")
	if !ok || !next.Selected || next.Offscreen || next.Bounds.W < next.UnclippedBounds.W-1 {
		t.Fatalf("keyboard selection missing or clipped: %+v", next)
	}
}

func TestDetailBrightBackdropContrast(t *testing.T) {
	r := newRig(t, "纸船")
	r.see("最近添加")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	file := writeSolidPNG(t, r.dir, "snow.png", 320, 180, color.NRGBA{255, 255, 255, 255})
	r.desk.requests.Wait()
	r.desk.calls.artwork = func(context.Context, domain.SeriesID) (domain.Artwork, error) {
		return domain.Artwork{Backdrop: file}, nil
	}
	sub := domain.Subject{ID: 123, Title: "纸船", Original: "Paper Boats on the Frozen Lake Under a Snowy Sky", Score: 8.1, Episodes: 24, Summary: strings.Repeat("纸船飘过了冬天的湖面。", 20)}
	m := domain.Metadata{SeriesID: id, Subject: sub, Origin: domain.OriginManual}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
	r.Resize(900, 600)
	r.SetDark(true)
	r.desk.openSeries(id, "")
	r.see("展开")
	drainDownloads(r)
	r.rest()
	// Sample just above the last characters of the original title, where
	// the image is brightest under secondary text.
	title := r.at(sub.Original)
	pixel := r.Image().RGBAAt(int(title.X+title.W)-2, int(title.Y)-1)
	_, fg, _ := soft.Pair()
	ratio := contrast(fg, s.RGB(pixel.R, pixel.G, pixel.B))
	t.Logf("original title contrast %.2f:1", ratio)
	if ratio < readable {
		t.Errorf("text over bright artwork has %.2f:1 contrast at %+v", ratio, title)
	}
}

func TestDetailSeasonRatingLayout(t *testing.T) {
	r := newRig(t, "海风")
	r.see("最近添加")
	const name = "第一季 从海边小镇启程到最后一班渡轮离港的那个夏天"
	r.desk.calls.seasons = func(eps []domain.EpisodeView, _ domain.Metadata) []app.Season {
		eps[0].Season = &domain.Season{Title: name}
		return []app.Season{
			{Number: 1, Episodes: []app.SeasonEpisode{{Local: &eps[0], Aired: true}}, Subjects: []domain.Subject{{ID: 101, Score: 8.1, Votes: 12345, Rank: 678}}},
			{Number: 2, Subjects: []domain.Subject{{ID: 102, Score: 7.6, Votes: 3456}}},
		}
	}
	r.desk.calls.rating = func(_ context.Context, id int) (domain.Rating, error) {
		return domain.Rating{Subject: id, Score: 8}, nil
	}
	r.Resize(900, 1000)
	r.desk.openSeries(r.desk.shelf.Peek().cards[0].Series.ID, "")
	r.see("我的评分 8，力荐")
	drainDownloads(r)
	r.rest()
	heading := r.at(name + "评分")
	preview := r.at("我的评分 8，力荐")
	if heading.X+heading.W > preview.X || !r.HasExactText("8.1") {
		t.Fatalf("season heading %+v crowding rating %+v or missing score", heading, preview)
	}
	if err := r.Hover("打 7 分，推荐"); err != nil {
		t.Fatal(err)
	}
	r.see("7 分，推荐")
	if moved := r.at(name + "评分"); moved != heading {
		t.Errorf("score preview moved the heading: %+v -> %+v", heading, moved)
	}
	r.press("第二季")
	r.see("第二季评分")
	r.rest()
	if !r.HasExactText("7.6") || !r.HasText("3456 人") || r.HasExactText("8.1") {
		t.Errorf("expected the second season's score and votes, got %q", r.Texts())
	}
}
