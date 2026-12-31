package app

import (
	"context"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/playback"
	"utsuri/internal/watch"
)

type delayedCheckpoint struct {
	watch.Store
	first            domain.AssetID
	entered, release chan struct{}
}

func (s *delayedCheckpoint) SaveCheckpoint(ctx context.Context, c watch.Checkpoint) error {
	if c.History.AssetID == s.first && c.History.EndedAt != nil {
		close(s.entered)
		<-s.release
	}
	return s.Store.SaveCheckpoint(ctx, c)
}

func TestPlaybackOwnerWithBufferedStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		a := ratingApp(t, nil)
		eps := syncShow(t, a, 2)
		s := &delayedCheckpoint{
			Store: a.d.Store, first: eps[0].Assets[0].Asset.ID,
			entered: make(chan struct{}), release: make(chan struct{}),
		}
		a.d.Store = s
		m := playback.NewMock()
		a.d.Engine = func() (playback.Backend, error) { return m, nil }
		p, err := a.OpenPlayer(ctx, PlayRequest{EpisodeID: eps[0].Episode.ID})
		followOK(t, err)
		defer p.Close()
		defer close(s.release)
		synctest.Wait()
		if p.Snapshot().State != playback.StatePlaying {
			t.Fatal(p.Snapshot())
		}

		// Auto-advance under account 5 while the tracker is still saving
		// the previous generation. The session must not wait for storage.
		signInRating(t, a)
		followOK(t, m.Emit(ctx, playback.Event{Generation: 1, Kind: playback.EventEnded, Outcome: playback.OutcomeEOF}))
		synctest.Wait()
		select {
		case <-s.entered:
		default:
			t.Fatal("first checkpoint not reached")
		}
		if got := p.Snapshot(); got.Generation != 2 || got.State != playback.StatePlaying {
			t.Fatal(got)
		}
		followOK(t, m.Emit(ctx, playback.Event{Generation: 2, Kind: playback.EventPosition}))
		synctest.Wait()
		followOK(t, a.SignOut(ctx))
		s.release <- struct{}{}
		synctest.Wait()

		time.Sleep(m.Duration)
		followOK(t, m.Emit(ctx, playback.Event{Generation: 2, Kind: playback.EventPosition, Position: m.Duration}))
		synctest.Wait()
		followOK(t, p.Close())
		offline, err := a.WatchChanges(ctx, 0)
		followOK(t, err)
		online, err := a.WatchChanges(ctx, 5)
		followOK(t, err)
		if len(offline) != 0 || len(online) != 1 || online[0].Episode != eps[1].Episode.ID || !online[0].Watched {
			t.Fatalf("offline: %+v, account 5: %+v", offline, online)
		}
	})
}

// A keychain request can hold the vault lock indefinitely. The session
// must still publish the first playing update with the cached account.
func TestPlaybackStartsWhileVaultBusy(t *testing.T) {
	ctx := t.Context()
	a := ratingApp(t, nil)
	signInRating(t, a)
	m := playback.NewMock()
	m.HoldOpen = true
	a.d.Engine = func() (playback.Backend, error) { return m, nil }
	p, err := a.OpenPlayer(ctx, PlayRequest{Path: filepath.Join(t.TempDir(), "test.mkv")})
	followOK(t, err)
	defer p.Close()

	a.account.vault.Lock()
	defer a.account.vault.Unlock()
	followOK(t, m.Emit(ctx, playback.Event{Kind: playback.EventLoaded, Generation: 1, Duration: m.Duration}))
	timeout := time.After(3 * time.Second)
	for {
		select {
		case u, ok := <-p.Updates:
			if !ok {
				t.Fatal("closed before playback")
			}
			if u.Snapshot.State == playback.StatePlaying {
				if u.Snapshot.Owner != 5 {
					t.Fatal(u.Snapshot)
				}
				return
			}
		case <-timeout:
			t.Fatal("playback waited on the vault")
		}
	}
}
