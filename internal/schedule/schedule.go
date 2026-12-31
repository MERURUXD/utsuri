// Package schedule fetches and caches the weekly broadcast schedule from Bangumi.
// Requests are strictly opt-in: nothing starts on its own until Fetch is called.
package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"utsuri/internal/domain"
)

const (
	defaultBaseURL = "https://api.bgm.tv"
	calendarPath   = "/calendar"
	cacheFileName  = "schedule.json"
	maxBodyBytes   = 8 << 20
	defaultTimeout = 15 * time.Second
	userAgent      = "utsuri"
)

// Entry is one broadcast item in the weekly schedule.
type Entry struct {
	ID       int          `json:"id"`
	Title    string       `json:"title"`
	Original string       `json:"original"`
	AirDate  time.Time    `json:"air_date"`
	Weekday  time.Weekday `json:"weekday"`
	URL      string       `json:"url"`
	Cover    string       `json:"cover,omitempty"` // address of the picture
	// What people on Bangumi say: a score from 0 to 10 with the number of
	// votes behind it, and how many are watching. All are 0 when not given.
	Score float64 `json:"score,omitempty"`
	Votes int     `json:"votes,omitempty"`
	Doing int     `json:"doing,omitempty"`
}

// format counts the changes to what a Week holds.
const format = 3

// Week holds entries grouped by time.Weekday (Sunday = 0).
type Week struct {
	Days      [7][]Entry `json:"days"`
	FetchedAt time.Time  `json:"fetched_at"`
	Format    int        `json:"format"`
}

// Complete reports whether the week has all an Entry can hold. One cached by
// an older version does not, and is worth fetching again.
func (w Week) Complete() bool { return w.Format >= format }

// Client fetches and caches Bangumi's broadcast calendar.
type Client struct {
	dir     string
	http    *http.Client
	baseURL string
	now     func() time.Time
	cacheMu sync.Mutex
}

// New returns a Client that caches in dir. A nil http.Client uses a 15 s timeout.
// New never initiates network requests.
func New(dir string, client *http.Client) *Client {
	var hc http.Client
	if client == nil {
		hc = http.Client{Timeout: defaultTimeout}
	} else {
		// Copy the client so privacy overrides never mutate the caller's instance.
		hc = *client
		hc.Jar = nil
	}
	origCheck := hc.CheckRedirect
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		req.Header.Del("Referer")
		req.Header.Del("Cookie")
		req.Header.Set("User-Agent", userAgent)
		if origCheck != nil {
			return origCheck(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &Client{
		dir:     dir,
		http:    &hc,
		baseURL: defaultBaseURL,
		now:     time.Now,
	}
}

// Cached reads the local cache file without making any network request.
// Missing or corrupt cache files report false.
func (c *Client) Cached() (Week, bool) {
	if c.dir == "" {
		return Week{}, false
	}
	data, err := os.ReadFile(c.cachePath())
	if err != nil {
		return Week{}, false
	}
	var week Week
	if err := json.Unmarshal(data, &week); err != nil {
		return Week{}, false
	}
	// Reject empty objects or literal "null" that lack a real fetch timestamp.
	if week.FetchedAt.IsZero() {
		return Week{}, false
	}
	return week, true
}

// Fetch retrieves the weekly calendar from Bangumi and writes the cache atomically.
func (c *Client) Fetch(ctx context.Context) (Week, error) {
	const op = "schedule: fetch"

	endpoint := strings.TrimRight(c.baseURL, "/") + calendarPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Week{}, domain.E(domain.CodeInvalidArgument, op, fmt.Errorf("build request: %w", err))
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := c.http.Do(req)
	if err != nil {
		return Week{}, classifyError(ctx, op, "request calendar", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return Week{}, domain.E(domain.CodeUnavailable, op, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode))
	}

	// Read one byte past the cap to detect truncation rather than silently clipping JSON.
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return Week{}, classifyError(ctx, op, "read calendar", err)
	}
	if len(body) > maxBodyBytes {
		return Week{}, domain.E(domain.CodeUnavailable, op, fmt.Errorf("response exceeds %d bytes", maxBodyBytes))
	}

	week, err := parseCalendar(body, c.now().UTC())
	if err != nil {
		return Week{}, domain.E(domain.CodeUnavailable, op, fmt.Errorf("decode calendar: %w", err))
	}

	if c.dir != "" {
		if err := c.writeCache(ctx, week); err != nil {
			if ctx.Err() != nil {
				return Week{}, classifyError(ctx, op, "write cache", err)
			}
			return Week{}, domain.E(domain.CodeInternal, op, fmt.Errorf("write cache: %w", err))
		}
	}
	return week, nil
}

func (c *Client) cachePath() string {
	return filepath.Join(c.dir, cacheFileName)
}

func (c *Client) writeCache(ctx context.Context, week Week) error {
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return fmt.Errorf("create cache dir: %w", err)
	}
	data, err := json.Marshal(week)
	if err != nil {
		return fmt.Errorf("encode cache: %w", err)
	}

	tmp, err := os.CreateTemp(c.dir, ".schedule-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp cache: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp cache: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp cache: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp cache: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp cache: %w", err)
	}
	// A new request can finish while the canceled one is flushing its file.
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, c.cachePath()); err != nil {
		return fmt.Errorf("rename temp cache: %w", err)
	}
	cleanup = false
	return nil
}

