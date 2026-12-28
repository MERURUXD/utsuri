// Package bangumi reads public anime metadata.
package bangumi

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"utsuri/internal/domain"
)

type Client struct {
	Base string
	HTTP *http.Client

	once sync.Once
	api  lane
	// Pictures come from a host of their own. Many of them at once must not
	// hold up what a page needs to say anything at all.
	images lane
}

// lane limits how many requests run at once, and how fast they follow each
// other.
type lane struct {
	slots chan struct{}
	gate  chan struct{}
	next  time.Time
}

func newLane(slots int) lane {
	return lane{slots: make(chan struct{}, slots), gate: make(chan struct{}, 1)}
}

func pause(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (c *Client) lane(image bool) *lane {
	c.once.Do(func() { c.api, c.images = newLane(2), newLane(4) })
	if image {
		return &c.images
	}
	return &c.api
}

func (c *lane) acquire(ctx context.Context) error {
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
		if err := pause(ctx, time.Until(c.next)); err == nil {
			c.next = time.Now().Add(100 * time.Millisecond)
			return nil
		}
	case <-ctx.Done():
	}
	<-c.slots
	return ctx.Err()
}

func imageHost(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && u.User == nil && (host == "bgm.tv" || strings.HasSuffix(host, ".bgm.tv"))
}

func retryDelay(value string) time.Duration {
	if seconds, err := strconv.Atoi(value); err == nil {
		return time.Duration(min(30, max(0, seconds))) * time.Second
	}
	if t, err := http.ParseTime(value); err == nil {
		return min(30*time.Second, time.Until(t))
	}
	return 0
}

func networkError(err error) error {
	code := domain.CodeUnavailable
	var n net.Error
	if errors.Is(err, context.Canceled) {
		code = domain.CodeCanceled
	} else if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &n) && n.Timeout() {
		code = domain.CodeTimeout
	}
	return domain.E(code, "bangumi", err)
}

func (c *Client) request(ctx context.Context, endpoint string, body []byte, image bool) ([]byte, error) {
	if !image {
		endpoint = strings.TrimRight(cmp.Or(c.Base, "https://api.bgm.tv"), "/") + endpoint
	}
	for attempt := 0; ; attempt++ {
		data, delay, err := c.attempt(ctx, endpoint, body, image)
		if ctx.Err() != nil {
			return nil, networkError(ctx.Err())
		}
		if err == nil || attempt == 2 || delay < 0 && domain.CodeOf(err) != domain.CodeTimeout {
			return data, err
		}
		if err = pause(ctx, max(delay, 500*time.Millisecond<<attempt)); err != nil {
			return nil, networkError(err)
		}
	}
}

func (c *Client) attempt(ctx context.Context, endpoint string, body []byte, image bool) ([]byte, time.Duration, error) {
	lane := c.lane(image)
	if err := lane.acquire(ctx); err != nil {
		return nil, -1, networkError(err)
	}
	defer func() { <-lane.slots }()
	wait := 20 * time.Second
	if strings.Contains(endpoint, episodesPath) {
		wait = 90 * time.Second // often takes most of a minute; callers who cannot wait set a deadline
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil || image && !imageHost(req.URL) {
		return nil, -1, domain.E(domain.CodeInvalidArgument, "bangumi request", nil)
	}
	req.Header.Set("User-Agent", "utsuri")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	var client http.Client
	if c.HTTP != nil {
		client = *c.HTTP
	}
	if image {
		previous := client.CheckRedirect
		client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
			if !imageHost(r.URL) || len(via) >= 5 {
				return http.ErrUseLastResponse
			}
			if previous != nil {
				return previous(r, via)
			}
			return nil
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, -1, networkError(err)
	}
	defer resp.Body.Close()
	if ctx.Err() != nil {
		return nil, -1, networkError(ctx.Err())
	}
	if resp.StatusCode != http.StatusOK {
		delay := time.Duration(-1)
		code := domain.CodeUnavailable
		switch {
		case resp.StatusCode == 429 || resp.StatusCode >= 500 && resp.StatusCode < 600:
			delay = max(0, retryDelay(resp.Header.Get("Retry-After")))
		case resp.StatusCode == 404:
			code = domain.CodeNotFound
		case resp.StatusCode >= 400 && resp.StatusCode < 500:
			code = domain.CodeInvalidArgument
		}
		return nil, delay, domain.E(code, "bangumi", fmt.Errorf("HTTP status %d", resp.StatusCode))
	}
	const limit = 8 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, -1, networkError(err)
	}
	if ctx.Err() != nil {
		return nil, -1, networkError(ctx.Err())
	}
	if len(data) > limit || image && !strings.HasPrefix(http.DetectContentType(data), "image/") {
		return nil, -1, domain.E(domain.CodeUnavailable, "invalid bangumi response", nil)
	}
	return data, 0, nil
}

func (c *Client) Image(ctx context.Context, address string) ([]byte, error) {
	return c.request(ctx, address, nil, true)
}

