// Package release finds published torrents of a series.
package release

import (
	"cmp"
	"context"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

	"utsuri/internal/domain"
)

const (
	defaultMikanBase  = "https://mikanani.me"
	defaultGardenBase = "https://api.animes.garden"
	defaultTimeout    = 20 * time.Second
	retryDelay        = 200 * time.Millisecond

	pageLimit    = 4 << 20
	searchPrefix = 1 << 20
	feedLimit    = 16 << 20
	torrentLimit = 8 << 20

	cacheTTL        = 5 * time.Minute
	maxCacheEntries = 64
	userAgent       = "utsuri"
	subjectsFile    = "mikan-subjects.json"
)

var (
	beijingZone = time.FixedZone("CST", 8*3600)
	base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)
)

// Client finds torrent releases on Mikan and Anime Garden.
type Client struct {
	HTTP       *http.Client     // nil uses a client with a 20 s timeout
	Dir        string           // cache directory, "" disables disk persistence
	MikanBase  string           // defaults to https://mikanani.me
	GardenBase string           // defaults to https://api.animes.garden
	Now        func() time.Time // defaults to time.Now

	mu             sync.Mutex
	cache          map[string]cacheEntry
	subjects       map[int]string
	subjectsDir    string
	subjectsLoaded bool
}

type cacheEntry struct {
	at    time.Time
	value any
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) mikanBase() string {
	return strings.TrimRight(cmp.Or(c.MikanBase, defaultMikanBase), "/")
}

func (c *Client) gardenBase() string {
	return strings.TrimRight(cmp.Or(c.GardenBase, defaultGardenBase), "/")
}

// Find looks for releases matching the Bangumi subject; names, the best first,
// only help locate the series on Mikan.
func (c *Client) Find(ctx context.Context, subject int, names []string) ([]domain.TorrentRelease, error) {
	if err := ctx.Err(); err != nil {
		return nil, classifyErr("release find", err)
	}
	if subject <= 0 {
		return nil, nil
	}
	list, answered, err := c.findMikan(ctx, subject, names)
	if err == nil && len(list) > 0 {
		return newestFirst(list), nil // joinMikan already checked the raw duplicates
	}
	if ctx.Err() != nil {
		return nil, classifyErr("release find", ctx.Err())
	}
	fb, fbErr := c.findGarden(ctx, subject)
	if ctx.Err() != nil {
		return nil, classifyErr("release find", ctx.Err())
	}
	if fbErr == nil && len(fb) > 0 {
		return finalize(fb), nil
	}
	if err != nil {
		return nil, err
	}
	if answered {
		return nil, nil
	}
	return nil, fbErr
}

