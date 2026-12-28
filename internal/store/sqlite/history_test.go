package sqlite

import (
	"os"
	"reflect"
	"testing"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/watch"
)

// play adds a finished history row directly: how it came about does not matter
// here.
func play(t *testing.T, s *Store, a domain.AssetID, e *domain.EpisodeID, at time.Time, stopped time.Duration, why domain.EndReason) domain.HistoryID {
	t.Helper()
	end := at.Add(stopped)
	id, err := s.StartHistory(t.Context(), domain.WatchHistory{AssetID: a, EpisodeID: e, StartedAt: at, EndedAt: &end, EndPos: stopped, Played: stopped, Reason: why})
	check(t, err)
	return id
}

func TestPlaysSayWhatFollowsFromTheOthers(t *testing.T) {
	ctx := t.Context()
	s, r, sc := fixture(t)
	first, second, loose := put(t, r, "1.mkv", "one"), put(t, r, "2.mkv", "two"), put(t, r, "clip.mkv", "clip")
	scan(t, sc, r)
	one, two, clip := asset(t, s, first).Asset.ID, asset(t, s, second).Asset.ID, asset(t, s, loose).Asset.ID
	cards, err := s.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	eps, err := s.Episodes(ctx, cards[0].Series.ID)
	check(t, err)
	e1, e2 := eps[0].Episode.ID, eps[1].Episode.ID
	_, err = s.db.ExecContext(ctx, "UPDATE assets SET info_json=json_set(info_json,'$.Duration',?)", int64(24*time.Minute))
	check(t, err)

	at := time.Unix(1_000_000, 0)
	hour := func(n int) time.Time { return at.Add(time.Duration(n) * time.Hour) }
	play(t, s, one, &e1, hour(0), 10*time.Minute, domain.EndStopped)
	done := play(t, s, one, &e1, hour(1), 23*time.Minute, domain.EndStopped)
	play(t, s, one, &e1, hour(2), 5*time.Minute, domain.EndStopped)
	play(t, s, two, &e2, hour(3), time.Minute, domain.EndEOF)
	play(t, s, clip, nil, hour(4), 24*time.Minute, domain.EndStopped)
	play(t, s, clip, nil, hour(5), time.Minute, domain.EndStopped)

	type facts struct{ finished, again bool }
	read := func(since, before time.Time, limit int) (out []facts, list []domain.Play) {
		t.Helper()
		list, err := s.Plays(ctx, since, before, limit)
		check(t, err)
		for _, v := range list {
			out = append(out, facts{v.Finished, v.Again})
		}
		return out, list
	}
	got, list := read(time.Time{}, time.Time{}, 0)
	want := []facts{{false, true}, {true, false}, {true, false}, {false, true}, {true, false}, {false, false}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("newest first %+v, want %+v", got, want)
	}
	if v := list[3]; v.Length != 24*time.Minute || v.Episode == nil || v.Episode.ID != e1 || v.Series.ID != cards[0].Series.ID || v.Seen || v.File != domain.FileReady {
		t.Errorf("play %+v", v)
	}
	// The rows before a page count as well, and the bounds hold.
	if got, _ := read(hour(2), hour(4), 0); !reflect.DeepEqual(got, want[2:4]) {
		t.Errorf("a part of the history %+v", got)
	}
	if got, _ := read(time.Time{}, hour(4), 1); !reflect.DeepEqual(got, want[2:3]) {
		t.Errorf("the newest before a time %+v", got)
	}
	// Without the row that finished nothing is left to tell.
	_, err = s.DeleteHistory(ctx, []domain.HistoryID{done})
	check(t, err)
	if got, _ := read(hour(2), hour(3), 0); got[0].again {
		t.Error("seen again, but the play before it is gone")
	}
	check(t, s.SetWatched(ctx, e1, true, at))
	if _, list := read(hour(2), hour(3), 0); !list[0].Seen {
		t.Error("a watched episode is not seen")
	}
}

