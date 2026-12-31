package desktop

import (
	"context"
	"errors"
	"fmt"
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
	"utsuri/internal/watch"
)

// historyDB is the store of a rig, with plays that no player had to make.
type historyDB struct {
	app.Catalog
	refuse atomic.Bool
}

func (h *historyDB) DeleteHistory(ctx context.Context, ids []domain.HistoryID) ([]domain.WatchHistory, error) {
	if h.refuse.Load() {
		return nil, errors.New("refused")
	}
	return h.Catalog.DeleteHistory(ctx, ids)
}

func (h *historyDB) Plays(ctx context.Context, since, before time.Time, limit int) ([]domain.Play, error) {
	if h.refuse.Load() {
		return nil, errors.New("refused")
	}
	return h.Catalog.Plays(ctx, since, before, limit)
}

type historyRig struct {
	*rig
	db    *historyDB
	eps   []domain.EpisodeView
	media string
	root  domain.RootID
}

func newHistoryRig(t *testing.T) *historyRig {
	t.Helper()
	files := map[string]string{"loose_clip.mkv": "a clip"}
	for _, name := range []string{"海雾与口琴", "铁皮花园"} {
		for i := range 8 {
			files[fmt.Sprintf("%s/[组] %s - %02d [1080p].mkv", name, name, i+1)] = fmt.Sprint(name, i)
		}
	}
	h := &historyRig{}
	h.rig, h.root, h.media = customRig(t, files, func(c app.Catalog) app.Catalog {
		h.db = &historyDB{Catalog: c}
		return h.db
	})
	h.see("新添加")
	h.desk.requests.Wait()
	for _, name := range []string{"海雾与口琴", "铁皮花园"} {
		eps, err := h.app.Episodes(t.Context(), seriesByTitle(t, h.app, name).Series.ID)
		if err != nil || len(eps) != 8 {
			t.Fatal(eps, err)
		}
		h.eps = append(h.eps, eps...)
	}
	return h
}

// noon of a day some days ago, when nothing is far from its day.
func noon(ago int) time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day()-ago, 12, 0, 0, 0, time.Local)
}

// watched adds a play of an episode, 0 to 7 of one series and 8 to 15 of the other.
func (h *historyRig) watched(ep int, at time.Time, stopped time.Duration) domain.HistoryID {
	h.Helper()
	e := h.eps[ep]
	return h.played(e.Assets[0].Asset.ID, &e.Episode.ID, at, stopped)
}

func (h *historyRig) played(a domain.AssetID, e *domain.EpisodeID, at time.Time, stopped time.Duration) domain.HistoryID {
	h.Helper()
	end := at.Add(stopped)
	id, err := h.db.Catalog.(watch.Store).StartHistory(h.Context(), domain.WatchHistory{AssetID: a, EpisodeID: e, StartedAt: at, EndedAt: &end, EndPos: stopped, Played: stopped, Reason: domain.EndStopped})
	if err != nil {
		h.Fatal(err)
	}
	return id
}

func (h *historyRig) rows() []domain.WatchHistory {
	h.Helper()
	list, err := h.app.History(h.Context(), 0, 0)
	if err != nil {
		h.Fatal(err)
	}
	var out []domain.WatchHistory
	for _, v := range list {
		out = append(out, v.History)
	}
	return out
}

func (h *historyRig) count(name string) (n int) {
	for _, v := range h.AccessAll() {
		if strings.HasPrefix(v.Name, name) {
			n++
		}
	}
	return n
}

func (h *historyRig) open() {
	h.Helper()
	h.press("观看历史")
	h.until("the history", func() bool { return h.desk.history.list.Peek() != nil })
	h.rest()
}

func (h *historyRig) removeFirst() {
	h.Helper()
	h.MoveTo(h.middle("删除记录"))
	h.Advance(hoverTime)
	h.press("删除记录")
}

