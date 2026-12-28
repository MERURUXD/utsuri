// Package artwork looks up public TMDB pictures without sending library data.
package artwork

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"utsuri/internal/domain"
)

const (
	stall    = 30 * time.Second // without a byte
	longest  = 10 * time.Minute // for the mapping on a slow line
	attempts = 3                // to connect
)

type Client struct {
	Transport      http.RoundTripper
	base           string
	slots, mapping chan struct{}
	mu             sync.Mutex
	resume         time.Time
}

func New(base string) *Client {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(base, "?#") || u.Path != "" && u.Path != "/" {
		return nil
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback())) {
		return nil
	}
	return &Client{base: strings.TrimSuffix(base, "/"), slots: make(chan struct{}, 3), mapping: make(chan struct{}, 1)}
}

func failure(err error) error {
	code := domain.CodeUnavailable
	var n net.Error
	if errors.Is(err, context.Canceled) {
		code = domain.CodeCanceled
	} else if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &n) && n.Timeout() {
		code = domain.CodeTimeout
	}
	return domain.E(code, "artwork", err)
}

func retryAfter(value string) time.Duration {
	d := time.Second
	if n, err := strconv.Atoi(value); err == nil {
		d = time.Duration(min(30, max(1, n))) * time.Second
	} else if t, err := http.ParseTime(value); err == nil {
		d = min(30*time.Second, max(time.Second, time.Until(t)))
	}
	return d
}

func (c *Client) get(ctx context.Context, address string, limit int64, release bool) ([]byte, error) {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return nil, failure(ctx.Err())
	}
	for {
		c.mu.Lock()
		wait := time.Until(c.resume)
		c.mu.Unlock()
		if wait <= 0 {
			break
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, failure(ctx.Err())
		}
	}
	// A slow line may need minutes for the mapping, so only silence is a failure.
	ctx, cancel := context.WithTimeout(ctx, longest)
	defer cancel()
	ctx, silent := context.WithCancelCause(ctx)
	defer silent(nil)
	quiet := time.AfterFunc(stall, func() { silent(context.DeadlineExceeded) })
	defer quiet.Stop()
	failed := func(err error) error {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		return failure(err)
	}
	client := http.Client{Transport: c.Transport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		host := strings.ToLower(r.URL.Hostname())
		if release && len(via) < 5 && r.URL.Scheme == "https" && r.URL.User == nil && (host == "github.com" || strings.HasSuffix(host, ".githubusercontent.com")) {
			return nil
		}
		return http.ErrUseLastResponse
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, failure(err)
	}
	req.Header.Set("User-Agent", "utsuri")
	resp, err := client.Do(req)
	for n := 1; err != nil && n < attempts && ctx.Err() == nil; n++ {
		select {
		case <-time.After(time.Duration(n) * 300 * time.Millisecond):
			resp, err = client.Do(req)
		case <-ctx.Done():
		}
	}
	if err != nil {
		return nil, failed(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		code := domain.CodeUnavailable
		switch resp.StatusCode {
		case 404:
			code = domain.CodeNotFound
		case 400:
			code = domain.CodeInvalidArgument
		case 429, 503:
			until := time.Now().Add(retryAfter(resp.Header.Get("Retry-After")))
			c.mu.Lock()
			if until.After(c.resume) {
				c.resume = until
			}
			c.mu.Unlock()
		}
		return nil, domain.E(code, "artwork", fmt.Errorf("HTTP status %d", resp.StatusCode))
	}
	if resp.ContentLength > limit {
		return nil, failure(nil)
	}
	data, err := io.ReadAll(io.LimitReader(heard{resp.Body, quiet}, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, failed(err)
	}
	return data, nil
}

// heard puts off the end of a transfer while it moves.
type heard struct {
	io.Reader
	quiet *time.Timer
}

func (h heard) Read(p []byte) (int, error) {
	n, err := h.Reader.Read(p)
	if n > 0 {
		h.quiet.Reset(stall)
	}
	return n, err
}

var picturePath = regexp.MustCompile(`^/[A-Za-z0-9_-]+\.(jpg|jpeg|png|webp)$`)

func PictureURL(path string) string {
	if !picturePath.MatchString(path) {
		return ""
	}
	return "https://image.tmdb.org/t/p/original" + path
}

func (c *Client) Work(ctx context.Context, kind string, id int) (string, []string, error) {
	if kind != "movie" && kind != "tv" || id <= 0 {
		return "", nil, domain.E(domain.CodeInvalidArgument, "work", nil)
	}
	data, err := c.get(ctx, fmt.Sprintf("%s/v1/%s/%d", c.base, kind, id), 2<<20, false)
	if err != nil {
		return "", nil, err
	}
	var answer struct {
		SchemaVersion    int
		Backdrops, Logos []struct{ Path string }
	}
	if json.Unmarshal(data, &answer) != nil || answer.SchemaVersion != 1 || answer.Backdrops == nil || answer.Logos == nil {
		return "", nil, failure(nil)
	}
	var backdrop string
	if len(answer.Backdrops) > 0 {
		backdrop = answer.Backdrops[0].Path
		if PictureURL(backdrop) == "" {
			return "", nil, failure(nil)
		}
	}
	var logos []string
	for _, l := range answer.Logos {
		if PictureURL(l.Path) == "" {
			return "", nil, failure(nil)
		}
		logos = append(logos, l.Path)
		if len(logos) == 3 {
			break
		}
	}
	return backdrop, logos, nil
}

func (c *Client) Season(ctx context.Context, id, n int) ([]domain.ArtEpisode, error) {
	if id <= 0 || n < 0 {
		return nil, domain.E(domain.CodeInvalidArgument, "season", nil)
	}
	data, err := c.get(ctx, fmt.Sprintf("%s/v1/tv/%d/season/%d", c.base, id, n), 4<<20, false)
	if err != nil {
		return nil, err
	}
	var answer struct {
		SchemaVersion int
		Episodes      []domain.ArtEpisode
	}
	if json.Unmarshal(data, &answer) != nil || answer.SchemaVersion != 1 || answer.Episodes == nil {
		return nil, failure(nil)
	}
	seen := map[int]bool{}
	for _, e := range answer.Episodes {
		if e.Number <= 0 || seen[e.Number] || e.Still != "" && PictureURL(e.Still) == "" {
			return nil, failure(nil)
		}
		seen[e.Number] = true
	}
	return answer.Episodes, nil
}