// Search returns releases matching free text.
func (c *Client) Search(ctx context.Context, text string) ([]domain.TorrentRelease, error) {
	if err := ctx.Err(); err != nil {
		return nil, classifyErr("release search", err)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	list, err := c.searchMikan(ctx, text)
	if err == nil && len(list) > 0 {
		return finalize(list), nil
	}
	if ctx.Err() != nil {
		return nil, classifyErr("release search", ctx.Err())
	}
	fb, fbErr := c.searchGarden(ctx, text)
	if ctx.Err() != nil {
		return nil, classifyErr("release search", ctx.Err())
	}
	if fbErr == nil && len(fb) > 0 {
		return finalize(fb), nil
	}
	if err != nil {
		return nil, err
	}
	return nil, nil
}

// Torrent downloads a .torrent file from the configured Mikan host.
func (c *Client) Torrent(ctx context.Context, rawURL string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, classifyErr("torrent", err)
	}
	base, err := url.Parse(c.mikanBase())
	if err != nil || base.Hostname() == "" {
		return nil, domain.E(domain.CodeInvalidArgument, "torrent", nil)
	}
	target, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !allowedTorrentURL(target, base) {
		return nil, domain.E(domain.CodeInvalidArgument, "torrent", nil)
	}
	checkRedirect := func(next *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !allowedTorrentURL(next.URL, base) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	data, err := c.get(ctx, "torrent", target.String(), torrentLimit, checkRedirect)
	if err != nil {
		return nil, err
	}
	// A bencoded torrent dictionary always begins with 'd'.
	if len(data) == 0 || data[0] != 'd' {
		return nil, domain.E(domain.CodeUnavailable, "torrent", errors.New("not a torrent file"))
	}
	return data, nil
}

func allowedTorrentURL(u, base *url.URL) bool {
	if u == nil || base == nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	return sameHost(u, base)
}

func sameHost(a, b *url.URL) bool {
	if !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	return effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}

// get fails when the answer exceeds limit. With a negative one it returns that
// many bytes from the start instead.
func (c *Client) get(ctx context.Context, op, rawURL string, limit int64, checkRedirect func(*http.Request, []*http.Request) error) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, classifyErr(op, err)
	}
	var lastErr error
	for attempt := range 2 {
		if attempt > 0 {
			if err := sleepCtx(ctx, retryDelay); err != nil {
				return nil, classifyErr(op, err)
			}
		}
		data, retryable, err := c.getOnce(ctx, op, rawURL, limit, checkRedirect)
		if err == nil {
			return data, nil
		}
		lastErr = err
		if !retryable || ctx.Err() != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

func (c *Client) getOnce(ctx context.Context, op, rawURL string, limit int64, checkRedirect func(*http.Request, []*http.Request) error) ([]byte, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false, domain.E(domain.CodeInvalidArgument, op, nil)
	}
	req.Header.Set("User-Agent", userAgent)
	var h http.Client
	if c.HTTP != nil {
		h = *c.HTTP
	} else {
		h.Timeout = defaultTimeout
	}
	if checkRedirect != nil {
		prev := h.CheckRedirect
		h.CheckRedirect = func(next *http.Request, via []*http.Request) error {
			if err := checkRedirect(next, via); err != nil {
				return err
			}
			if prev != nil {
				return prev(next, via)
			}
			return nil
		}
	}
	resp, err := h.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, classifyErr(op, ctx.Err())
		}
		wrapped := classifyErr(op, err)
		return nil, domain.CodeOf(wrapped) != domain.CodeCanceled, wrapped
	}
	defer resp.Body.Close()
	if ctx.Err() != nil {
		return nil, false, classifyErr(op, ctx.Err())
	}
	if resp.StatusCode != http.StatusOK {
		retryable := resp.StatusCode >= 500 && resp.StatusCode < 600
		code := domain.CodeUnavailable
		if resp.StatusCode == http.StatusNotFound {
			code = domain.CodeNotFound
		}
		return nil, retryable, domain.E(code, op, fmt.Errorf("HTTP %d", resp.StatusCode))
	}
	size := limit + 1
	if limit < 0 {
		size = -limit
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, size))
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, classifyErr(op, ctx.Err())
		}
		return nil, true, classifyErr(op, err)
	}
	if limit >= 0 && int64(len(data)) > limit {
		return nil, false, domain.E(domain.CodeUnavailable, op, errors.New("response too large"))
	}
	return data, false, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// classifyErr maps transport errors to a domain.Code and strips *url.Error so
// query parameters (such as search text) never leak into error messages.
func classifyErr(op string, err error) error {
	if err == nil {
		return nil
	}
	code := domain.CodeUnavailable
	var n net.Error
	switch {
	case errors.Is(err, context.Canceled):
		code = domain.CodeCanceled
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &n) && n.Timeout()):
		code = domain.CodeTimeout
	}
	return domain.E(code, op, stripURL(err))
}

func stripURL(err error) error {
	for {
		var ue *url.Error
		if !errors.As(err, &ue) {
			return err
		}
		err = ue.Err
		if err == nil {
			return errors.New("request failed")
		}
	}
}

func (c *Client) cacheGet(key string) (any, bool) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.cache[key]
	if !ok {
		return nil, false
	}
	age := now.Sub(e.at)
	if age < 0 || age >= cacheTTL {
		delete(c.cache, key)
		return nil, false
	}
	return e.value, true
}