func TestHistoryPlaysFromItsCards(t *testing.T) {
	h := newHistoryRig(t)
	clip := filepath.Join(h.media, "loose_clip.mkv")
	saveProgress(t, h.rig, app.PlayRequest{EpisodeID: h.eps[0].Episode.ID}, 45*time.Second)
	saveProgress(t, h.rig, app.PlayRequest{Path: clip}, 90*time.Second)
	h.open()
	for _, text := range []string{"今天", "海雾与口琴", "第 1 集", "看到 0:45", "loose_clip.mkv", "待确认", "看到 1:30"} {
		h.see(text)
	}
	for _, v := range [][2]string{{"播放 海雾与口琴 第 1 集", "海雾与口琴"}, {"播放 loose_clip.mkv 待确认", "loose_clip"}} {
		h.press(v[0])
		m := nextMock(h.rig)
		h.until("playing "+v[1], func() bool {
			opens := m.State().Opens
			return len(opens) == 1 && strings.Contains(opens[0].Path, v[1])
		})
		h.rest()
		h.press("返回")
		h.until("closing "+v[1], func() bool { return m.State().Closed && h.desk.player.Peek() == nil })
		h.rest()
	}
	// The second play of the day went into the card of the first.
	if n := h.count("播放 "); n != 2 {
		t.Errorf("%d cards", n)
	}
	h.press("海雾与口琴")
	h.see("第 3 集")
	if missed := h.Untracked(); len(missed) > 0 {
		t.Errorf("signals read once and never again: %q", missed)
	}
}

func TestHistoryDeletesACardAndBringsItBack(t *testing.T) {
	h := newHistoryRig(t)
	saveProgress(t, h.rig, app.PlayRequest{EpisodeID: h.eps[0].Episode.ID}, 45*time.Second)
	if err := h.app.SetWatched(t.Context(), h.eps[1].Episode.ID, true); err != nil {
		t.Fatal(err)
	}
	h.watched(1, noon(1), 23*time.Minute)
	h.watched(1, noon(1).Add(time.Hour), 5*time.Minute)
	h.watched(2, noon(1).Add(2*time.Hour), 23*time.Minute)
	state := func() string {
		eps, err := h.app.Episodes(t.Context(), h.eps[0].Episode.SeriesID)
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, e := range eps[:3] {
			out += fmt.Sprintf("%+v", e.Watch.Watched)
			if p := e.Assets[0].Progress; p != nil {
				out += fmt.Sprintf("%+v", *p)
			}
		}
		return out
	}
	before, watched := h.rows(), state()
	h.open()
	h.see("重看")
	if n := h.count("播放 "); n != 3 {
		t.Fatalf("%d cards for four plays, two of them of one episode on one day", n)
	}
	// The cards of yesterday are the last ones.
	trash := func() ui.Point {
		play, ok := h.AccessNamed("播放 海雾与口琴 第 2 集")
		if !ok {
			t.Fatal("no card")
		}
		return ui.Point{X: play.Bounds.X + play.Bounds.W - 20, Y: play.Bounds.Y + 20}
	}
	h.MoveTo(trash())
	h.Advance(hoverTime)
	h.ClickAt(trash())
	h.until("two plays gone", func() bool { return len(h.rows()) == 2 })
	h.see("已删除观看记录")
	h.rest()
	if h.count("播放 海雾与口琴 第 2 集") != 0 || h.HasText("重看") {
		t.Error("the card stays")
	}
	if state() != watched {
		t.Error("deleting changed what is watched")
	}
	h.press("撤销")
	h.until("the plays again", func() bool { return len(h.rows()) == 4 })
	h.until("the card again", func() bool { return h.count("播放 海雾与口琴 第 2 集") == 1 })
	if after := h.rows(); fmt.Sprint(after) != fmt.Sprint(before) {
		// Pointers print as addresses, so compare what they point to.
		for i := range after {
			a, b := after[i], before[i]
			if a.ID != b.ID || !a.StartedAt.Equal(b.StartedAt) || !a.EndedAt.Equal(*b.EndedAt) || *a.EpisodeID != *b.EpisodeID || a.EndPos != b.EndPos || a.Played != b.Played || a.Reason != b.Reason {
				t.Errorf("row %+v, was %+v", a, b)
			}
		}
	}
	if state() != watched {
		t.Error("undoing changed what is watched")
	}
}

func TestHistoryKeepsWhatItCannotDelete(t *testing.T) {
	h := newHistoryRig(t)
	h.watched(0, noon(0), time.Minute)
	h.open()
	h.db.refuse.Store(true)
	h.removeFirst()
	h.see("出错了，请重试")
	h.db.refuse.Store(false)
	h.desk.c.Post(h.desk.readHistory)
	h.until("the card again", func() bool { return h.count("播放 海雾与口琴") == 1 })
	if h.HasText("撤销") || len(h.rows()) != 1 {
		t.Error("there is nothing to undo")
	}
}

