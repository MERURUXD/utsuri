package watch

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/playback"
)

const sec = time.Second

func TestPolicy(t *testing.T) {
	p := DefaultPolicy()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []func(*Policy){
		func(p *Policy) { p.MinCoverage = 0 }, func(p *Policy) { p.MinCoverage = 1.1 }, func(p *Policy) { p.EndFraction = math.NaN() }, func(p *Policy) { p.EndFraction = -1 }, func(p *Policy) { p.EndRemaining = -1 }, func(p *Policy) { p.ResumeMin = -1 }, func(p *Policy) { p.ResumeRewind = -1 }, func(p *Policy) { p.CheckpointEvery = 0 },
	} {
		q := p
		bad(&q)
		if domain.CodeOf(q.Validate()) != domain.CodeInvalidArgument {
			t.Errorf("accepted %+v", q)
		}
	}
	p.ResumeRewind = 2 * sec
	if ResumePosition(nil, p) != 0 {
		t.Fatal("nil")
	}
	for _, tc := range []struct {
		pos, d time.Duration
		done   bool
		want   time.Duration
	}{
		{9, 100, false, 0}, {10, 100, false, 8}, {45, 0, false, 43}, {45, 100, true, 0}, {89, 100, false, 87}, {90, 100, false, 0}, {3819, 4000, false, 3817}, {3820, 4000, false, 0},
	} {
		if got := ResumePosition(&domain.PlaybackProgress{Position: tc.pos * sec, Duration: tc.d * sec, Completed: tc.done}, p); got != tc.want*sec {
			t.Errorf("%+v: %s", tc, got)
		}
	}
	p.ResumeRewind = 20 * sec
	if ResumePosition(&domain.PlaybackProgress{Position: 15 * sec}, p) != 0 {
		t.Fatal("negative rewind")
	}
}

func TestCoverage(t *testing.T) {
	original := Coverage{{Start: 6, End: 10}, {Start: -1, End: 3}, {Start: 9, End: 11}, {Start: 5, End: 4}}
	got := original.Add(3, 6)
	if !slices.Equal(got, Coverage{{Start: 0, End: 11}}) || original[0].Start != 6 || original.Total() != 8 {
		t.Fatal(got, original)
	}
	for i := range maxSpans + 5 {
		got = got.Add(time.Duration(20+i*2), time.Duration(21+i*2))
	}
	if len(got) != maxSpans || got.Total() != maxSpans+10 {
		t.Fatal(len(got), got.Total())
	}
}

type fakeStore struct {
	Store
	old               map[domain.AssetID]*domain.PlaybackProgress
	starts            []domain.WatchHistory
	saves             []Checkpoint
	counted           []domain.EpisodeID
	fail              string
	failures, reports int
	resetAt           int // forget progress after this many saves, like marking unwatched
}

func (f *fakeStore) fault(op string) error {
	if f.fail == op && f.failures > 0 {
		f.failures--
		return errors.New(op)
	}
	return nil
}
func (f *fakeStore) EpisodesOfAsset(context.Context, domain.AssetID) ([]domain.Episode, error) {
	return []domain.Episode{{ID: 7}, {ID: 8}}, f.fault("episodes")
}
func (f *fakeStore) Progress(_ context.Context, id domain.AssetID) (*domain.PlaybackProgress, error) {
	return f.old[id], f.fault("read")
}
func (f *fakeStore) StartHistory(_ context.Context, h domain.WatchHistory) (domain.HistoryID, error) {
	if err := f.fault("start"); err != nil {
		return 0, err
	}
	f.starts = append(f.starts, h)
	return domain.HistoryID(len(f.starts)), nil
}
func (f *fakeStore) SaveCheckpoint(ctx context.Context, c Checkpoint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.History.ID == 0 {
		panic("missing history ID")
	}
	if c.Completed {
		if err := f.fault("complete"); err != nil {
			return err
		}
	}
	if f.old == nil {
		f.old = make(map[domain.AssetID]*domain.PlaybackProgress)
	}
	f.old[c.Progress.AssetID] = &c.Progress
	f.saves = append(f.saves, c)
	if len(f.saves) == f.resetAt {
		delete(f.old, c.Progress.AssetID)
	}
	if c.Completed {
		f.counted = append(f.counted, 7, 8)
	}
	return nil
}

func (f *fakeStore) tracker(clock func() time.Time) *Tracker {
	tr := New(f, DefaultPolicy(), clock, func(item playback.Item) (domain.AssetID, bool) {
		if item.Key == "other" {
			return 2, true
		}
		return 1, item.Key != "unknown"
	})
	tr.OnError = func(error) { f.reports++ }
	return tr
}