func TestPlaysKnowTheirFiles(t *testing.T) {
	ctx := t.Context()
	s, r, sc := fixture(t)
	path := put(t, r, "1.mkv", "one")
	put(t, r, "2.mkv", "two")
	scan(t, sc, r)
	a := asset(t, s, path)
	eps, err := s.EpisodesOfAsset(ctx, a.Asset.ID)
	check(t, err)
	play(t, s, a.Asset.ID, &eps[0].ID, time.Unix(100, 0), time.Minute, domain.EndStopped)
	is := func(want domain.FileState) {
		t.Helper()
		list, err := s.Plays(ctx, time.Time{}, time.Time{}, 0)
		check(t, err)
		if len(list) != 1 || list[0].File != want {
			t.Fatalf("plays %+v, want file %q", list, want)
		}
	}
	is(domain.FileReady)
	check(t, os.Remove(path))
	scan(t, sc, r)
	is(domain.FileMissing)
	put(t, r, "1.mkv", "another version")
	scan(t, sc, r)
	is(domain.FileReady)
	check(t, os.Rename(r.Path, r.Path+"-away"))
	if _, err := sc.Scan(ctx, r.ID, nil); err != nil && domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal(err)
	}
	is(domain.FileOffline)
}

func TestDeletedHistoryComesBackAsItWas(t *testing.T) {
	ctx := t.Context()
	s, r, sc := fixture(t)
	path := put(t, r, "1.mkv", "one")
	put(t, r, "2.mkv", "two")
	scan(t, sc, r)
	id := asset(t, s, path).Asset.ID
	eps, err := s.EpisodesOfAsset(ctx, id)
	check(t, err)
	ep := eps[0].ID
	c := checkpoint(t, s, id, &ep, 50, true)
	other := play(t, s, id, &ep, time.Unix(200, 0), 12345*time.Millisecond, domain.EndStopped)

	type state struct {
		plays    []domain.Play
		progress *domain.PlaybackProgress
		watched  domain.EpisodeWatch
	}
	read := func() state {
		t.Helper()
		plays, err := s.Plays(ctx, time.Time{}, time.Time{}, 0)
		check(t, err)
		p, err := s.Progress(ctx, id)
		check(t, err)
		e, err := s.EpisodeByID(ctx, ep)
		check(t, err)
		return state{plays, p, e.Watch}
	}
	before := read()
	rows, err := s.DeleteHistory(ctx, []domain.HistoryID{c.History.ID, other, 9999})
	check(t, err)
	gone := read()
	if len(rows) != 2 || len(gone.plays) != 0 || !reflect.DeepEqual(gone.progress, before.progress) || !reflect.DeepEqual(gone.watched, before.watched) {
		t.Fatalf("after deleting: %+v, rows %+v", gone, rows)
	}
	check(t, s.RestoreHistory(ctx, rows))
	check(t, s.RestoreHistory(ctx, rows)) // twice is once
	if after := read(); !reflect.DeepEqual(after, before) {
		t.Fatalf("after undoing:\n%+v\nwant\n%+v", after, before)
	}

	// The episode can be merged away, and the file leave the library, while
	// the way back is still open.
	rows, err = s.DeleteHistory(ctx, []domain.HistoryID{c.History.ID, other})
	check(t, err)
	missing := domain.EpisodeID(4242)
	rows[0].EpisodeID = &missing
	rows[1].AssetID = 4242
	check(t, s.RestoreHistory(ctx, rows))
	if v := read().plays; len(v) != 1 || v[0].Episode == nil || v[0].Episode.ID != ep {
		t.Fatalf("restored %+v", v)
	}
}

func TestFinishedIsAboutTheEnd(t *testing.T) {
	p := watch.DefaultPolicy()
	for _, v := range []struct {
		end, length time.Duration
		why         domain.EndReason
		want        bool
	}{
		{22 * time.Minute, 24 * time.Minute, domain.EndStopped, true},
		{20 * time.Minute, 24 * time.Minute, domain.EndStopped, false},
		{20 * time.Minute, 0, domain.EndStopped, false},
		{20 * time.Minute, 0, domain.EndEOF, true},
	} {
		if got := p.Finished(domain.WatchHistory{EndPos: v.end, Reason: v.why}, v.length); got != v.want {
			t.Errorf("%+v: %v", v, got)
		}
	}
}