// The cards after a deleted one move up, they do not jump.
func TestHistoryClosesTheGap(t *testing.T) {
	h := newHistoryRig(t)
	h.watched(0, noon(0), time.Minute)
	h.watched(1, noon(0).Add(time.Minute), time.Minute)
	h.open()
	at := func() float32 { v, _ := h.AccessNamed("播放 海雾与口琴 第 2 集"); return v.Bounds.X }
	from := at()
	h.removeFirst()
	h.Advance(32 * time.Millisecond)
	if x := at(); x >= from || x <= from-wideDiary.card-wideDiary.gap {
		t.Errorf("at %v on the way from %v", x, from)
	}
	h.rest()
	if x := at(); x != from-wideDiary.card-wideDiary.gap {
		t.Errorf("came to %v from %v", x, from)
	}
}

func TestHistoryFindsStillsOfWhatShows(t *testing.T) {
	h := newHistoryRig(t)
	h.watched(0, noon(0), time.Minute)
	for i := 1; i < 30; i++ {
		h.watched(1, noon(i), time.Minute)
	}
	h.watched(8, noon(30), time.Minute)
	first, last := h.eps[0].Episode.SeriesID, h.eps[8].Episode.SeriesID
	asked := make(chan domain.SeriesID, 100)
	h.desk.calls.artwork = func(_ context.Context, id domain.SeriesID) (domain.Artwork, error) {
		asked <- id
		return domain.Artwork{}, nil
	}
	h.open()
	h.desk.requests.Wait()
	for len(asked) > 0 {
		if id := <-asked; id != first {
			t.Errorf("asked for series %d, far below", id)
		}
	}
	h.desk.scroll("history").ScrollTo(0, 1e6)
	h.until("the stills at the end", func() bool {
		for len(asked) > 0 {
			if <-asked == last {
				return true
			}
		}
		return false
	})
}

func (h *historyRig) confirmClear() {
	h.Helper()
	h.press("更多")
	h.see("清空观看历史…")
	h.press("清空观看历史…")
	h.see("清空观看历史？")
	h.rest()
	h.press("清空")
}

// What was deleted before must not come back into an empty history.
func TestHistoryClearsForGood(t *testing.T) {
	h := newHistoryRig(t)
	h.watched(0, noon(0), time.Minute)
	h.watched(8, noon(1), time.Minute)
	h.open()
	h.removeFirst()
	h.see("撤销")
	h.rest()
	h.confirmClear()
	h.see("没有观看记录")
	h.rest()
	if h.HasText("撤销") || h.HasText("海雾与口琴") || len(h.rows()) != 0 {
		t.Errorf("left over: %q, %d rows", h.Texts(), len(h.rows()))
	}
	if _, ok := h.AccessNamed("更多"); ok {
		t.Error("there is nothing to clear")
	}
}

func TestHistoryClearDiscardsPendingUndo(t *testing.T) {
	h := newHistoryRig(t)
	h.watched(0, noon(0), time.Minute)
	h.watched(0, noon(0).Add(time.Hour), 2*time.Minute)
	h.watched(0, noon(1), 3*time.Minute)
	h.open()

	// Hold the queue first before the delete, then between the delete and clear.
	hold := func() chan struct{} {
		release := make(chan struct{})
		h.desk.historyJob(func(ctx context.Context) func() {
			select {
			case <-ctx.Done():
			case <-release:
			}
			return nil
		})
		return release
	}
	deleteReady := hold()
	h.removeFirst()
	removed := h.desk.history.last
	clearReady := hold()
	h.rest()
	h.confirmClear()

	close(deleteReady)
	<-removed
	h.rest()
	offered := h.HasText("撤销")
	if offered {
		h.press("撤销")
	}
	// The remaining card is still on screen, but its delete will find no rows.
	h.removeFirst()
	close(clearReady)
	h.desk.requests.Wait()
	h.rest()
	if got := h.rows(); offered || h.HasText("撤销") || len(got) != 0 || !h.HasText("没有观看记录") {
		t.Fatalf("late undo offered: %t, %d rows after clearing, page %q", offered, len(got), h.Texts())
	}
}

