package download

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"utsuri/internal/domain"
)

type rejectSave struct {
	Store
	reject atomic.Bool
}

func (s *rejectSave) SaveDownload(ctx context.Context, hash string, data []byte) error {
	if s.reject.Load() {
		return domain.E(domain.CodeInternal, "write interrupted", nil)
	}
	return s.Store.SaveDownload(ctx, hash, data)
}

func TestEpisodeFailureKeepsReceiptUntilSaved(t *testing.T) {
	ctx := t.Context()
	o := options(t)
	var seconds atomic.Int64
	o.Clock = func() time.Time { return time.Unix(seconds.Load(), 0) }
	store := &rejectSave{Store: o.Store}
	o.Store = store
	m := manager(t, o)
	req := domain.DownloadRequest{Folder: t.TempDir(), Subject: 7, EpisodeID: 701, Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("a", 40)}
	old, err := m.Add(ctx, req)
	check(t, err)
	wait(t, m, old.Hash, domain.DownloadFetching)
	m.mu.Lock()
	store.reject.Store(true)
	m.fail(m.tasks[0], invalid())
	store.reject.Store(false)
	m.mu.Unlock()

	if got := m.List()[0]; got.FailedTransfer() {
		t.Error("published a gap before the failure was durable")
	}
	req.Magnet = "magnet:?xt=urn:btih:" + strings.Repeat("b", 40)
	if _, err := m.Add(ctx, req); domain.CodeOf(err) != domain.CodeConflict {
		t.Errorf("replacement admitted before failure was saved: %v", err)
	}
	rows, err := store.LoadDownloads(ctx)
	check(t, err)
	var stored record
	if len(rows) != 1 || json.Unmarshal(rows[0], &stored) != nil || stored.State != domain.DownloadFetching {
		t.Fatalf("expected only the original fetching record, got %d rows", len(rows))
	}

	// Retry the interrupted write, never the invalid transfer.
	seconds.Add(60)
	m.SetLimits(o.Limits)
	if got := m.List()[0]; !got.FailedTransfer() || got.Code != domain.CodeInvalidArgument {
		t.Fatal(got)
	}
	replacement, err := m.Add(ctx, req)
	check(t, err)
	check(t, m.Close())
	m = manager(t, o)
	wait(t, m, replacement.Hash, domain.DownloadFetching)
	if list := m.List(); len(list) != 2 || !list[1].FailedTransfer() || list[1].Code != domain.CodeInvalidArgument {
		t.Fatal(list)
	}
}

func TestEpisodeRecoveryDeduplicates(t *testing.T) {
	for _, state := range []domain.DownloadState{domain.DownloadFetching, domain.DownloadFailed, domain.DownloadPaused, domain.DownloadDone} {
		t.Run(string(state), func(t *testing.T) {
			ctx := t.Context()
			o := options(t)
			o.Limits.Active = 2
			seed := &Manager{opt: o}
			for _, row := range []struct {
				key   string
				state domain.DownloadState
			}{{"a", state}, {"b", domain.DownloadQueued}} {
				h := strings.Repeat(row.key, 40)
				d := &task{}
				d.Download = domain.Download{Hash: h, Folder: t.TempDir(), Subject: 7, EpisodeID: 701, State: row.state}
				d.Magnet = "magnet:?xt=urn:btih:" + h
				if row.state == domain.DownloadFailed {
					d.RetryAt = time.Unix(1, 0)
				}
				check(t, seed.save(ctx, d))
			}
			if state == domain.DownloadPaused {
				// A second interruption during recovery must not prevent
				// startup. Close flushes the conflict when writes return.
				store := &rejectSave{Store: o.Store}
				store.reject.Store(true)
				o.Store = store
				interrupted := manager(t, o)
				store.reject.Store(false)
				if got := interrupted.List()[0]; got.State != domain.DownloadFailed || got.FailedTransfer() {
					t.Fatal(got)
				}
				check(t, interrupted.Close())
				if got := interrupted.List()[0]; !got.FailedTransfer() {
					t.Fatal("close did not flush the pending failure", got)
				}
			}
			m := manager(t, o)
			m.SetLimits(o.Limits)
			winner, want := 0, domain.DownloadFetching
			if state == domain.DownloadPaused || state == domain.DownloadDone {
				winner, want = 1, state
			}
			list := m.List()
			loser := 1 - winner
			if len(list) != 2 || list[winner].State != want || !list[loser].FailedTransfer() || list[loser].Code != domain.CodeConflict {
				t.Fatal(list)
			}
			if err := m.Resume(ctx, list[loser].Hash); domain.CodeOf(err) != domain.CodeConflict {
				t.Fatal("revived duplicate", err)
			}
			if err := m.Pause(ctx, list[loser].Hash); domain.CodeOf(err) != domain.CodeConflict {
				t.Fatal("stale pause reclaimed the episode", err)
			}
			check(t, m.Remove(ctx, list[winner].Hash, false))
			check(t, m.Close())
			if got := manager(t, o).List(); len(got) != 1 || !got[0].FailedTransfer() {
				t.Fatal("duplicate revived on next restart", got)
			}
		})
	}
}

