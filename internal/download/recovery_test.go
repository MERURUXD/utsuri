package download

import (
	"context"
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