func TestHistorySaysWhenItCannotRead(t *testing.T) {
	h := newHistoryRig(t)
	h.watched(0, noon(0), time.Minute)
	h.db.refuse.Store(true)
	h.press("观看历史")
	h.see("无法读取观看历史")
	h.db.refuse.Store(false)
	h.press("重试")
	h.see("海雾与口琴")
	// Once there is something to show it stays.
	h.db.refuse.Store(true)
	h.desk.c.Post(h.desk.readHistory)
	h.see("无法读取观看历史")
	h.rest()
	if h.count("播放 海雾与口琴") != 1 {
		t.Error("the page is gone")
	}
}

func TestHistorySaysWhyAFileDoesNotPlay(t *testing.T) {
	h := newHistoryRig(t)
	h.watched(0, noon(0), time.Minute)
	h.watched(8, noon(0), time.Minute)
	if err := os.RemoveAll(filepath.Join(h.media, "海雾与口琴")); err != nil {
		t.Fatal(err)
	}
	if _, err := h.app.Scan(t.Context(), h.root, nil); err != nil {
		t.Fatal(err)
	}
	h.open()
	h.see("文件缺失")
	if h.count("播放 海雾与口琴") != 0 || h.count("播放 铁皮花园") != 1 || h.count("删除记录") != 2 {
		t.Error("only what is there plays, and both can be deleted")
	}
	if err := os.Rename(h.media, h.media+"-away"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.app.Scan(t.Context(), h.root, nil); err != nil && domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal(err)
	}
	h.desk.c.Post(h.desk.reload)
	h.see("硬盘未连接")
	h.until("nothing to play", func() bool { return h.count("播放 ") == 0 })
}

func TestHistoryReadsOnWhileScrolling(t *testing.T) {
	h := newHistoryRig(t)
	const days = 2*historyPart + 40
	for i := range days {
		h.watched(i%16, noon(i), 23*time.Minute)
	}
	h.open()
	have := func() int { return len(h.desk.history.list.Peek().plays) }
	if have() != historyPart {
		t.Fatalf("read %d plays at first", have())
	}
	// Meanwhile one is deleted and one added.
	h.removeFirst()
	h.until("one gone", func() bool { return have() == historyPart-1 })
	h.watched(3, noon(0).Add(time.Minute), time.Minute)
	page := ui.Point{X: 700, Y: 500}
	h.until("the rest", func() bool {
		h.Scroll(page, 0, 4000)
		return !h.desk.history.list.Peek().more
	})
	seen := map[domain.HistoryID]bool{}
	for _, p := range h.desk.history.list.Peek().plays {
		seen[p.History.ID] = true
	}
	// Reading on does not look for what is new: a reload does.
	if len(seen) != have() || have() != days-1 {
		t.Fatalf("%d plays, %d different, of %d", have(), len(seen), days-1)
	}
	// Only what is near has elements.
	if n := h.count("播放 "); n == 0 || n > 60 {
		t.Errorf("%d cards have elements", n)
	}
}

func TestHistoryStripLeadsToADay(t *testing.T) {
	h := newHistoryRig(t)
	for i := range 40 {
		h.watched(i%16, noon(i), 23*time.Minute)
	}
	h.open()
	mark := func(ago int) string {
		at := noon(ago)
		return fmt.Sprintf("%d 月 %d 日，1 集", at.Month(), at.Day())
	}
	y := h.desk.scroll("history").Y
	h.press(mark(3))
	h.rest()
	near := y()
	card, ok := h.AccessNamed(fmt.Sprintf("%d 月 %d 日", noon(3).Month(), noon(3).Day()))
	if near == 0 || !ok || card.Bounds.Y < pageTop-1 || card.Bounds.Y > pageTop+60 {
		t.Errorf("went to %v, the day is at %+v", near, card.Bounds)
	}
	h.press(mark(30))
	h.rest()
	if y() <= near || !h.HasText(strings.Split(fmt.Sprint(noon(30).Day()), " ")[0]) {
		t.Errorf("went to %v", y())
	}
	h.press(mark(0))
	h.rest()
	if y() > 5 {
		t.Errorf("the first day is at %v", y())
	}
}

func TestHistoryOfThreeDaysHasNoStrip(t *testing.T) {
	h := newHistoryRig(t)
	for i := range 3 {
		h.watched(i, noon(i), time.Minute)
	}
	h.open()
	if _, ok := h.AccessNamed("按日期跳转"); ok {
		t.Error("a strip for three days")
	}
	h.watched(3, noon(3), time.Minute)
	h.desk.c.Post(h.desk.readHistory)
	h.until("a strip for four", func() bool { _, ok := h.AccessNamed("按日期跳转"); return ok })
}