func position(pos int) playback.Update {
	return playback.Update{Kind: playback.UpdatePosition, Snapshot: playback.Snapshot{State: playback.StatePlaying, Generation: 1, Position: time.Duration(pos) * sec, Duration: 100 * sec, Speed: 1}}
}
func ended(out playback.Outcome) playback.Update {
	u := position(100)
	u.Kind = playback.UpdateItemEnded
	u.Snapshot.State = playback.StateEnded
	u.Outcome = out
	return u
}

func play(t *testing.T, f *fakeStore, step time.Duration, events ...playback.Update) {
	t.Helper()
	ch := make(chan playback.Update, len(events))
	for _, u := range events {
		ch <- u
	}
	close(ch)
	now := time.Unix(0, 0)
	tr := f.tracker(func() time.Time { now = now.Add(step); return now })
	if err := tr.Run(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
}

func TestFullViewing(t *testing.T) {
	for _, speed := range []float64{.5, 1, 2, 8} {
		for _, duration := range []time.Duration{100 * sec, 500 * time.Millisecond} {
			var f fakeStore
			var events []playback.Update
			for i := range 11 {
				u := position(0)
				u.Snapshot.Speed = speed
				u.Snapshot.Duration = duration
				u.Snapshot.Position = duration * time.Duration(i) / 10
				events = append(events, u)
			}
			eof := ended(playback.OutcomeEOF)
			eof.Snapshot.Duration = duration
			play(t, &f, time.Duration(float64(duration)/10/speed), append(events, eof)...)
			last := f.saves[len(f.saves)-1]
			if !last.Progress.Completed || last.History.Reason != domain.EndEOF || last.History.Played != duration || Coverage(last.Progress.Coverage).Total() != duration || !slices.Equal(f.counted, []domain.EpisodeID{7, 8}) || len(f.starts) != 1 {
				t.Fatalf("%v %v %+v %+v", speed, duration, last, f)
			}
			if !f.saves[len(f.saves)-2].Progress.Completed || f.saves[len(f.saves)-2].History.Reason != domain.EndNone {
				t.Fatal("late completion")
			}
		}
	}
}

func TestSessions(t *testing.T) {
	var f fakeStore
	play(t, &f, 50*sec, position(0), position(50))
	play(t, &f, 2*sec, position(0), position(2))
	if f.old[1].Position != 50*sec {
		t.Fatal("accidental restart")
	}
	play(t, &f, 40*sec, position(50), position(90))
	if !f.old[1].Completed || len(f.counted) != 2 {
		t.Fatal(f.old)
	}
	play(t, &f, 30*sec, position(0), position(30))
	if f.old[1].Completed || Coverage(f.old[1].Coverage).Total() != 30*sec {
		t.Fatal(f.old[1])
	}
	play(t, &f, 60*sec, position(30), position(90))
	if len(f.counted) != 4 {
		t.Fatal(f.counted)
	}
	play(t, &f, 50*sec, position(0), position(50))
	play(t, &f, 15*sec, position(0), position(15))
	if f.old[1].Position != 15*sec {
		t.Fatal(f.old[1])
	}
}

func TestBoundaries(t *testing.T) {
	seek, seeked := position(80), position(99)
	seek.Kind = playback.UpdateSeekStarted
	seeked.Kind = playback.UpdateSeeked
	pause, buffer := position(80), position(80)
	pause.Kind = playback.UpdateState
	pause.Snapshot.State = playback.StatePaused
	buffer.Snapshot.Buffering = true
	eof := ended(playback.OutcomeEOF)
	for _, tc := range []struct {
		name string
		tail []playback.Update
		done bool
	}{
		{"EOF", []playback.Update{eof}, true},
		{"seek EOF", []playback.Update{seek, seeked, position(99), eof}, false},
		{"seek pending", []playback.Update{seek, position(100), eof}, false},
		{"switch", []playback.Update{ended(playback.OutcomeStopped)}, false},
		{"error", []playback.Update{ended(playback.OutcomeError)}, false},
		{"pause", []playback.Update{pause, position(99)}, false},
		{"buffer", []playback.Update{buffer, position(99)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f fakeStore
			play(t, &f, 80*sec, append([]playback.Update{position(0), position(80)}, tc.tail...)...)
			if f.old[1].Completed != tc.done || Coverage(f.old[1].Coverage).Total() != 80*sec {
				t.Fatal(f.old[1])
			}
		})
	}
	var f fakeStore
	play(t, &f, sec, position(0), position(99), eof)
	if f.old[1].Completed || len(f.old[1].Coverage) != 0 {
		t.Fatal(f.old[1])
	}
	a, b := position(0), position(100)
	a.Snapshot.Duration, b.Snapshot.Duration, eof.Snapshot.Duration = 0, 0, 0
	play(t, &f, 100*sec, a, b, eof)
	if f.old[1].Completed {
		t.Fatal("unknown duration")
	}
	before := f.old[1]
	failed := position(0)
	failed.Kind = playback.UpdateState
	failed.Snapshot.State = playback.StateFailed
	play(t, &f, sec, failed, ended(playback.OutcomeError))
	if len(f.starts) != 2 || before != f.old[1] {
		t.Fatal("failed open wrote history or progress")
	}
}

func TestRetry(t *testing.T) {
	for _, op := range []string{"episodes", "read", "start", "complete"} {
		f := fakeStore{fail: op, failures: 1}
		other := position(0)
		other.Snapshot.Generation = 2
		other.Snapshot.Item.Key = "other"
		play(t, &f, 90*sec, position(0), position(90), ended(playback.OutcomeEOF), other, position(99))
		if len(f.starts) != 2 || f.reports != 1 || !f.old[1].Completed || len(f.counted) != 2 || f.old[2].Position != 0 {
			t.Fatalf("%s %+v", op, f)
		}
	}
}

func TestCrashCheckpointAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var f fakeStore
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ch := make(chan playback.Update)
		done := make(chan error, 1)
		go func() { done <- f.tracker(time.Now).Run(ctx, ch) }()
		ch <- position(0)
		synctest.Wait()
		time.Sleep(5 * sec)
		ch <- position(5)
		synctest.Wait()
		if len(f.saves) != 1 || f.saves[0].History.EndedAt != nil || f.saves[0].History.EndPos != 5*sec {
			t.Fatal(f.saves)
		}
		last := f.old[1]
		time.Sleep(sec)
		ch <- position(6)
		synctest.Wait()
		if f.old[1] != last {
			t.Fatal("unexpected checkpoint")
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if f.old[1].Position != 6*sec || f.saves[1].History.Reason != domain.EndStopped || f.reports != 0 {
			t.Fatal(f.saves)
		}
		// A new process only has the last durable checkpoint from before shutdown.
		recovered := fakeStore{old: map[domain.AssetID]*domain.PlaybackProgress{1: last}}
		play(t, &recovered, 85*sec, position(5), position(90))
		if !recovered.old[1].Completed || Coverage(recovered.old[1].Coverage).Total() != 90*sec {
			t.Fatal(recovered.old)
		}
	})
}