func (c *Client) cacheSet(key string, value any) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cache == nil {
		c.cache = make(map[string]cacheEntry)
	}
	for k, e := range c.cache {
		if age := now.Sub(e.at); age < 0 || age >= cacheTTL {
			delete(c.cache, k)
		}
	}
	if _, exists := c.cache[key]; !exists && len(c.cache) >= maxCacheEntries {
		var oldestKey string
		var oldestAt time.Time
		for k, e := range c.cache {
			if oldestKey == "" || e.at.Before(oldestAt) {
				oldestKey, oldestAt = k, e.at
			}
		}
		delete(c.cache, oldestKey)
	}
	c.cache[key] = cacheEntry{at: now, value: value}
}

func (c *Client) lookupSubject(subject int) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadSubjectsLocked()
	return c.subjects[subject]
}

func (c *Client) saveSubject(subject int, mikanID string) {
	if subject <= 0 || mikanID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadSubjectsLocked()
	if c.subjects[subject] == mikanID {
		return
	}
	if c.Dir == "" && len(c.subjects) >= 512 {
		clear(c.subjects)
	}
	c.subjects[subject] = mikanID
	c.writeSubjectsLocked()
}

func (c *Client) forgetSubject(subject int, mikanID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadSubjectsLocked()
	// Another lookup may have replaced the mapping while we fetched the page.
	if c.subjects[subject] == mikanID {
		delete(c.subjects, subject)
		c.writeSubjectsLocked()
	}
}

func (c *Client) writeSubjectsLocked() {
	if c.Dir == "" {
		return
	}
	data, err := json.Marshal(c.subjects)
	if err != nil {
		return
	}
	writeAtomic(c.Dir, filepath.Join(c.Dir, subjectsFile), data)
}

func (c *Client) loadSubjectsLocked() {
	if c.subjectsLoaded && c.subjectsDir == c.Dir {
		return
	}
	c.subjects = make(map[int]string)
	c.subjectsDir = c.Dir
	c.subjectsLoaded = true
	if c.Dir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(c.Dir, subjectsFile))
	if err != nil {
		return
	}
	var saved map[int]string
	if json.Unmarshal(data, &saved) != nil {
		return
	}
	for id, mid := range saved {
		if id > 0 && isDigits(mid) {
			c.subjects[id] = mid
		}
	}
}