func TestDiarySortsPlays(t *testing.T) {
	now := time.Date(2026, 2, 1, 22, 0, 0, 0, time.Local)
	show := func(id domain.SeriesID) *domain.Series {
		return &domain.Series{ID: id, Title: fmt.Sprint("series ", id)}
	}
	play := func(n int, series domain.SeriesID, ep float64, at time.Time) domain.Play {
		p := domain.Play{Length: 24 * time.Minute}
		p.History = domain.WatchHistory{ID: domain.HistoryID(n), AssetID: domain.AssetID(n), StartedAt: at, EndPos: 6 * time.Minute}
		if series != 0 {
			p.Series, p.Episode = show(series), &domain.Episode{ID: domain.EpisodeID(100*int(series) + int(ep)), Number: &ep}
		}
		return p
	}
	at := func(y, m, d, h int) time.Time { return time.Date(y, time.Month(m), d, h, 0, 0, 0, time.Local) }
	list := diaryDays([]domain.Play{
		play(9, 1, 1, at(2026, 2, 1, 21)),
		play(8, 0, 0, at(2026, 2, 1, 20)),
		play(7, 1, 2, at(2026, 2, 1, 19)),
		play(6, 2, 1, at(2026, 2, 1, 18)),
		play(5, 1, 1, at(2026, 2, 1, 17)),
		play(4, 1, 5, at(2026, 1, 31, 23)),
		play(3, 1, 4, at(2025, 12, 31, 23)),
	}, now)
	if len(list) != 3 || list[0].name != "今天" || !list[0].today || list[1].name != "昨天" || list[2].name != "周三" {
		t.Fatalf("days %+v", list)
	}
	var order []string
	for _, c := range list[0].cards {
		order = append(order, c.title+c.number+c.at)
	}
	// The first one was watched again later, and stays first.
	if got := fmt.Sprint(order); got != "[series 1121:00 series 2118:00 series 1219:00 20:00]" {
		t.Errorf("cards %s", got)
	}
	if ids := list[0].ids[list[0].cards[0].key]; !slices.Equal(ids, []domain.HistoryID{5, 9}) {
		t.Errorf("behind the first card: %v", ids)
	}
	if v := list[0].cards[0]; v.part != 0.25 || v.stopped != 6*time.Minute {
		t.Errorf("stopped at %v, %v", v.stopped, v.part)
	}
	p := diaryPlanOf(list, wideDiary, 1000, now)
	if len(p.months) != 3 || p.months[0].text != "2 月" || p.months[2].text != "2025 年 12 月" {
		t.Errorf("months %+v", p.months)
	}
	if len(p.days[0].titles) != 4 { // the same series twice, with another between
		t.Errorf("titles %+v", p.days[0].titles)
	}
	if p.dayAt(0) != 20260201 || p.dayAt(p.days[2].y) != 20251231 {
		t.Error("days by place")
	}
}

// Eight episodes of one series in a row break into rows under one title, and
// nothing runs out of the page or over anything else.
func TestDiaryKeepsItsCardsApart(t *testing.T) {
	now := time.Now()
	var plays []domain.Play
	for i, series := range []domain.SeriesID{1, 1, 1, 1, 1, 1, 1, 1, 2, 3, 3, 1, 2} {
		n := float64(i)
		plays = append(plays, domain.Play{HistoryItem: domain.HistoryItem{
			History: domain.WatchHistory{ID: domain.HistoryID(i + 1), AssetID: 1, StartedAt: noon(0).Add(-time.Duration(i) * time.Minute)},
			Series:  &domain.Series{ID: series}, Episode: &domain.Episode{ID: domain.EpisodeID(i + 1), Number: &n},
		}})
	}
	for _, g := range []diarySizes{wideDiary, smallDiary} {
		for _, width := range []float32{500, 726, 1110, 2200} {
			p := diaryPlanOf(diaryDays(plays, now), g, width, now)
			d := p.days[0]
			for i, a := range d.cards {
				if a.x < 0 || a.x+g.card > width-g.label+0.5 || a.y+g.cardHeight() > d.h+0.5 {
					t.Errorf("width %v: card %d at %v, %v leaves a day %v high", width, i, a.x, a.y, d.h)
				}
				for _, b := range d.cards[:i] {
					if a.x < b.x+g.card && b.x < a.x+g.card && a.y < b.y+g.cardHeight() && b.y < a.y+g.cardHeight() {
						t.Errorf("width %v: cards overlap at %v, %v", width, a.x, a.y)
					}
				}
			}
		}
	}
}