func TestPendingCompletionAcrossSwitch(t *testing.T) {
	f := fakeStore{fail: "complete", failures: 3}
	other := position(0)
	other.Snapshot.Generation = 2
	other.Snapshot.Item.Key = "other"
	play(t, &f, 90*sec, position(0), position(90), ended(playback.OutcomeEOF), other)
	if f.reports != 3 || len(f.starts) != 2 || !f.old[1].Completed || len(f.counted) != 2 || f.old[2] == nil {
		t.Fatalf("%+v", f)
	}
}

func TestPauseAndSeekCheckpoints(t *testing.T) {
	var f fakeStore
	pause, seeked := position(2), position(99)
	pause.Kind, pause.Snapshot.State = playback.UpdateState, playback.StatePaused
	seeked.Kind = playback.UpdateSeeked
	play(t, &f, 2*sec, position(0), position(2), pause, seeked, ended(playback.OutcomeEOF))
	if len(f.saves) != 3 || f.saves[0].Progress.Position != 2*sec || f.saves[1].Progress.Position != 99*sec || f.saves[2].Progress.Completed || f.saves[2].History.Played != 2*sec {
		t.Fatalf("%+v", f.saves)
	}
}

// Updates that queued up behind a slow save are handled in one burst.
func TestBurstKeepsCoverage(t *testing.T) {
	var f fakeStore
	var events []playback.Update
	for i := range 101 {
		u := position(i)
		u.At = time.Unix(int64(i), 0)
		events = append(events, u)
	}
	play(t, &f, time.Microsecond, append(events, ended(playback.OutcomeEOF))...)
	if !f.old[1].Completed || Coverage(f.old[1].Coverage).Total() != 100*sec {
		t.Fatalf("%+v", f.old[1])
	}
}

func TestResetWhilePlaying(t *testing.T) {
	f := &fakeStore{resetAt: 2, old: map[domain.AssetID]*domain.PlaybackProgress{1: {AssetID: 1, Position: 70 * sec, Duration: 100 * sec, Coverage: Coverage{{End: 70 * sec}}}}}
	var events []playback.Update
	for i := 70; i <= 99; i++ {
		events = append(events, position(i))
	}
	play(t, f, sec, events...)
	if p := f.old[1]; p == nil || p.Completed || Coverage(p.Coverage).Total() > 30*sec || len(f.counted) != 0 {
		t.Fatalf("%+v", p)
	}
}
