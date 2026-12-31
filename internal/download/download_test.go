package download

import (
	"bytes"
	"context"
	"crypto/sha1"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"golang.org/x/time/rate"
	"utsuri/internal/domain"
	"utsuri/internal/store/sqlite"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func options(t *testing.T) Options {
	dir := t.TempDir()
	db, err := sqlite.Open(t.Context(), filepath.Join(dir, "tasks.db"), sqlite.Options{Key: strings.ToLower})
	check(t, err)
	t.Cleanup(func() { check(t, db.Close()) })
	return Options{Logger: slog.Default(), Dir: dir, Store: db, loopback: listenLocal, Limits: domain.DownloadLimits{Active: 1}}
}

func manager(t *testing.T, o Options) *Manager {
	m, err := New(o)
	check(t, err)
	t.Cleanup(func() { check(t, m.Close()) })
	return m
}

func encode(t *testing.T, i metainfo.Info) []byte {
	data, err := bencode.Marshal(i)
	check(t, err)
	var b bytes.Buffer
	mi := metainfo.MetaInfo{InfoBytes: data}
	check(t, mi.Write(&b))
	return b.Bytes()
}

func info(name string, data []byte) metainfo.Info {
	i := metainfo.Info{Name: name, Length: int64(len(data)), PieceLength: 16384}
	for len(data) > 0 {
		n := min(len(data), 16384)
		h := sha1.Sum(data[:n])
		i.Pieces = append(i.Pieces, h[:]...)
		data = data[n:]
	}
	return i
}

func add(t *testing.T, m *Manager, folder string, i metainfo.Info) domain.Download {
	t.Helper()
	d, err := m.Add(t.Context(), domain.DownloadRequest{Folder: folder, Torrent: encode(t, i)})
	check(t, err)
	return d
}

func wait(t *testing.T, m *Manager, h string, want domain.DownloadState) domain.Download {
	t.Helper()
	changed := make(chan struct{}, 1)
	defer m.Subscribe(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})()
	timer := time.NewTimer(12 * time.Second)
	defer timer.Stop()
	for {
		for _, d := range m.List() {
			if d.Hash != h {
				continue
			}
			if d.State == want {
				return d
			}
			if d.State == domain.DownloadFailed {
				t.Fatalf("wanted %s, got %+v", want, d)
			}
		}
		select {
		case <-changed:
		case <-timer.C:
			t.Fatalf("waiting for %s: %+v", want, m.List())
		}
	}
}

func client(m *Manager) (*torrent.Client, *torrent.Torrent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.tasks) == 0 {
		return m.client, nil
	}
	return m.client, m.tasks[0].torrent
}

func contents(t *testing.T, name string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(name)
	check(t, err)
	if !bytes.Equal(got, want) {
		t.Fatal("wrong contents", name)
	}
}
func missing(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); !os.IsNotExist(err) {
		t.Fatal("expected absent", name, err)
	}
}

