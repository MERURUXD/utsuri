package danmaku

import (
	"cmp"
	"compress/flate"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"utsuri/internal/domain"
)

//go:generate go run gen.go

//go:embed bilibili.tsv
var works string

// pause is how long Bilibili is left alone after it turned a request away.
const pause = 10 * time.Minute

// Bilibili reads the comments of shows that Bilibili streams in mainland
// China. Its interfaces are not documented for others and may refuse at any
// time, so it asks only for what is being watched, says who it is, and stops
// when it is turned away. Its search turns such clients away, which is why
// titles are looked up in a table that comes with the program.
type Bilibili struct {
	Dir   string           // response cache, "" disables it
	Table string           // rows of media ID, Bangumi subject and titles; defaults to the one built in
	HTTP  *http.Client     // defaults to a client with a timeout
	Now   func() time.Time // defaults to time.Now

	mu      sync.Mutex
	blocked time.Time
	writes  cacheWrites
}

// Work is a season on Bilibili, under any one of its numbers.
type Work struct {
	Media, Season, Episode int64
}

// SeasonEpisode is a main episode of a work.
type SeasonEpisode struct {
	Episode
	Number float64 // -1 when the title holds none
	Length time.Duration
}

func (b *Bilibili) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

type row struct {
	media   int64
	subject int
	titles  []string
}

func (b *Bilibili) rows() iter.Seq[row] {
	return func(yield func(row) bool) {
		for line := range strings.Lines(cmp.Or(b.Table, works)) {
			f := strings.Split(strings.TrimSpace(line), "\t")
			if len(f) < 3 {
				continue
			}
			media, _ := strconv.ParseInt(f[0], 10, 64)
			subject, _ := strconv.Atoi(f[1])
			if media > 0 && !yield(row{media, subject, f[2:]}) {
				return
			}
		}
	}
}

// Subject finds the work of a Bangumi subject. Subjects that share a work with
// others have none here.
func (b *Bilibili) Subject(id int) (Work, bool) {
	for r := range b.rows() {
		if id > 0 && r.subject == id {
			return Work{Media: r.media}, true
		}
	}
	return Work{}, false
}

func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return r
		}
		return -1
	}, cases.Fold().String(norm.NFKC.String(s)))
}

// Named finds works that have exactly this title in some language.
func (b *Bilibili) Named(title string) []Work {
	want := plain(title)
	var out []Work
	for r := range b.rows() {
		if want != "" && slices.ContainsFunc(r.titles, func(t string) bool { return plain(t) == want }) {
			out = append(out, Work{Media: r.media})
		}
	}
	return out
}

// Search finds works whose title contains text, the closest first.
func (b *Bilibili) Search(text string, limit int) []Work {
	want := plain(text)
	if len([]rune(want)) < 2 {
		return nil
	}
	type hit struct {
		work  Work
		extra int
	}
	var hits []hit
	for r := range b.rows() {
		best := -1
		for _, t := range r.titles {
			if t = plain(t); strings.Contains(t, want) && (best < 0 || len(t)-len(want) < best) {
				best = len(t) - len(want)
			}
		}
		if best >= 0 {
			hits = append(hits, hit{Work{Media: r.media}, best})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return cmp.Compare(a.extra, b.extra) })
	var out []Work
	for _, h := range hits[:min(limit, len(hits))] {
		out = append(out, h.work)
	}
	return out
}

var address = regexp.MustCompile(`^(?:https?://)?(?:www\.|m\.)?bilibili\.com/bangumi/(?:play|media)/(ss|ep|md)(\d+)(?:[/?#]|$)`)

// ParseWork reads the address of a show or an episode, as people copy it.
func ParseWork(text string) (Work, bool) {
	m := address.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return Work{}, false
	}
	id, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil || id <= 0 {
		return Work{}, false
	}
	switch m[1] {
	case "ss":
		return Work{Season: id}, true
	case "ep":
		return Work{Episode: id}, true
	}
	return Work{Media: id}, true
}

