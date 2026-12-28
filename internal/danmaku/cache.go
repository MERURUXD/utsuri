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
	"time"

	"utsuri/internal/domain"
)

const (
	// The services ask clients to reuse answers: hours for current shows, days
	// for old ones.
	freshFor = 12 * time.Hour
	keepFor  = 60 * 24 * time.Hour
)

// cache keeps answers in a directory, "" keeps none.
type cache struct {
	dir string
	now func() time.Time
}

// get answers from the cache when it can. A stale answer is better than none
// when the service cannot be reached. use must reject what is not an answer.
func (c cache) get(ctx context.Context, key string, refresh bool, fetch func() ([]byte, error), use func([]byte) error) (time.Time, error) {
	file := ""
	if c.dir != "" {
		sum := sha256.Sum256([]byte(key))
		file = filepath.Join(c.dir, hex.EncodeToString(sum[:])+".json.gz")
	}
	old, at := load(file)
	if age := c.now().Sub(at); old != nil && !refresh && age >= 0 && age < freshFor && use(old) == nil {
		return at, nil
	}
	data, err := fetch()
	if err == nil {
		if err = use(data); err == nil {
			now := c.now()
			c.save(file, data, now)
			return now, nil
		}
	}
	if old != nil && !refresh && ctx.Err() == nil && use(old) == nil {
		return at, nil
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
func (c cache) save(file string, data []byte, at time.Time) {
	if file == "" || os.MkdirAll(c.dir, 0700) != nil {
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
	if os.Chtimes(f.Name(), at, at) == nil && os.Rename(f.Name(), file) == nil {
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