func TestTransfer(t *testing.T) {
	ctx := t.Context()
	src, dst := t.TempDir(), t.TempDir()
	a, b := []byte("first"), bytes.Repeat([]byte("episode"), 20000)
	i := info("season", bytes.Join([][]byte{a, b}, nil))
	i.Length = 0
	i.Files = []metainfo.FileInfo{{Path: []string{"a.mkv"}, Length: int64(len(a))}, {Path: []string{"b.mkv"}, Length: int64(len(b))}}
	for _, dir := range []string{src, dst} {
		check(t, os.Mkdir(filepath.Join(dir, "season"), 0755))
		check(t, os.WriteFile(filepath.Join(dir, "season", "a.mkv"), a, 0644))
	}
	check(t, os.WriteFile(filepath.Join(src, "season", "b.mkv"), b, 0644))
	seedOpt := options(t)
	seedOpt.Limits.Seed = true
	seed := manager(t, seedOpt)
	h := add(t, seed, src, i).Hash
	wait(t, seed, h, domain.DownloadDone)
	sc, _ := client(seed)
	o := options(t)
	m := manager(t, o)
	d, err := m.Add(ctx, domain.DownloadRequest{Magnet: "magnet:?xt=urn:btih:" + h, Folder: dst})
	check(t, err)
	wait(t, m, d.Hash, domain.DownloadFetching)
	_, tr := client(m)
	tr.DisallowDataDownload()
	tr.AddClientPeer(sc)
	wait(t, m, h, domain.DownloadRunning)
	check(t, m.Close())
	// Emulate an interrupted first piece. The existing file supplies its prefix.
	part := filepath.Join(dst, "season", "b.mkv.part")
	check(t, os.WriteFile(part, b[:16384-len(a)], 0644))
	m = manager(t, o)
	resumed := wait(t, m, h, domain.DownloadRunning)
	if resumed.Done != 16384 {
		t.Fatalf("lost progress: %+v", resumed)
	}
	_, tr = client(m)
	tr.AddClientPeer(sc)
	done := wait(t, m, h, domain.DownloadDone)
	if done.DoneAt.IsZero() || done.Done != done.Size || done.Title != "season" || len(done.Files) != 2 {
		t.Fatal(done)
	}
	contents(t, filepath.Join(dst, done.Files[1]), b)
	if c, _ := client(m); c != nil {
		t.Fatal("still listening")
	}
	check(t, m.MarkImported(ctx, done))
	check(t, m.Close())
	m = manager(t, o)
	if !m.List()[0].Imported {
		t.Fatal("lost import")
	}
	m.SetLimits(domain.DownloadLimits{Seed: true, Upload: 1024})
	_, tr = client(m)
	if tr == nil || m.upload.Limit() != 1024 {
		t.Fatal("no seed")
	}
	select {
	case <-tr.Complete().On():
	case <-time.After(5 * time.Second):
		t.Fatal("seed did not verify")
	}
	m.SetLimits(domain.DownloadLimits{})
	if c, _ := client(m); c != nil || m.upload.Limit() != rate.Inf {
		t.Fatal("did not stop seeding")
	}
	check(t, m.Remove(ctx, h, true))
	contents(t, filepath.Join(dst, "season", "a.mkv"), a)
	missing(t, filepath.Join(dst, "season", "b.mkv"))
	check(t, seed.Remove(ctx, h, true))
	contents(t, filepath.Join(src, "season", "b.mkv"), b)
}

func TestQueue(t *testing.T) {
	ctx := t.Context()
	var seconds atomic.Int64
	o := options(t)
	o.Clock = func() time.Time { return time.Unix(seconds.Load(), 0) }
	m := manager(t, o)
	dir := t.TempDir()
	d, err := m.Add(ctx, domain.DownloadRequest{Folder: dir, Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("1", 40)})
	check(t, err)
	wait(t, m, d.Hash, domain.DownloadFetching)
	a := add(t, m, dir, info("a", []byte("a")))
	b := add(t, m, dir, info("b", []byte("b")))
	if list := m.List(); list[0].Hash != b.Hash || list[1].State != domain.DownloadQueued {
		t.Fatal(list)
	}
	seconds.Store(181)
	m.signal()
	if wait(t, m, d.Hash, domain.DownloadFailed).Code != domain.CodeTimeout {
		t.Fatal("missing timeout")
	}
	wait(t, m, a.Hash, domain.DownloadRunning)
	if m.List()[0].State != domain.DownloadQueued {
		t.Fatal(m.List())
	}
	m.SetLimits(domain.DownloadLimits{Active: 2})
	wait(t, m, b.Hash, domain.DownloadRunning)
	check(t, m.Pause(ctx, a.Hash))
	check(t, m.Close())
	m = manager(t, o)
	wait(t, m, b.Hash, domain.DownloadRunning)
	if m.List()[1].State != domain.DownloadPaused {
		t.Fatal(m.List())
	}
	check(t, m.Remove(ctx, b.Hash, false))
	missing(t, filepath.Join(dir, "b.part"))
	check(t, m.Resume(ctx, a.Hash))
	wait(t, m, a.Hash, domain.DownloadRunning)
	check(t, m.Remove(ctx, a.Hash, true))
	missing(t, filepath.Join(dir, "a.part"))
}

func TestRejectMetadata(t *testing.T) {
	m := manager(t, options(t))
	dir := t.TempDir()
	reject := func(data []byte, magnet string) {
		t.Helper()
		_, err := m.Add(t.Context(), domain.DownloadRequest{Folder: dir, Torrent: data, Magnet: magnet})
		if domain.CodeOf(err) != domain.CodeInvalidArgument {
			t.Fatalf("accepted invalid input: %v", err)
		}
	}
	reject([]byte("garbage"), "")
	reject(nil, "magnet:?xt=urn:btmh:1220"+strings.Repeat("a", 64))
	reject([]byte{1}, "magnet:?xt=urn:btih:"+strings.Repeat("a", 40))
	for _, name := range []string{"..", ".", "/tmp", "a/b", "a\\b", "C:foo", "NUL.txt", "con ", "COM1", "x.", "file.part", "x\x00y"} {
		i := info(name, []byte("z"))
		reject(encode(t, i), "")
		i.Name = "series"
		i.Length = 0
		i.Files = []metainfo.FileInfo{{Length: 1, Path: []string{name}}}
		reject(encode(t, i), "")
	}
	i := info("x", []byte("a"))
	i.PieceLength = 0
	reject(encode(t, i), "")
	if c, _ := client(m); c != nil {
		t.Fatal("opened a client")
	}
}

