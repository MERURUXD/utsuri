package danmaku

import (
	"bytes"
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
	"sync"
	"time"

	"utsuri/internal/domain"
)

const (
	service = "https://api.dandanplay.net"
	hashed  = 16 << 20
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

	mu      sync.Mutex
	blocked time.Time // the service's Retry-After, shared by all lookups
	writes  cacheWrites
}

// Episode is a comment library on a service.
type Episode struct {
	Service domain.DanmakuService
	ID      int64
	Work    int64 // the Bilibili season or dandanplay work, 0 if unknown
	Anime   string
	Title   string
	Shift   time.Duration // how much later comments appear in the matched file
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
	Work  int64   `json:"animeId"`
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
			list = append(list, Episode{Service: domain.Dandanplay, ID: m.ID, Work: max(0, m.Work), Anime: m.Anime, Title: m.Title, Shift: time.Duration(m.Shift * float64(time.Second))})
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
			ID       int64     `json:"animeId"`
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
				list = append(list, Episode{Service: domain.Dandanplay, ID: e.ID, Work: a.ID, Anime: a.Title, Title: e.Title})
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
	var list commentList
	at, err := c.call(ctx, http.MethodGet, "/api/v2/comment/"+strconv.FormatInt(id, 10), url.Values{"withRelated": {"true"}}, nil, refresh, &list)
	return list, at, err
}

// Decode before the cache accepts the response, including the mode and text
// checks shared with XML. A nonempty JSON array can still yield no comments.
type commentList []Comment

func (dst *commentList) UnmarshalJSON(data []byte) error {
	var v struct {
		Comments []struct {
			P string `json:"p"`
			M string `json:"m"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	var list []Comment
	for _, x := range v.Comments {
		if f := strings.Split(x.P, ","); len(f) >= 3 {
			if d, ok := parse(f[0], f[1], f[2], x.M); ok {
				list = append(list, d)
			}
		}
	}
	if len(list) == 0 {
		return errEmptyComments
	}
	*dst = order(list)
	return nil
}

func (c *Client) call(ctx context.Context, method, path string, q url.Values, body []byte, refresh bool, into any) (time.Time, error) {
	key := fmt.Sprintf("%s\n%s\n%s\n%s\n%s", c.base(), method, path, q.Encode(), body)
	store := cache{dir: c.Dir, now: c.now, writes: &c.writes}
	if reply, ok := into.(*bangumiReply); ok {
		// A stale negative mapping would turn an outage into permission
		// to try matching by file instead.
		store.allowStale = func() bool { return reply.show != nil }
	}
	return store.get(ctx, key, refresh, func() ([]byte, error) {
		return c.fetch(ctx, method, path, q, body)
	}, func(data []byte) error {
		var status struct {
			Success *bool  `json:"success"`
			Code    int    `json:"errorCode"`
			Message string `json:"errorMessage"`
		}
		err := json.Unmarshal(data, &status)
		if err == nil && (status.Code != 0 || (status.Success != nil && !*status.Success)) {
			err = fmt.Errorf("error %d: %s", status.Code, status.Message)
		}
		if err == nil {
			err = json.Unmarshal(data, into)
		}
		if err != nil {
			return domain.E(domain.CodeUnavailable, "dandanplay: response", err)
		}
		return nil
	})
}

func (c *Client) base() string {
	if c.Base != "" {
		return strings.TrimRight(c.Base, "/")
	}
	return service
}

func (c *Client) fetch(ctx context.Context, method, path string, q url.Values, body []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, failure("dandanplay", err)
	}
	c.mu.Lock()
	blocked := c.blocked
	c.mu.Unlock()
	if c.now().Before(blocked) {
		return nil, domain.E(domain.CodeUnavailable, "dandanplay", ErrLimited)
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
	h := httpClient(c.HTTP)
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
		return nil, failure("dandanplay", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(resp.Header.Get("X-Error-Message"))
		detail := resp.Status
		if msg != "" {
			detail += " " + msg
		}
		switch {
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden && isLimitMessage(msg):
			c.retryAfter(resp.Header.Get("Retry-After"))
			return nil, domain.E(domain.CodeUnavailable, "dandanplay", fmt.Errorf("%w: %s", ErrLimited, detail))
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			return nil, domain.E(domain.CodeUnavailable, "dandanplay", fmt.Errorf("%w: %s", ErrUnauthorized, detail))
		case resp.StatusCode == http.StatusNotFound:
			return nil, domain.E(domain.CodeNotFound, "dandanplay", errors.New(detail))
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

func (c *Client) retryAfter(value string) {
	now := c.now()
	until := now.Add(time.Minute)
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		until = now.Add(time.Duration(seconds) * time.Second)
	} else if t, err := http.ParseTime(value); err == nil && t.After(now) {
		until = t
	}
	c.mu.Lock()
	if until.After(c.blocked) {
		c.blocked = until
	}
	c.mu.Unlock()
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