func writeAtomic(dir, path string, data []byte) {
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	f, err := os.CreateTemp(dir, "*.tmp")
	if err != nil {
		return
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	_, err = f.Write(data)
	if errors.Join(err, f.Close()) != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// normalizeHash validates a v1 BitTorrent info hash (40 hex or 32 base32) and
// returns it as 40 lower-case hex digits.
func normalizeHash(s string) (string, bool) {
	s = strings.TrimSpace(s)
	switch len(s) {
	case 40:
		raw, err := hex.DecodeString(s)
		if err != nil || len(raw) != 20 {
			return "", false
		}
		return strings.ToLower(s), true
	case 32:
		raw, err := base32NoPad.DecodeString(strings.ToUpper(s))
		if err != nil || len(raw) != 20 {
			return "", false
		}
		return hex.EncodeToString(raw), true
	default:
		return "", false
	}
}

// magnetHash extracts a normalized v1 info hash from a magnet URI.
func magnetHash(magnet string) (string, bool) {
	s := strings.TrimSpace(magnet)
	if len(s) < 8 || !strings.EqualFold(s[:8], "magnet:?") {
		return "", false
	}
	query := s[8:]
	if i := strings.IndexByte(query, '#'); i >= 0 {
		query = query[:i]
	}
	for part := range strings.SplitSeq(query, "&") {
		k, v, ok := strings.Cut(part, "=")
		if !ok || !strings.EqualFold(k, "xt") {
			continue
		}
		if decoded, err := url.QueryUnescape(v); err == nil {
			v = decoded
		}
		if len(v) > 9 && strings.EqualFold(v[:9], "urn:btih:") {
			if h, ok := normalizeHash(v[9:]); ok {
				return h, true
			}
		}
	}
	return "", false
}

func resolveURL(base, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	bu, err := url.Parse(base)
	if err != nil {
		return ref
	}
	ru, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return bu.ResolveReference(ru).String()
}

// Leave at least one digit in the capture: an explicit 00 differs from no label.
const labelNumber = `0*(\d{1,4}(?:\.\d{1,2})?)(?:v\d+)?`

var (
	reLabelYear    = regexp.MustCompile(`\b(?:19|20)\d\d\b`)
	reEpisodeLabel = regexp.MustCompile(`(?i)(?:\b(?:s0*(\d{1,2}))?e(?:p(?:isode)?)?[ ._-]*|[#第【「\[–—-]\s*)` + labelNumber + `(?:$|[\s._\[【\]】」话話集回])`)
	reEpisodeTail  = regexp.MustCompile(`(?i)(?:^|[\s._])` + labelNumber + `(?:\s*$|\s*[\[【「]|[话話集回]|\.(?:mkv|mp4)$)`)
)

type episodeLabel struct{ season, number string }

// Compare labels only. Resolving them against a subject belongs to follow.
// Prefer explicit markers over bare numbers that may be part of the name.
func readLabel(title string) (l episodeLabel) {
	s := strings.ReplaceAll(norm.NFKC.String(title), "_", " ")
	s = reLabelYear.ReplaceAllString(s, " ")
	if m := reEpisodeLabel.FindStringSubmatch(s); m != nil {
		l.season, l.number = m[1], m[2]
	} else if m := reEpisodeTail.FindStringSubmatch(s); m != nil {
		l.number = m[1]
	}
	if strings.Contains(l.number, ".") {
		l.number = strings.TrimSuffix(strings.TrimRight(l.number, "0"), ".")
	}
	return l
}

func (l episodeLabel) conflicts(other episodeLabel) bool {
	return l.number != "" && other.number != "" && l.number != other.number ||
		l.season != "" && other.season != "" && l.season != other.season
}

// Keep the first row, but check every label before throwing duplicates away.
func uniqueReleases(lists ...[]domain.TorrentRelease) []domain.TorrentRelease {
	type entry struct {
		index   int
		label   episodeLabel
		checked bool
	}
	n := 0
	for _, list := range lists {
		n += len(list)
	}
	seen := make(map[string]entry, n)
	out := make([]domain.TorrentRelease, 0, n)
	for _, list := range lists {
		for _, r := range list {
			h, ok := normalizeHash(r.Hash)
			if !ok {
				continue
			}
			prev, dup := seen[h]
			if !dup {
				seen[h] = entry{index: len(out)}
				r.Hash = h
				out = append(out, r)
				continue
			}
			kept := &out[prev.index]
			kept.Ambiguous = kept.Ambiguous || r.Ambiguous
			if kept.Ambiguous || r.Title == "" || r.Title == kept.Title {
				continue
			}
			if !prev.checked {
				prev.label = readLabel(kept.Title)
				prev.checked = true
			}
			next := readLabel(r.Title)
			kept.Ambiguous = prev.label.conflicts(next)
			prev.label.number = cmp.Or(prev.label.number, next.number)
			prev.label.season = cmp.Or(prev.label.season, next.season)
			seen[h] = prev
		}
	}
	return out
}

// finalize deduplicates releases by hash and sorts newest first.
func finalize(in []domain.TorrentRelease) []domain.TorrentRelease {
	if len(in) == 0 {
		return nil
	}
	return newestFirst(uniqueReleases(in))
}

func newestFirst(out []domain.TorrentRelease) []domain.TorrentRelease {
	slices.SortStableFunc(out, func(a, b domain.TorrentRelease) int {
		return b.Published.Compare(a.Published)
	})
	return out
}