type apiWeekday struct {
	ID int `json:"id"`
}

type apiDay struct {
	Weekday apiWeekday `json:"weekday"`
	Items   []apiItem  `json:"items"`
}

type apiItem struct {
	ID         int    `json:"id"`
	URL        string `json:"url"`
	Name       string `json:"name"`
	NameCN     string `json:"name_cn"`
	AirDate    string `json:"air_date"`
	AirWeekday int    `json:"air_weekday"`
	Images     struct {
		Large string `json:"large"`
	} `json:"images"`
	Rating struct {
		Total int     `json:"total"`
		Score float64 `json:"score"`
	} `json:"rating"`
	Collection struct {
		Doing int `json:"doing"`
	} `json:"collection"`
}

func parseCalendar(data []byte, fetchedAt time.Time) (Week, error) {
	var days []apiDay
	if err := json.Unmarshal(data, &days); err != nil {
		return Week{}, err
	}
	if days == nil {
		return Week{}, errors.New("expected JSON array")
	}

	week := Week{FetchedAt: fetchedAt, Format: format}
	for _, day := range days {
		dayWD, dayOK := bangumiWeekday(day.Weekday.ID)
		for _, item := range day.Items {
			wd := dayWD
			if !dayOK {
				var ok bool
				wd, ok = bangumiWeekday(item.AirWeekday)
				if !ok {
					continue
				}
			}
			orig := strings.TrimSpace(html.UnescapeString(item.Name))
			cn := strings.TrimSpace(html.UnescapeString(item.NameCN))
			title := cn
			if title == "" {
				title = orig
			}
			if title == "" {
				continue
			}
			var airDate time.Time
			if s := strings.TrimSpace(item.AirDate); s != "" {
				if parsed, err := time.Parse(time.DateOnly, s); err == nil {
					airDate = parsed
				}
			}
			week.Days[wd] = append(week.Days[wd], Entry{
				ID:       item.ID,
				Title:    title,
				Original: orig,
				AirDate:  airDate,
				Weekday:  wd,
				URL:      strings.TrimSpace(item.URL),
				Cover:    coverAddress(item.Images.Large),
				Score:    item.Rating.Score,
				Votes:    item.Rating.Total,
				Doing:    item.Collection.Doing,
			})
		}
	}
	return week, nil
}

// coverAddress is the picture at the size the rest of the API gives out: the
// calendar has it as large as it was uploaded, or else too small, and over
// plain HTTP.
func coverAddress(raw string) string {
	raw = strings.TrimSpace(raw)
	if rest, ok := strings.CutPrefix(raw, "http://"); ok {
		raw = "https://" + rest
	}
	const host = "https://lain.bgm.tv"
	if path, ok := strings.CutPrefix(raw, host+"/pic/cover/l/"); ok {
		return host + "/r/400/pic/cover/l/" + path
	}
	return raw
}

func bangumiWeekday(id int) (time.Weekday, bool) {
	if id >= 1 && id <= 6 {
		return time.Weekday(id), true
	}
	if id == 7 {
		return time.Sunday, true
	}
	return 0, false
}

func classifyError(ctx context.Context, op, action string, err error) error {
	wrapped := fmt.Errorf("%s: %w", action, err)
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return domain.E(domain.CodeCanceled, op, wrapped)
	}
	var netTimeout interface{ Timeout() bool }
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &netTimeout) && netTimeout.Timeout()) {
		return domain.E(domain.CodeTimeout, op, wrapped)
	}
	return domain.E(domain.CodeUnavailable, op, wrapped)
}
