package desktop

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

func TestDetailRatingRebuildDuringPull(t *testing.T) {
	r, _ := signedInLibrary(t, "纸船")
	d := r.desk
	d.calls.seasons = func([]domain.EpisodeView, domain.Metadata) []app.Season {
		return []app.Season{{Number: 1, Subjects: []domain.Subject{{ID: 43}}}}
	}
	// The first view commits the remote score after its replacement has
	// read the old value. Only that first pull reports a change.
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	var first sync.Once
	var started atomic.Bool
	d.calls.pullRating = func(ctx context.Context, subject int) (bool, error) {
		var changed bool
		var err error
		first.Do(func() {
			started.Store(true)
			select {
			case <-ctx.Done():
				err = ctx.Err()
			case <-gate:
				err = r.app.EditSync(ctx, 42, []int{subject}, 0, func(rec *domain.SyncRecord) {
					rec.Score = domain.SyncValue{Value: 9, Base: 9, Known: true}
				})
				changed = err == nil
			}
		})
		return changed, err
	}
	id := d.shelf.Peek().cards[0].Series.ID
	d.openSeries(id, "")
	r.until("first pull", started.Load)
	before := d.details[id]
	d.reload()
	r.until("rebuilt rating before commit", func() bool {
		return d.details[id] != before && r.HasExactText("还没打分")
	})
	release()
	drainDownloads(r)
	if !r.HasExactText("我的评分 9，神作") || !r.Checked("打 9 分，神作") {
		t.Fatalf("rebuilt detail missed the stored rating: %v", r.Texts())
	}
}

func ratingRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t, "纸船")
	r.see("最近添加")
	r.desk.calls.seasons = func([]domain.EpisodeView, domain.Metadata) []app.Season {
		return []app.Season{
			{Number: 1, Subjects: []domain.Subject{{ID: 43}}},
			{Number: 2, Subjects: []domain.Subject{{ID: 44}}},
		}
	}
	r.desk.calls.syncRatings = func(context.Context) error { return nil }
	r.desk.calls.pullRating = func(context.Context, int) (bool, error) { return false, nil }
	return r
}

func TestDetailRatingSwitch(t *testing.T) {
	for _, change := range []string{"season", "account"} {
		t.Run(change, func(t *testing.T) {
			r := ratingRig(t)
			var delay, reading atomic.Bool
			var saved atomic.Int32
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			r.desk.calls.rating = func(ctx context.Context, id int) (domain.Rating, error) {
				sc := 8
				if delay.Load() {
					// Snapshot before waiting. A rebuild after a completed save
					// must see the stored edit, not the old, gated response.
					sc = int(saved.Load())
					if sc == 0 {
						sc = 3
					}
					reading.Store(true)
					select {
					case <-gate:
					case <-ctx.Done():
						return domain.Rating{}, ctx.Err()
					}
				}
				return domain.Rating{Subject: id, Score: sc}, nil
			}
			r.desk.calls.rate = func(_ context.Context, _, n int) error {
				saved.Store(int32(n))
				return nil
			}
			r.desk.openSeries(r.desk.shelf.Peek().cards[0].Series.ID, "")
			r.see("我的评分 8，力荐")
			drainDownloads(r)
			delay.Store(true)
			if change == "season" {
				r.press("第二季")
			} else {
				r.desk.account.Set(accountView{me: domain.Account{ID: 17}})
			}
			r.until("pending rating read", reading.Load)
			group, ok := r.AccessByRole(ui.RoleRadioGroup, "给这一季打分")
			if !ok || !group.Busy || r.HasText("我的评分 8") || r.HasExactText("清除") || r.Checked("打 8 分，力荐") {
				t.Errorf("new %s exposed stale rating or Clear during read: %v", change, r.Texts())
			}
			// The new subject can still be rated before its read completes.
			r.press("打 7 分，推荐")
			r.until("new score saved", func() bool { return saved.Load() == 7 })
			release()
			drainDownloads(r)
			if !r.Checked("打 7 分，推荐") || !r.HasExactText("清除") {
				t.Fatal("late read overwrote a local choice")
			}
		})
	}
}