func TestHistoryDeleteRequiresVisibleButton(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		t.Run(fmt.Sprintf("reduced=%t", reduced), func(t *testing.T) {
			h := newHistoryRig(t)
			h.SetPreferences(ui.Preferences{ReduceMotion: reduced})
			h.watched(0, noon(0), time.Minute)
			h.open()
			h.MoveTo(ui.Point{X: 2, Y: 2})
			h.rest()
			h.ClickAt(h.middle("删除记录"))
			h.rest()
			if h.desk.player.Peek() == nil || h.HasText("已删除观看记录") || len(h.rows()) == 0 {
				t.Fatal("an invisible delete action took a click on the episode")
			}

		})
	}
}

func TestHistoryDeleteIsKeyboardAccessible(t *testing.T) {
	h := newHistoryRig(t)
	h.watched(0, noon(0), time.Minute)
	h.open()
	if err := h.Focus("播放 海雾与口琴 第 1 集"); err != nil {
		t.Fatal(err)
	}
	h.Key(0, ui.KeyTab)
	h.rest()
	if !h.Focused("删除记录") {
		t.Fatal("Tab did not reach Delete")
	}
	h.Key(0, ui.KeyEnter)
	h.see("已删除观看记录")
	h.until("record removed", func() bool { return len(h.rows()) == 0 })
}

func TestHistoryRevealsScrolledAwayAction(t *testing.T) {
	for _, action := range []string{"删除记录", "播放 海雾与口琴 第 1 集", "海雾与口琴"} {
		t.Run(action, func(t *testing.T) {
			h := newHistoryRig(t)
			h.Resize(900, 600)
			for i := range 6 {
				h.watched(i, noon(i), time.Minute)
			}
			h.open()
			if err := h.Focus(action); err != nil {
				t.Fatal(err)
			}
			h.rest()
			s := h.desk.scroll("history")
			for _, y := range []float32{260, 700} {
				s.ScrollTo(0, y)
				h.rest()
				a, ok := h.AccessNamed(action)
				if !ok || !a.Focused || !a.Offscreen {
					t.Fatalf("expected retained focus at scroll %g: %+v", y, a)
				}
				h.Key(0, ui.KeyEnter)
				drainDownloads(h.rig)
				a, ok = h.AccessNamed(action)
				if !ok || !a.Focused || a.Bounds.Y < pageTop-1 || a.Bounds.H+1 < a.UnclippedBounds.H || len(h.rows()) != 6 || h.desk.at.Peek().page != pageHistory || h.desk.player.Peek() != nil {
					t.Fatalf("first press should only reveal the focused action: y=%v, rows=%d, focus=%+v", s.Y(), len(h.rows()), a)
				}
			}
			h.Key(0, ui.KeySpace)
			switch action {
			case "删除记录":
				h.see("已删除观看记录")
				h.until("only the focused item deleted", func() bool { return len(h.rows()) == 5 })
			case "海雾与口琴":
				h.until("series opened", func() bool { return h.desk.at.Peek().page == pageSeries })
			default:
				h.until("playback started", func() bool { return h.desk.player.Peek() != nil })
			}
		})
	}
}

func TestHistoryReleasesOffscreenDayAfterFocusLeaves(t *testing.T) {
	h := newHistoryRig(t)
	h.Resize(900, 600)
	for i := range 6 {
		h.watched(i, noon(i), time.Minute)
	}
	h.open()
	const play = "播放 海雾与口琴 第 1 集"
	if err := h.Focus(play); err != nil {
		t.Fatal(err)
	}
	h.rest()
	s := h.desk.scroll("history")
	s.ScrollTo(0, 700)
	h.rest()
	if a, ok := h.AccessNamed(play); !ok || !a.Focused || !a.Offscreen {
		t.Fatal("scrolled-away play control lost focus")
	}
	y := s.Y()
	if err := h.Focus("切换侧栏"); err != nil {
		t.Fatal(err)
	}
	h.rest()
	if h.shows(play) || !h.Focused("切换侧栏") || s.Y() != y {
		t.Fatal("offscreen day should be released without scrolling")
	}
}