func TestConflict(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	m := manager(t, options(t))
	i := info("ep.mkv", []byte("abc"))
	final := filepath.Join(dir, i.Name)
	for _, test := range []struct{ name, body string }{{final, "bad"}, {final, "different"}, {final + ".part", "foreign"}} {
		check(t, os.WriteFile(test.name, []byte(test.body), 0644))
		d := add(t, m, dir, i)
		if got := wait(t, m, d.Hash, domain.DownloadFailed); got.Code != domain.CodeConflict {
			t.Fatal(got)
		}
		contents(t, test.name, []byte(test.body))
		check(t, os.Remove(test.name))
	}
	check(t, os.WriteFile(final, []byte("abc"), 0644))
	d := add(t, m, dir, i)
	wait(t, m, d.Hash, domain.DownloadDone)
	_, err := m.Add(ctx, domain.DownloadRequest{Folder: dir, Torrent: encode(t, i)})
	if domain.CodeOf(err) != domain.CodeConflict {
		t.Fatal(err)
	}
	d.Files[0] = "bad"
	m.List()[0].Files[0] = "bad"
	if m.List()[0].Files[0] != i.Name {
		t.Fatal("shared files")
	}
	check(t, m.Remove(ctx, d.Hash, true))
	contents(t, final, []byte("abc"))
}

func TestFolderBoundaries(t *testing.T) {
	ctx := t.Context()
	m := manager(t, options(t))
	dir := t.TempDir()
	i := info("ep", []byte("abc"))
	d := add(t, m, filepath.Join(dir, "missing", "series"), i)
	if wait(t, m, d.Hash, domain.DownloadFailed).Code != domain.CodeUnavailable {
		t.Fatal(m.List())
	}
	missing(t, filepath.Join(dir, "missing"))
	folder := filepath.Join(dir, "series")
	d = add(t, m, folder, i)
	wait(t, m, d.Hash, domain.DownloadRunning)
	check(t, m.Pause(ctx, d.Hash))
	check(t, os.Rename(folder, folder+".gone"))
	check(t, m.Resume(ctx, d.Hash))
	if wait(t, m, d.Hash, domain.DownloadFailed).Code != domain.CodeUnavailable {
		t.Fatal(m.List())
	}
	missing(t, folder)
	outside := t.TempDir()
	check(t, os.Symlink(outside, filepath.Join(dir, "link")))
	i.Name = "link"
	i.Length = 0
	i.Files = []metainfo.FileInfo{{Length: 3, Path: []string{"ep"}}}
	d = add(t, m, dir, i)
	wait(t, m, d.Hash, domain.DownloadFailed)
	missing(t, filepath.Join(outside, "ep.part"))
	check(t, m.Remove(ctx, d.Hash, true))
}

func TestRemoveOwnership(t *testing.T) {
	ctx := t.Context()
	for _, mode := range []string{"keep", "delete", "replaced", "unfinished"} {
		t.Run(mode, func(t *testing.T) {
			m := manager(t, options(t))
			folder := filepath.Join(t.TempDir(), "created")
			data := []byte("video")
			i := info("episode", data)
			d := add(t, m, folder, i)
			wait(t, m, d.Hash, domain.DownloadRunning)
			check(t, m.Pause(ctx, d.Hash))
			path := filepath.Join(folder, i.Name)
			if mode == "unfinished" {
				check(t, m.Remove(ctx, d.Hash, false))
				missing(t, folder)
				return
			}
			check(t, os.WriteFile(path+".part", data, 0644))
			check(t, m.Resume(ctx, d.Hash))
			wait(t, m, d.Hash, domain.DownloadDone)
			if mode == "replaced" {
				check(t, os.Rename(path, path+".old"))
				data = []byte("other")
				check(t, os.WriteFile(path, data, 0644))
			}
			check(t, m.Remove(ctx, d.Hash, mode != "keep"))
			if mode == "delete" {
				missing(t, folder)
			} else {
				contents(t, path, data)
			}
		})
	}
}

