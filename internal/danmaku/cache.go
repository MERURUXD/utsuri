package danmaku

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"utsuri/internal/domain"
)

const (
	// The services ask clients to reuse answers: hours for current shows, days
	// for old ones.
	freshFor = 12 * time.Hour
	keepFor  = 60 * 24 * time.Hour
)

// An empty comment feed is a valid answer, but cannot replace usable comments.
var errEmptyComments = errors.New("no usable comments")

// cache keeps answers in a directory, "" keeps none.
type cache struct {
	dir        string
	now        func() time.Time
	writes     *cacheWrites
	allowStale func() bool
}

// Only overlapping requests need ordering. A failed refresh must not
// disqualify an earlier answer that is still on its way.
type cacheWrites struct {
	mu     sync.Mutex
	active map[string]*writeOrder
}

type writeOrder struct {
	started, finished, saved uint64
}

func (w *cacheWrites) begin(file string) uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.active == nil {
		w.active = make(map[string]*writeOrder)
	}
	order := w.active[file]
	if order == nil {
		order = new(writeOrder)
		w.active[file] = order
	}
	order.started++
	return order.started
}

func (w *cacheWrites) superseded(file string, seq uint64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return seq < w.active[file].saved
}

func (w *cacheWrites) end(file string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	order := w.active[file]
	order.finished++
	if order.finished == order.started {
		delete(w.active, file)
	}
}

// get answers from the cache when it can. A stale answer is better than none
// when the service cannot be reached. use must reject what is not an answer.
func (c cache) get(ctx context.Context, key string, refresh bool, fetch func() ([]byte, error), use func([]byte) error) (time.Time, error) {
	if err := ctx.Err(); err != nil {
		return time.Time{}, failure("danmaku", err)
	}
	file := ""
	if c.dir != "" {
		sum := sha256.Sum256([]byte(key))
		file = filepath.Join(c.dir, hex.EncodeToString(sum[:])+".json.gz")
	}
	var old []byte
	var at time.Time
	if !refresh {
		old, at = load(file)
		if age := c.now().Sub(at); old != nil && age >= 0 && age < freshFor && use(old) == nil {
			return at, nil
		}
	}
	var seq uint64
	if file != "" {
		seq = c.writes.begin(file)
		defer c.writes.end(file)
	}
	data, err := fetch()
	if err == nil {
		err = use(data)
	}
	if ctx.Err() != nil {
		return time.Time{}, failure("danmaku", ctx.Err())
	}
	if err == nil {
		now := c.now()
		c.save(ctx, file, data, now, seq)
		return now, nil
	}
	// A removed feed can have a new ID. Let the caller recheck its mapping
	// instead of hiding an explicit not-found response behind stale comments.
	if old != nil && domain.CodeOf(err) != domain.CodeNotFound && use(old) == nil {
		if c.allowStale == nil || c.allowStale() {
			return at, nil
		}
	}
	if errors.Is(err, errEmptyComments) {
		return c.now(), nil
	}
	return time.Time{}, err
}

func load(file string) ([]byte, time.Time) {
	if file == "" {
		return nil, time.Time{}
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, time.Time{}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, time.Time{}
	}
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, time.Time{}
	}
	data, err := io.ReadAll(io.LimitReader(z, maxBytes))
	if err != nil {
		return nil, time.Time{}
	}
	return data, st.ModTime()
}

// save is best effort: without a cache everything still works. The rename keeps
// a half-written answer from ever being read.
func (c cache) save(ctx context.Context, file string, data []byte, at time.Time, seq uint64) {
	if file == "" || c.writes.superseded(file, seq) || os.MkdirAll(c.dir, 0700) != nil {
		return
	}
	f, err := os.CreateTemp(c.dir, "*.tmp")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	z := gzip.NewWriter(f)
	_, err = z.Write(data)
	if err = errors.Join(err, z.Close(), f.Close()); err != nil {
		return
	}
	if os.Chtimes(f.Name(), at, at) != nil {
		return
	}
	// A newer answer may have been saved while we compressed this one.
	c.writes.mu.Lock()
	order := c.writes.active[file]
	saved := seq > order.saved && ctx.Err() == nil && os.Rename(f.Name(), file) == nil
	if saved {
		order.saved = seq
	}
	c.writes.mu.Unlock()
	if saved {
		c.prune()
	}
}

func (c cache) prune() {
	old, _ := filepath.Glob(filepath.Join(c.dir, "*.json.gz"))
	for _, path := range old {
		if st, err := os.Stat(path); err == nil && c.now().Sub(st.ModTime()) > keepFor {
			os.Remove(path)
		}
	}
}

// failure tells apart why a request got no answer.
func failure(op string, err error) error {
	code := domain.CodeUnavailable
	var timeout interface{ Timeout() bool }
	if errors.Is(err, context.Canceled) {
		code = domain.CodeCanceled
	} else if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		code = domain.CodeTimeout
	}
	return domain.E(code, op, err)
}

func httpClient(c *http.Client) http.Client {
	if c != nil {
		return *c
	}
	return http.Client{Timeout: 30 * time.Second}
}
