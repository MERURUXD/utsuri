package danmaku

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"utsuri/internal/domain"
)

const (
	service = "https://api.dandanplay.net"
	// The service asks clients to reuse answers: hours for current shows, days
	// for old ones.
	freshFor = 12 * time.Hour
	keepFor  = 60 * 24 * time.Hour
	hashed   = 16 << 20
)

var (
	// ErrUnauthorized reports that the service rejected the app credentials.
	ErrUnauthorized = errors.New("credentials rejected")
	// ErrLimited reports that the service rate-limited the app.
	ErrLimited = errors.New("rate limited")
)

// Client talks to the dandanplay open network. AppID and Secret are issued at
// https://doc.dandanplay.com/open/ and must not be committed or logged.
type Client struct {
	AppID, Secret string
	Dir           string           // response cache, "" disables it
	Base          string           // defaults to the public service
	HTTP          *http.Client     // defaults to a client with a timeout
	Now           func() time.Time // defaults to time.Now
}

// Episode is a comment library on the service.
type Episode struct {
	ID    int64
	Anime string
	Title string
	Shift time.Duration // how much later comments appear in the matched file
}

// File identifies a video. Its name, size, length and a hash of its first
// 16 MiB are all the service receives.
type File struct {
	Path     string
	Duration time.Duration
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

type episode struct {
	ID    int64   `json:"episodeId"`
	Anime string  `json:"animeTitle"`
	Title string  `json:"episodeTitle"`
	Shift float64 `json:"shift"`
}

// Match looks a file up. exact is true only when the service knows this very
// file; otherwise the episodes are guesses for the user to choose from.
func (c *Client) Match(ctx context.Context, f File, refresh bool) (list []Episode, exact bool, err error) {
	hash, size, err := head(f.Path)
	if err != nil {
		return nil, false, err
	}
	name := filepath.Base(f.Path)
	body, err := json.Marshal(map[string]any{
		"fileName":      strings.TrimSuffix(name, filepath.Ext(name)),
		"fileHash":      hash,
		"fileSize":      size,
		"videoDuration": int(f.Duration.Seconds()),
		"matchMode":     "hashAndFileName",
	})
	if err != nil {
		return nil, false, domain.E(domain.CodeInternal, "danmaku: match", err)
	}
	var v struct {
		Exact   bool      `json:"isMatched"`
		Matches []episode `json:"matches"`
	}
	if _, err = c.call(ctx, http.MethodPost, "/api/v2/match", nil, body, refresh, &v); err != nil {
		return nil, false, err
	}
	for _, m := range v.Matches {
		if m.ID > 0 {
			list = append(list, Episode{m.ID, m.Anime, m.Title, time.Duration(m.Shift * float64(time.Second))})
		}
	}
	return list, v.Exact && len(list) == 1, nil
}

func head(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, domain.E(domain.CodeUnavailable, "danmaku: open video", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = errors.New("not a regular file")
	}
	h := md5.New()
	if err == nil {
		_, err = io.Copy(h, io.LimitReader(f, hashed))
	}
	if err != nil {
		return "", 0, domain.E(domain.CodeUnavailable, "danmaku: read video", err)
	}
	return hex.EncodeToString(h.Sum(nil)), st.Size(), nil
}

// Search finds episodes by title. number may be "" or an episode number.
func (c *Client) Search(ctx context.Context, title, number string) ([]Episode, error) {
	if title = strings.TrimSpace(title); len([]rune(title)) < 2 {
		return nil, domain.E(domain.CodeInvalidArgument, "danmaku: title too short", nil)
	}
	q := url.Values{"anime": {title}}
	if number != "" {
		q.Set("episode", number)
	}
	var v struct {
		Animes []struct {
			Title    string    `json:"animeTitle"`
			Episodes []episode `json:"episodes"`
		} `json:"animes"`
	}
	if _, err := c.call(ctx, http.MethodGet, "/api/v2/search/episodes", q, nil, false, &v); err != nil {
		return nil, err
	}
	var list []Episode
	for _, a := range v.Animes {
		for _, e := range a.Episodes {
			if e.ID > 0 {
				list = append(list, Episode{ID: e.ID, Anime: a.Title, Title: e.Title})
			}
		}
	}
	return list, nil
}

// Comments returns the comments of an episode, including those the service
// collected from other sites, and when they were fetched.
func (c *Client) Comments(ctx context.Context, id int64, refresh bool) ([]Comment, time.Time, error) {
	if id <= 0 {
		return nil, time.Time{}, domain.E(domain.CodeInvalidArgument, "danmaku: episode id", nil)
	}
	var v struct {
		Comments []struct {
			P string `json:"p"`
			M string `json:"m"`
		} `json:"comments"`
	}
	at, err := c.call(ctx, http.MethodGet, "/api/v2/comment/"+strconv.FormatInt(id, 10), url.Values{"withRelated": {"true"}}, nil, refresh, &v)
	if err != nil {
		return nil, at, err
	}
	var list []Comment
	for _, x := range v.Comments {
		if f := strings.Split(x.P, ","); len(f) >= 3 {
			if d, ok := parse(f[0], f[1], f[2], x.M); ok {
				list = append(list, d)
			}
		}
	}
	return order(list), at, nil
}

// call answers from the cache when it can. A stale answer is better than none
// when the service cannot be reached.
func (c *Client) call(ctx context.Context, method, path string, q url.Values, body []byte, refresh bool, into any) (time.Time, error) {
	key := sha256.Sum256(fmt.Appendf(nil, "%s\n%s\n%s\n%s\n%s", c.base(), method, path, q.Encode(), body))
	file := ""
	if c.Dir != "" {
		file = filepath.Join(c.Dir, hex.EncodeToString(key[:])+".json.gz")
	}
	old, at := load(file)
	if age := c.now().Sub(at); old != nil && !refresh && age >= 0 && age < freshFor && json.Unmarshal(old, into) == nil {
		return at, nil
	}
	data, err := c.fetch(ctx, method, path, q, body)
	if err == nil {
		var status struct {
			Success *bool  `json:"success"`
			Code    int    `json:"errorCode"`
			Message string `json:"errorMessage"`
		}
		if err = json.Unmarshal(data, &status); err == nil && (status.Code != 0 || (status.Success != nil && !*status.Success)) {
			err = fmt.Errorf("error %d: %s", status.Code, status.Message)
		}
		if err == nil {
			err = json.Unmarshal(data, into)
		}
		if err == nil {
			now := c.now()
			c.save(file, data, now)
			return now, nil
		}
		err = domain.E(domain.CodeUnavailable, "dandanplay: response", err)
	}
	if old != nil && !refresh && ctx.Err() == nil && json.Unmarshal(old, into) == nil {
		return at, nil
	}
	return time.Time{}, err
}

func (c *Client) base() string {
	if c.Base != "" {
		return strings.TrimRight(c.Base, "/")
	}
	return service
}

func (c *Client) fetch(ctx context.Context, method, path string, q url.Values, body []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		code := domain.CodeCanceled
		if errors.Is(err, context.DeadlineExceeded) {
			code = domain.CodeTimeout
		}
		return nil, domain.E(code, "dandanplay", err)
	}
	address := c.base() + path
	if len(q) > 0 {
		address += "?" + q.Encode()
	}
	var reqBody io.Reader
	if body != nil {
		reqBody = bytes.NewReader(body)
	}
	r, err := http.NewRequestWithContext(ctx, method, address, reqBody)
	if err != nil {
		return nil, domain.E(domain.CodeInvalidArgument, "dandanplay", err)
	}
	stamp := strconv.FormatInt(c.now().Unix(), 10)
	sum := sha256.Sum256([]byte(c.AppID + stamp + path + c.Secret))
	r.Header.Set("X-AppId", c.AppID)
	r.Header.Set("X-Timestamp", stamp)
	r.Header.Set("X-Signature", base64.StdEncoding.EncodeToString(sum[:]))
	r.Header.Set("Accept", "application/json")
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	h := http.Client{Timeout: 30 * time.Second}
	if c.HTTP != nil {
		h = *c.HTTP
	}
	// Comments are served by a redirect to another host, and Go forwards custom
	// headers there. The signature is nobody else's business.
	h.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if next.URL.Scheme != "https" && via[0].URL.Scheme == "https" {
			return errors.New("redirect to an insecure address")
		}
		if next.URL.Host != via[0].URL.Host {
			for _, name := range []string{"X-AppId", "X-Timestamp", "X-Signature"} {
				next.Header.Del(name)
			}
		}
		return nil
	}
	resp, err := h.Do(r)
	if err != nil {
		code := domain.CodeUnavailable
		var timeout interface{ Timeout() bool }
		if errors.Is(err, context.Canceled) {
			code = domain.CodeCanceled
		} else if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
			code = domain.CodeTimeout
		}
		return nil, domain.E(code, "dandanplay", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(resp.Header.Get("X-Error-Message"))
		detail := resp.Status
		if msg != "" {
			detail += " " + msg
		}
		switch resp.StatusCode {
		case http.StatusTooManyRequests:
			return nil, domain.E(domain.CodeUnavailable, "dandanplay", fmt.Errorf("%w: %s", ErrLimited, detail))
		case http.StatusUnauthorized:
			return nil, domain.E(domain.CodeUnavailable, "dandanplay", fmt.Errorf("%w: %s", ErrUnauthorized, detail))
		case http.StatusForbidden:
			if isLimitMessage(msg) {
				return nil, domain.E(domain.CodeUnavailable, "dandanplay", fmt.Errorf("%w: %s", ErrLimited, detail))
			}
			return nil, domain.E(domain.CodeUnavailable, "dandanplay", fmt.Errorf("%w: %s", ErrUnauthorized, detail))
		default:
			return nil, domain.E(domain.CodeUnavailable, "dandanplay", errors.New(detail))
		}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err == nil && len(data) > maxBytes {
		err = errors.New("response too large")
	}
	if err != nil {
		return nil, domain.E(domain.CodeUnavailable, "dandanplay: read", err)
	}
	return data, nil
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
func (c *Client) save(file string, data []byte, at time.Time) {
	if file == "" || os.MkdirAll(c.Dir, 0700) != nil {
		return
	}
	f, err := os.CreateTemp(c.Dir, "*.tmp")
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

func isLimitMessage(msg string) bool {
	low := strings.ToLower(msg)
	for _, s := range []string{"limit", "quota", "too many", "rate"} {
		if strings.Contains(low, s) {
			return true
		}
	}
	return false
}

func (c *Client) prune() {
	old, _ := filepath.Glob(filepath.Join(c.Dir, "*.json.gz"))
	for _, path := range old {
		if st, err := os.Stat(path); err == nil && c.now().Sub(st.ModTime()) > keepFor {
			os.Remove(path)
		}
	}
}