func (c *Client) decode(ctx context.Context, path string, body []byte, out any) error {
	data, err := c.request(ctx, path, body, false)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, out); err != nil {
		return domain.E(domain.CodeUnavailable, "decode bangumi", err)
	}
	return nil
}

type subject struct {
	ID                            int
	Name, Summary, Date, Platform string
	Chinese                       string `json:"name_cn"`
	Eps                           int
	Total                         int `json:"total_episodes"`
	Images                        struct{ Large, Common, Medium, Small, Grid string }
	Rating                        struct {
		Score       float64
		Total, Rank int
		Count       map[string]int
	}
	Tags    []struct{ Name string }
	Infobox []struct {
		Key   string
		Value any
	}
}

func clean(s string) string { return strings.TrimSpace(html.UnescapeString(s)) }

func (s subject) value() domain.Subject {
	kind := domain.SeriesUnknown
	switch s.Platform {
	case "TV", "WEB":
		kind = domain.SeriesTV
	case "OVA":
		kind = domain.SeriesOVA
	case "剧场版":
		kind = domain.SeriesMovie
	}
	i := s.Images
	v := domain.Subject{ID: s.ID, Original: clean(s.Name), Title: cmp.Or(clean(s.Chinese), clean(s.Name)), Summary: clean(s.Summary),
		Kind: kind, AirDate: s.Date, Episodes: cmp.Or(s.Eps, s.Total), Score: s.Rating.Score, Votes: s.Rating.Total, Rank: s.Rating.Rank,
		CoverURL: clean(cmp.Or(i.Large, i.Common, i.Medium, i.Small, i.Grid)), URL: fmt.Sprintf("https://bgm.tv/subject/%d", s.ID)}
	for i := range v.Counts {
		v.Counts[i] = s.Rating.Count[strconv.Itoa(i+1)]
	}
	for _, t := range s.Tags {
		if name := clean(t.Name); name != "" {
			v.Tags = append(v.Tags, name)
		}
	}
	for _, field := range s.Infobox {
		if clean(field.Key) != "别名" {
			continue
		}
		switch a := field.Value.(type) {
		case string:
			if name := clean(a); name != "" {
				v.Aliases = append(v.Aliases, name)
			}
		case []any:
			for _, item := range a {
				entry, _ := item.(map[string]any)
				name, _ := entry["v"].(string)
				if name = clean(name); name != "" {
					v.Aliases = append(v.Aliases, name)
				}
			}
		}
	}
	return v
}

func (c *Client) Search(ctx context.Context, text string, limit int) ([]domain.Subject, error) {
	body, _ := json.Marshal(map[string]any{"keyword": text, "sort": "match", "filter": map[string]any{"type": []int{2}, "nsfw": false}})
	var page struct{ Data []subject }
	if err := c.decode(ctx, fmt.Sprintf("/v0/search/subjects?limit=%d", limit), body, &page); err != nil {
		return nil, err
	}
	var out []domain.Subject
	for _, s := range page.Data {
		out = append(out, s.value())
	}
	return out, nil
}

func (c *Client) Subject(ctx context.Context, id int) (domain.Subject, error) {
	var s subject
	if err := c.decode(ctx, fmt.Sprintf("/v0/subjects/%d", id), nil, &s); err != nil {
		return domain.Subject{}, err
	}
	if id <= 0 || s.ID != 0 && s.ID != id {
		return domain.Subject{}, domain.E(domain.CodeUnavailable, "bangumi subject id", nil)
	}
	s.ID = id
	return s.value(), nil
}

const episodesPath = "/v0/episodes"

func (c *Client) Episodes(ctx context.Context, id int) ([]domain.SubjectEpisode, error) {
	var out []domain.SubjectEpisode
	for range 100 {
		var page struct {
			Total int
			Data  []struct {
				ID            int
				Type          *int
				Name, Airdate string
				Chinese       string `json:"name_cn"`
				Sort, Ep      float64
			}
		}
		path := fmt.Sprintf(episodesPath+"?subject_id=%d&limit=100&offset=%d", id, len(out))
		if err := c.decode(ctx, path, nil, &page); err != nil {
			return nil, err
		}
		for _, e := range page.Data {
			v := domain.SubjectEpisode{ID: e.ID, Original: clean(e.Name), Title: cmp.Or(clean(e.Chinese), clean(e.Name)), AirDate: e.Airdate, Sort: e.Sort, Kind: domain.EpisodeOther}
			if e.Type != nil {
				switch *e.Type {
				case 0:
					v.Kind = domain.EpisodeRegular
					v.Number = e.Ep
				case 1:
					v.Kind = domain.EpisodeSpecial
				case 2:
					v.Kind = domain.EpisodeOpening
				case 3:
					v.Kind = domain.EpisodeEnding
				}
			}
			out = append(out, v)
		}
		if len(out) >= page.Total {
			return out, nil
		}
		if len(page.Data) == 0 {
			break
		}
	}
	return nil, domain.E(domain.CodeUnavailable, "incomplete bangumi episodes", nil)
}