func TestSubscribeClose(t *testing.T) {
	m := manager(t, options(t))
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	cancel := m.Subscribe(func() {
		if calls.Add(1) == 1 {
			_ = m.List()
			close(entered)
			<-release
		}
	})
	add(t, m, t.TempDir(), info("a", []byte("test")))
	<-entered
	m.mu.Lock()
	var stopped <-chan struct{}
	for s := range m.subs {
		stopped = s.stop
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(cancel)
		wg.Go(func() { m.Subscribe(func() { _ = m.List() })() })
		wg.Go(func() {
			if err := m.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	<-stopped
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}

func TestSingleFileTransfer(t *testing.T) {
	ctx := t.Context()
	data := bytes.Repeat([]byte("video"), 16384)
	i := info("episode.mkv", data)
	dir := t.TempDir()
	check(t, os.WriteFile(filepath.Join(dir, i.Name), data, 0644))
	o := options(t)
	o.Limits.Seed = true
	seed := manager(t, o)
	h := add(t, seed, dir, i).Hash
	wait(t, seed, h, domain.DownloadDone)
	sc, _ := client(seed)

	dst := t.TempDir()
	m := manager(t, options(t))
	add(t, m, dst, i)
	wait(t, m, h, domain.DownloadRunning)
	final := filepath.Join(dst, i.Name)
	missing(t, final)
	_, tr := client(m)
	tr.AddClientPeer(sc)
	wait(t, m, h, domain.DownloadDone)
	missing(t, final+".part")
	check(t, m.Remove(ctx, h, false))
	contents(t, final, data)
}

func TestLateConflict(t *testing.T) {
	ctx := t.Context()
	m := manager(t, options(t))
	dir := t.TempDir()
	i := info("a", []byte("abc"))
	d := add(t, m, dir, i)
	wait(t, m, d.Hash, domain.DownloadRunning)
	final := filepath.Join(dir, "a")
	check(t, os.WriteFile(final, []byte("new"), 0644))
	m.mu.Lock()
	disk := m.tasks[0].disk
	m.mu.Unlock()
	p := piece{disk, i.Piece(0)}
	_, err := p.WriteAt([]byte("abc"), 0)
	check(t, err)
	if err = disk.finish(); domain.CodeOf(diskError(err)) != domain.CodeConflict {
		t.Fatal(err)
	}
	check(t, m.Remove(ctx, d.Hash, true))
	missing(t, final+".part")
	contents(t, final, []byte("new"))
}

func TestReplacedPart(t *testing.T) {
	ctx := t.Context()
	m := manager(t, options(t))
	dir := t.TempDir()
	i := info("a", []byte("abc"))
	d := add(t, m, dir, i)
	wait(t, m, d.Hash, domain.DownloadRunning)
	path := filepath.Join(dir, "a.part")
	check(t, os.Rename(path, path+".old"))
	check(t, os.WriteFile(path, []byte("new"), 0644))
	m.mu.Lock()
	disk := m.tasks[0].disk
	m.mu.Unlock()
	p := piece{disk, i.Piece(0)}
	if _, err := p.WriteAt([]byte("abc"), 0); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatal(err)
	}
	wait(t, m, d.Hash, domain.DownloadFailed)
	check(t, m.Remove(ctx, d.Hash, true))
	contents(t, path, []byte("new"))
}

func TestRemoveChecking(t *testing.T) {
	// Hold the save of the checking state so Remove races the initial check.
	o := options(t)
	gate := &checkingStore{Store: o.Store, entered: make(chan struct{}), release: make(chan struct{})}
	o.Store = gate
	m := manager(t, o)
	defer gate.unblock()
	dir := t.TempDir()
	data := bytes.Repeat([]byte("x"), 2<<20)
	path := filepath.Join(dir, "a")
	check(t, os.WriteFile(path, data, 0644))
	d := add(t, m, dir, info("a", data))
	select {
	case <-gate.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no check started")
	}
	if len(m.List()) != 1 {
		t.Fatal("missing task")
	}
	gate.unblock()
	check(t, m.Remove(t.Context(), d.Hash, true))
	contents(t, path, data)
}

type checkingStore struct {
	Store
	entered, release chan struct{}
	once             sync.Once
}

func (g *checkingStore) unblock() {
	select {
	case <-g.release:
	default:
		close(g.release)
	}
}

func (g *checkingStore) SaveDownload(ctx context.Context, h string, b []byte) error {
	if bytes.Contains(b, []byte(`"State":"checking"`)) {
		g.once.Do(func() { close(g.entered); <-g.release })
	}
	return g.Store.SaveDownload(ctx, h, b)
}