// Episodes lists the main episodes of a work. Previews and extras, which the
// service mixes in under the same numbers, are left out. A work that is not
// available here fails with CodeNotFound.
func (b *Bilibili) Episodes(ctx context.Context, w Work, refresh bool) ([]SeasonEpisode, error) {
	var query string
	switch {
	case w.Season > 0:
		query = fmt.Sprintf("season_id=%d", w.Season)
	case w.Episode > 0:
		query = fmt.Sprintf("ep_id=%d", w.Episode)
	case w.Media > 0:
		var v struct {
			Result struct {
				Media struct {
					Season int64 `json:"season_id"`
				} `json:"media"`
			} `json:"result"`
		}
		if err := b.json(ctx, fmt.Sprintf("https://api.bilibili.com/pgc/review/user?media_id=%d", w.Media), refresh, &v); err != nil {
			return nil, err
		}
		if v.Result.Media.Season <= 0 {
			return nil, domain.E(domain.CodeNotFound, "bilibili: work", nil)
		}
		query = fmt.Sprintf("season_id=%d", v.Result.Media.Season)
	default:
		return nil, domain.E(domain.CodeInvalidArgument, "bilibili: work", nil)
	}
	var v struct {
		Result struct {
			Season   int64  `json:"season_id"`
			Title    string `json:"title"`
			Episodes []struct {
				CID      int64  `json:"cid"`
				Title    string `json:"title"`
				Long     string `json:"long_title"`
				Section  int    `json:"section_type"`
				Duration int64  `json:"duration"` // milliseconds
			} `json:"episodes"`
		} `json:"result"`
	}
	if err := b.json(ctx, "https://api.bilibili.com/pgc/view/web/season?"+query, refresh, &v); err != nil {
		return nil, err
	}
	var out []SeasonEpisode
	for _, e := range v.Result.Episodes {
		if e.CID <= 0 || e.Section != 0 {
			continue
		}
		title, number := strings.TrimSpace(e.Title), -1.0
		if n, err := strconv.ParseFloat(title, 64); err == nil && n >= 0 && n < 1e5 {
			number, title = n, "第"+title+"话"
		}
		out = append(out, SeasonEpisode{
			Episode: Episode{
				Service: domain.Bilibili, ID: e.CID, Work: v.Result.Season,
				Anime: strings.TrimSpace(v.Result.Title), Title: strings.TrimSpace(title + " " + e.Long),
			},
			Number: number, Length: time.Duration(e.Duration) * time.Millisecond,
		})
	}
	return out, nil
}

// Comments returns the comments of an episode and when they were fetched. The
// service hands out some thousands at most.
func (b *Bilibili) Comments(ctx context.Context, id int64, refresh bool) ([]Comment, time.Time, error) {
	if id <= 0 {
		return nil, time.Time{}, domain.E(domain.CodeInvalidArgument, "bilibili: episode id", nil)
	}
	var list []Comment
	at, err := b.get(ctx, fmt.Sprintf("https://comment.bilibili.com/%d.xml", id), refresh, func(data []byte) (err error) {
		list, err = ParseXML(strings.NewReader(string(data)))
		if err == nil && len(list) == 0 {
			return errEmptyComments
		}
		return err
	})
	return list, at, err
}

func (b *Bilibili) json(ctx context.Context, url string, refresh bool, into any) error {
	_, err := b.get(ctx, url, refresh, func(data []byte) error {
		var status struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(data, &status); err != nil {
			return domain.E(domain.CodeUnavailable, "bilibili: response", err)
		}
		switch status.Code {
		case 0:
			if err := json.Unmarshal(data, into); err != nil {
				return domain.E(domain.CodeUnavailable, "bilibili: response", err)
			}
			return nil
		case -404:
			return domain.E(domain.CodeNotFound, "bilibili", errors.New(status.Message))
		case -352, -403, -412, -509, -799:
			return b.refused(fmt.Sprintf("error %d: %s", status.Code, status.Message))
		}
		return domain.E(domain.CodeUnavailable, "bilibili", fmt.Errorf("error %d: %s", status.Code, status.Message))
	})
	return err
}

func (b *Bilibili) refused(detail string) error {
	b.mu.Lock()
	b.blocked = b.now().Add(pause)
	b.mu.Unlock()
	return domain.E(domain.CodeUnavailable, "bilibili", fmt.Errorf("%w: %s", ErrLimited, detail))
}

func (b *Bilibili) get(ctx context.Context, url string, refresh bool, use func([]byte) error) (time.Time, error) {
	store := cache{dir: b.Dir, now: b.now, writes: &b.writes}
	return store.get(ctx, url, refresh, func() ([]byte, error) { return b.fetch(ctx, url) }, use)
}

func (b *Bilibili) fetch(ctx context.Context, url string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, failure("bilibili", err)
	}
	b.mu.Lock()
	blocked := b.now().Before(b.blocked)
	b.mu.Unlock()
	if blocked {
		return nil, domain.E(domain.CodeUnavailable, "bilibili", fmt.Errorf("%w: waiting", ErrLimited))
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, domain.E(domain.CodeInvalidArgument, "bilibili", err)
	}
	r.Header.Set("User-Agent", "utsuri")
	h := httpClient(b.HTTP)
	resp, err := h.Do(r)
	if err != nil {
		return nil, failure("bilibili", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, domain.E(domain.CodeNotFound, "bilibili", errors.New(resp.Status))
	case http.StatusForbidden, http.StatusPreconditionFailed, http.StatusTooManyRequests:
		return nil, b.refused(resp.Status)
	default:
		return nil, domain.E(domain.CodeUnavailable, "bilibili", errors.New(resp.Status))
	}
	body := io.Reader(resp.Body)
	// Comments come as bare deflate whatever was asked for, and net/http only
	// undoes gzip.
	if resp.Header.Get("Content-Encoding") == "deflate" {
		z := flate.NewReader(resp.Body)
		defer z.Close()
		body = z
	}
	data, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err == nil && len(data) > maxBytes {
		err = errors.New("response too large")
	}
	if err != nil {
		return nil, failure("bilibili: read", err)
	}
	return data, nil
}