func TestDetailRatingFailureAfterSwitch(t *testing.T) {
	for _, tc := range []struct {
		change string
		score  int
		notify bool
	}{
		{"other season", 7, true},
		{"return", 4, true},
		{"superseded", 7, false},
		{"other account", 9, false},
	} {
		t.Run(tc.change, func(t *testing.T) {
			r := ratingRig(t)
			if err := r.app.Rate(t.Context(), 43, 8); err != nil {
				t.Fatal(err)
			}
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			r.desk.calls.rate = func(ctx context.Context, id, n int) error {
				if n != 6 {
					return r.app.Rate(ctx, id, n)
				}
				select {
				case <-gate:
					return domain.E(domain.CodeInternal, "rate", nil)
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			r.desk.openSeries(r.desk.shelf.Peek().cards[0].Series.ID, "")
			r.see("我的评分 8，力荐")
			drainDownloads(r)
			r.press("打 6 分，还行")
			r.press("第二季")
			r.see("还没打分")
			switch tc.change {
			case "other season":
				r.press("打 7 分，推荐")
			case "return":
				r.press("第一季")
				// A pending save must finish before the returning view reads the store.
				if err := r.app.Rate(t.Context(), 43, 4); err != nil {
					t.Fatal(err)
				}
			case "superseded":
				r.press("第一季")
				r.press("打 7 分，推荐")
			case "other account":
				r.desk.calls.rating = func(_ context.Context, id int) (domain.Rating, error) {
					return domain.Rating{Subject: id, Score: 9}, nil
				}
				r.desk.account.Set(accountView{me: domain.Account{ID: 17}})
				r.press("第一季")
				r.see("我的评分 9，神作")
			}
			release()
			drainDownloads(r)
			if !r.Checked(fmt.Sprintf("打 %d 分，%s", tc.score, ratingWords[tc.score])) || r.HasText("出错了，请重试") != tc.notify {
				t.Errorf("want score %d, failure shown %v; got %v", tc.score, tc.notify, r.Texts())
			}
		})
	}
}

func TestDetailRatingReadFailure(t *testing.T) {
	r := ratingRig(t)
	if err := r.app.Rate(t.Context(), 43, 8); err != nil {
		t.Fatal(err)
	}
	r.desk.openSeries(r.desk.shelf.Peek().cards[0].Series.ID, "")
	r.see("我的评分 8，力荐")
	drainDownloads(r)

	r.desk.calls.rate = func(context.Context, int, int) error {
		return domain.E(domain.CodeInternal, "rate", nil)
	}
	r.desk.calls.rating = func(context.Context, int) (domain.Rating, error) {
		return domain.Rating{}, domain.E(domain.CodeInternal, "rating", nil)
	}
	r.press("清除")
	drainDownloads(r)
	if !r.Checked("打 8 分，力荐") || !r.HasExactText("我的评分 8，力荐") || !r.HasExactText("清除") || !r.HasText("出错了，请重试") {
		t.Errorf("failed clear and reread lost the confirmed score: %v", r.Texts())
	}

	r.press("第二季")
	drainDownloads(r)
	group, ok := r.AccessByRole(ui.RoleRadioGroup, "给这一季打分")
	if !ok || group.Busy || !r.HasExactText("无法读取评分") || r.HasExactText("清除") || r.HasExactText("还没打分") {
		t.Errorf("unreadable season inherited a rating or appeared unrated: %v", r.Texts())
	}
	r.press("第一季")
	drainDownloads(r)
	if !r.Checked("打 8 分，力荐") {
		t.Errorf("returning to the first season lost its confirmed score: %v", r.Texts())
	}
	r.desk.account.Set(accountView{me: domain.Account{ID: 17}})
	drainDownloads(r)
	if !r.HasExactText("无法读取评分") || r.HasExactText("清除") || !r.HasExactText("重试") {
		t.Fatalf("unreadable account should offer retry without the previous score: %v", r.Texts())
	}
	r.desk.calls.rating = func(_ context.Context, id int) (domain.Rating, error) {
		return domain.Rating{Subject: id}, nil
	}
	r.press("重试")
	drainDownloads(r)
	if !r.HasExactText("还没打分") || r.HasExactText("重试") {
		t.Errorf("retry did not confirm the unrated season: %v", r.Texts())
	}
	if missed := r.StaticEffects(); len(missed) > 0 {
		t.Errorf("static effects: %v", missed)
	}
}

func TestDetailRatingWriteOrder(t *testing.T) {
	for _, outcome := range []string{"save", "clear", "both fail", "second fails", "second and reread fail"} {
		t.Run(outcome, func(t *testing.T) {
			r := ratingRig(t)
			var stored atomic.Int32
			stored.Store(8)
			r.desk.calls.rating = func(_ context.Context, id int) (domain.Rating, error) {
				if id == 44 {
					return domain.Rating{Subject: id, Score: 3}, nil
				}
				return domain.Rating{Subject: id, Score: int(stored.Load())}, nil
			}
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			var started, early atomic.Bool
			r.desk.calls.rate = func(ctx context.Context, id, n int) error {
				if id != 43 {
					t.Errorf("write to unexpected subject %d", id)
				}
				if n == 6 {
					started.Store(true)
					select {
					case <-gate:
					case <-ctx.Done():
						return ctx.Err()
					}
				} else {
					select {
					case <-gate:
					default:
						early.Store(true)
					}
				}
				if outcome == "both fail" || n != 6 && (outcome == "second fails" || outcome == "second and reread fail") {
					return domain.E(domain.CodeInternal, "rate", nil)
				}
				stored.Store(int32(n))
				return nil
			}
			r.desk.openSeries(r.desk.shelf.Peek().cards[0].Series.ID, "")
			r.see("我的评分 8，力荐")
			drainDownloads(r)
			r.press("打 6 分，还行")
			r.until("first write started", started.Load)
			want := 7
			if outcome == "clear" {
				r.press("清除")
				want = 0
			} else {
				r.press("打 7 分，推荐")
			}
			switch outcome {
			case "both fail":
				want = 8
			case "second and reread fail":
				// Only the first write can confirm the rollback value.
				r.desk.calls.rating = func(context.Context, int) (domain.Rating, error) {
					return domain.Rating{}, domain.E(domain.CodeInternal, "rating", nil)
				}
				fallthrough
			case "second fails":
				want = 6
			default:
				// A different subject must not wait for the write to finish.
				r.press("第二季")
				r.see("我的评分 3，差")
				r.press("第一季")
				r.rest()
				if r.Checked("打 8 分，力荐") || r.Checked("打 3 分，差") {
					t.Error("returning to a pending save displayed a stale value")
				}
			}
			release()
			drainDownloads(r)
			if early.Load() || int(stored.Load()) != want {
				t.Errorf("writes out of order: early=%v stored=%d want=%d", early.Load(), stored.Load(), want)
			}
			if want == 0 {
				if r.HasExactText("清除") || r.Checked("打 6 分，还行") {
					t.Error("cleared rating resurfaced")
				}
			} else if !r.Checked(fmt.Sprintf("打 %d 分，%s", want, ratingWords[want])) {
				t.Errorf("expected confirmed score %d, got %v", want, r.Texts())
			}
		})
	}
}