func TestImportAfterReplacement(t *testing.T) {
	for _, state := range []domain.DownloadState{domain.DownloadRunning, domain.DownloadDone} {
		t.Run(string(state), func(t *testing.T) {
			ctx := t.Context()
			o := options(t)
			o.Clock = func() time.Time { return time.Unix(100, 0) }
			m := manager(t, o)
			dir := t.TempDir()
			data := []byte("video")
			i := info("episode.mkv", data)
			check(t, os.WriteFile(filepath.Join(dir, i.Name), data, 0644))
			old := wait(t, m, add(t, m, dir, i).Hash, domain.DownloadDone)
			check(t, m.Remove(ctx, old.Hash, false))

			// Reusing the file can finish before the old scan returns, even
			// with the same folder and timestamps as the removed download.
			if state == domain.DownloadRunning {
				dir = t.TempDir()
			}
			add(t, m, dir, i)
			current := wait(t, m, old.Hash, state)
			if err := m.MarkImported(ctx, old); domain.CodeOf(err) != domain.CodeInvalidState {
				t.Errorf("late import of removed download: %v", err)
			}
			if state == domain.DownloadRunning {
				if err := m.MarkImported(ctx, current); domain.CodeOf(err) != domain.CodeInvalidState {
					t.Errorf("import of unfinished download: %v", err)
				}
			}
			if m.List()[0].Imported {
				t.Error("replacement already marked imported")
			}
			check(t, m.Close())
			m = manager(t, o)
			restored := m.List()[0]
			if restored.Imported {
				t.Error("stale import persisted across restart")
			}
			if state == domain.DownloadDone {
				check(t, m.MarkImported(ctx, restored))
				if !m.List()[0].Imported {
					t.Error("replacement could not complete its own import")
				}
			}
		})
	}
}

func TestRetryFailedPreservesPartial(t *testing.T) {
	ctx := t.Context()
	o := options(t)
	store := &rejectSave{Store: o.Store}
	o.Store = store
	m := manager(t, o)
	dir := t.TempDir()
	i := info("episode.mkv", []byte("video"))
	d := add(t, m, dir, i)
	wait(t, m, d.Hash, domain.DownloadRunning)
	check(t, m.Pause(ctx, d.Hash))
	part := filepath.Join(dir, i.Name+".part")
	check(t, os.WriteFile(part, []byte("vid"), 0644))
	check(t, os.Rename(dir, dir+".away"))
	check(t, m.Resume(ctx, d.Hash))
	wait(t, m, d.Hash, domain.DownloadFailed)
	check(t, os.Rename(dir+".away", dir))

	store.reject.Store(true)
	_, err := m.Add(ctx, domain.DownloadRequest{Folder: dir, Torrent: encode(t, i)})
	if domain.CodeOf(err) != domain.CodeInternal || len(m.List()) != 1 {
		t.Fatalf("retry lost task: %v %v", err, m.List())
	}
	contents(t, part, []byte("vid"))
	store.reject.Store(false)
	check(t, m.Close())
	m = manager(t, o)
	wait(t, m, d.Hash, domain.DownloadFailed)
	_, err = m.Add(ctx, domain.DownloadRequest{Folder: dir, Magnet: "magnet:?xt=urn:btih:" + d.Hash})
	check(t, err)
	wait(t, m, d.Hash, domain.DownloadRunning)
	contents(t, part, []byte("vid"))
	check(t, m.Remove(ctx, d.Hash, false))
	missing(t, part)
}

func TestMetadataTimeoutRecovery(t *testing.T) {
	ctx := t.Context()
	var seconds atomic.Int64
	o := options(t)
	o.Clock = func() time.Time { return time.Unix(seconds.Load(), 0) }
	m := manager(t, o)
	d, err := m.Add(ctx, domain.DownloadRequest{Folder: t.TempDir(), Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("2", 40)})
	check(t, err)
	wait(t, m, d.Hash, domain.DownloadFetching)
	seconds.Store(181)
	m.signal()
	deadline := o.Clock().Add(time.Minute)
	if got := wait(t, m, d.Hash, domain.DownloadFailed); !got.RetryAt.Equal(deadline) {
		t.Fatalf("missing retry deadline: %+v", got)
	}
	check(t, m.Close())
	m = manager(t, o)
	// No client is left to drive polling while the only task backs off.
	m.SetLimits(o.Limits)
	if got := m.List()[0]; got.State != domain.DownloadFailed || !got.RetryAt.Equal(deadline) {
		t.Fatal("lost retry deadline")
	}
	other := add(t, m, t.TempDir(), info("other", []byte("other")))
	wait(t, m, other.Hash, domain.DownloadRunning)
	seconds.Add(60)
	m.SetLimits(o.Limits)
	if got := m.List(); got[0].State != domain.DownloadRunning || got[1].State != domain.DownloadFailed || !got[1].RetryAt.Equal(deadline) {
		t.Fatalf("retry displaced active task: %+v", got)
	}
	check(t, m.Remove(ctx, other.Hash, false))
	m.SetLimits(o.Limits)
	if got := m.List(); len(got) != 1 || got[0].State != domain.DownloadFetching || got[0].Code != "" || !got[0].RetryAt.IsZero() {
		t.Fatalf("did not recover after restart: %+v", got)
	}
	seconds.Add(181)
	m.signal()
	wait(t, m, d.Hash, domain.DownloadFailed)
	check(t, m.Pause(ctx, d.Hash))
	seconds.Add(3600)
	m.SetLimits(o.Limits)
	if got := wait(t, m, d.Hash, domain.DownloadPaused); !got.RetryAt.IsZero() {
		t.Fatalf("pause kept retry deadline: %+v", got)
	}
}
