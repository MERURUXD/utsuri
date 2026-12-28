package release

import (
	"context"
	"encoding/xml"
	"errors"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"utsuri/internal/domain"
)

const (
	maxMikanCandidates = 6
	unknownMikanGroup  = "生肉/不明字幕"
)

var (
	reSearchBangumi = regexp.MustCompile(`(?i)href\s*=\s*["'](?:https?://[^"'/]+)?/Home/Bangumi/([0-9]+)(?:[/?#][^"']*)?["']`)
	reSubjectLink   = regexp.MustCompile(`(?i)href\s*=\s*["']https?://(?:www\.)?(?:bgm\.tv|bangumi\.tv|chii\.in)/subject/([0-9]+)(?:[/?#][^"']*)?["']`)
	reSubgroupTag   = regexp.MustCompile(`(?i)<[a-z][a-z0-9]*\b[^>]*>`)
	reClassAttr     = regexp.MustCompile(`(?i)\bclass\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	reIDAttr        = regexp.MustCompile(`(?i)\bid\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	reAnchorTag     = regexp.MustCompile(`(?is)^<a\b([^>]*)>(.*?)</a>`)
	reHTMLTag       = regexp.MustCompile(`<[^>]+>`)
	reTableRow      = regexp.MustCompile(`(?is)<tr\b[^>]*>.*?</tr>`)
	reDataMagnet    = regexp.MustCompile(`(?i)\bdata-magnet\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	reEpisodeLink   = regexp.MustCompile(`(?is)<a\b[^>]*href\s*=\s*(?:"((?:https?://[^"'/]+)?/Home/Episode/[^"]*)"|'((?:https?://[^"'/]+)?/Home/Episode/[^']*)')[^>]*>(.*?)</a>`)
	reTorrentHref   = regexp.MustCompile(`(?i)\bhref\s*=\s*(?:"([^"]*\.torrent)"|'([^']*\.torrent)')`)
	reTableCell     = regexp.MustCompile(`(?is)<td\b[^>]*>(.*?)</td>`)
	reSizeText      = regexp.MustCompile(`(?i)^([0-9]+(?:\.[0-9]+)?)\s*(t|g|m|k)?i?b$`)
	reEpisodeHash   = regexp.MustCompile(`(?i)/Home/Episode/([0-9a-zA-Z]+)`)
	reTorrentHash   = regexp.MustCompile(`(?i)/([0-9a-fA-F]{40}|[a-zA-Z2-7]{32})\.torrent(?:[?#]|$)`)

	// Trailing season markers stripped for a second literal search on Mikan.
	reTrailingSeason = regexp.MustCompile(
		`(?i)(?:\s*[\(\[（【]\s*(?:第[一二三四五六七八九十两百0-9]+(?:[季期部]|シーズン)|最终[季期]|完[结結][篇編]|Season\s*[0-9]+|Final\s+Season|[0-9]+(?:st|nd|rd|th)\s+Season|Part\s*[0-9]+|Cour\s*[0-9]+|S0?[1-9][0-9]*)\s*[\)\]）】]` +
			`|\s*[:：\-—–·/]?\s*(?:第[一二三四五六七八九十两百0-9]+(?:[季期部]|シーズン)|最终[季期]|完[结結][篇編])` +
			`|\s*(?:[:：\-—–·/]\s*|\s+)(?:Season\s*[0-9]+|Final\s+Season|[0-9]+(?:st|nd|rd|th)\s+Season|Part\s*[0-9]+|Cour\s*[0-9]+|S0?[2-9]|S[1-9][0-9]+|[2-9]期))\s*$`,
	)
)

type mikanPage struct {
	subjectID int
	releases  []domain.TorrentRelease
}

func (c *Client) findMikan(ctx context.Context, subject int, names []string) (releases []domain.TorrentRelease, answered bool, err error) {
	mikanID := c.lookupSubject(subject)
	var page mikanPage
	havePage := false

	if mikanID == "" {
		terms := searchTerms(names)
		if len(terms) == 0 {
			return nil, false, nil
		}
		var findErr error
		mikanID, page, havePage, findErr = c.discoverMikanSeries(ctx, subject, terms)
		if findErr != nil {
			return nil, false, findErr
		}
		if mikanID == "" {
			return nil, true, nil
		}
		c.saveSubject(subject, mikanID)
	}

	if !havePage {
		var pageErr error
		page, pageErr = c.fetchMikanPage(ctx, mikanID)
		if pageErr != nil {
			return nil, false, pageErr
		}
	}
	feed, err := c.fetchMikanFeed(ctx, "/RSS/Bangumi?bangumiId="+url.QueryEscape(mikanID))
	if err != nil {
		return nil, false, err
	}
	return joinMikan(page.releases, feed), true, nil
}

func (c *Client) searchMikan(ctx context.Context, text string) ([]domain.TorrentRelease, error) {
	return c.fetchMikanFeed(ctx, "/RSS/Search?searchstr="+url.QueryEscape(text))
}

func (c *Client) discoverMikanSeries(ctx context.Context, subject int, terms []string) (string, mikanPage, bool, error) {
	seen := make(map[string]struct{})
	checked := 0
	var firstErr error

	for _, term := range terms {
		if ctx.Err() != nil {
			return "", mikanPage{}, false, classifyErr("mikan search", ctx.Err())
		}
		if checked >= maxMikanCandidates {
			break
		}
		ids, err := c.searchMikanIDs(ctx, term)
		if err != nil {
			return "", mikanPage{}, false, err
		}
		var batch []string
		for _, id := range ids {
			if _, ok := seen[id]; ok {
				continue
			}
			if checked+len(batch) >= maxMikanCandidates {
				break
			}
			seen[id] = struct{}{}
			batch = append(batch, id)
		}
		checked += len(batch)
		if len(batch) == 0 {
			continue
		}
		id, page, err := c.probeCandidates(ctx, subject, batch)
		if id != "" {
			return id, page, true, nil
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return "", mikanPage{}, false, firstErr
}

// probeCandidates checks candidate series pages at most 2 at a time, stopping
// once a page matches the wanted Bangumi subject.
func (c *Client) probeCandidates(ctx context.Context, subject int, ids []string) (string, mikanPage, error) {
	var firstErr error
	for i := 0; i < len(ids); i += 2 {
		if ctx.Err() != nil {
			return "", mikanPage{}, classifyErr("mikan page", ctx.Err())
		}
		chunk := ids[i:min(i+2, len(ids))]
		if len(chunk) == 1 {
			page, err := c.fetchMikanPage(ctx, chunk[0])
			if err != nil {
				if firstErr == nil && !gone(err) {
					firstErr = err
				}
				continue
			}
			if page.subjectID == subject {
				return chunk[0], page, nil
			}
			continue
		}

		type result struct {
			page mikanPage
			err  error
		}
		results := make([]result, len(chunk))
		batchCtx, cancel := context.WithCancel(ctx)
		var wg sync.WaitGroup
		for j, id := range chunk {
			wg.Add(1)
			go func() {
				defer wg.Done()
				page, err := c.fetchMikanPage(batchCtx, id)
				results[j] = result{page: page, err: err}
				if err == nil && page.subjectID == subject {
					cancel()
				}
			}()
		}
		wg.Wait()
		cancel()

		for j, r := range results {
			if r.err == nil && r.page.subjectID == subject {
				return chunk[j], r.page, nil
			}
		}
		if ctx.Err() != nil {
			return "", mikanPage{}, classifyErr("mikan page", ctx.Err())
		}
		for _, r := range results {
			if r.err != nil && firstErr == nil && !gone(r.err) {
				firstErr = r.err
			}
		}
	}
	return "", mikanPage{}, firstErr
}

// gone says that Mikan took a page down. Its search goes on listing it.
func gone(err error) bool { return domain.CodeOf(err) == domain.CodeNotFound }

func (c *Client) searchMikanIDs(ctx context.Context, term string) ([]string, error) {
	// The series come first; the thousand releases after them can take megabytes.
	rawURL := c.mikanBase() + "/Home/Search?searchstr=" + url.QueryEscape(term)
	data, err := c.get(ctx, "mikan search", rawURL, -searchPrefix, nil)
	if err != nil {
		return nil, err
	}
	return parseSearchBangumiIDs(string(data)), nil
}

func (c *Client) fetchMikanPage(ctx context.Context, mikanID string) (mikanPage, error) {
	rawURL := c.mikanBase() + "/Home/Bangumi/" + url.PathEscape(mikanID)
	key := "page:" + rawURL
	if v, ok := c.cacheGet(key); ok {
		p := v.(mikanPage)
		p.releases = slices.Clone(p.releases)
		return p, nil
	}
	data, err := c.get(ctx, "mikan page", rawURL, pageLimit, nil)
	if err != nil {
		return mikanPage{}, err
	}
	page := parseMikanPage(string(data), c.mikanBase())
	c.cacheSet(key, mikanPage{subjectID: page.subjectID, releases: slices.Clone(page.releases)})
	return page, nil
}

func (c *Client) fetchMikanFeed(ctx context.Context, path string) ([]domain.TorrentRelease, error) {
	rawURL := c.mikanBase() + path
	key := "feed:" + rawURL
	if v, ok := c.cacheGet(key); ok {
		return slices.Clone(v.([]domain.TorrentRelease)), nil
	}
	data, err := c.get(ctx, "mikan feed", rawURL, feedLimit, nil)
	if err != nil {
		return nil, err
	}
	list, err := parseMikanFeed(data, c.mikanBase())
	if err != nil {
		return nil, err
	}
	c.cacheSet(key, slices.Clone(list))
	return list, nil
}

// searchTerms returns ordered, deduplicated search queries: each name as-is,
// then with any trailing season marker stripped.
func searchTerms(names []string) []string {
	seen := make(map[string]struct{}, len(names)*2)
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	for _, name := range names {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			continue
		}
		add(trimmed)
		if stripped := stripSeason(trimmed); stripped != "" && stripped != trimmed {
			add(stripped)
		}
	}
	return out
}

func stripSeason(name string) string {
	s := strings.TrimSpace(name)
	for {
		next := strings.TrimSpace(reTrailingSeason.ReplaceAllString(s, ""))
		if next == s {
			return s
		}
		s = next
	}
}

func parseSearchBangumiIDs(doc string) []string {
	matches := reSearchBangumi.FindAllStringSubmatch(doc, -1)
	seen := make(map[string]struct{}, len(matches))
	var ids []string
	for _, m := range matches {
		id := m[1]
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

func parseMikanPage(doc, base string) mikanPage {
	var page mikanPage
	if m := reSubjectLink.FindStringSubmatch(doc); len(m) > 1 {
		if id, err := strconv.Atoi(m[1]); err == nil && id > 0 {
			page.subjectID = id
		}
	}
	// Stop before the mobile view duplicate container if present.
	if i := strings.Index(doc, `id="sk-mobile-container"`); i >= 0 {
		doc = doc[:i]
	}

	type header struct {
		start, end int
		group      string
	}
	var headers []header
	for _, loc := range reSubgroupTag.FindAllStringIndex(doc, -1) {
		tag := doc[loc[0]:loc[1]]
		if !hasClass(tag, "subgroup-text") || attrValue(reIDAttr, tag) == "" {
			continue
		}
		headers = append(headers, header{
			start: loc[0],
			end:   loc[1],
			group: parseGroupName(doc[loc[1]:]),
		})
	}

	for i, h := range headers {
		end := len(doc)
		if i+1 < len(headers) {
			end = headers[i+1].start
		}
		section := doc[h.end:end]
		page.releases = append(page.releases, parseGroupSection(section, h.group, base)...)
	}
	return page
}

func hasClass(tag, want string) bool {
	cls := attrValue(reClassAttr, tag)
	for field := range strings.FieldsSeq(cls) {
		if strings.EqualFold(field, want) {
			return true
		}
	}
	return false
}

func attrValue(re *regexp.Regexp, s string) string {
	m := re.FindStringSubmatch(s)
	if len(m) < 3 {
		return ""
	}
	if m[1] != "" {
		return m[1]
	}
	return m[2]
}

func parseGroupName(after string) string {
	s := strings.TrimLeft(after, " \t\r\n")
	var name string
	if strings.HasPrefix(s, "<") {
		if m := reAnchorTag.FindStringSubmatch(s); len(m) > 2 {
			attrs := m[1]
			if !hasClass(attrs, "mikan-rss") && !hasClass(attrs, "subgroup-subscribe") {
				name = reHTMLTag.ReplaceAllString(m[2], "")
			}
		}
	} else {
		if i := strings.IndexByte(s, '<'); i >= 0 {
			s = s[:i]
		}
		name = s
	}
	name = strings.TrimSpace(html.UnescapeString(name))
	if name == unknownMikanGroup {
		return ""
	}
	return name
}

func parseGroupSection(section, group, base string) []domain.TorrentRelease {
	var out []domain.TorrentRelease
	seen := make(map[string]struct{})

	for _, row := range reTableRow.FindAllString(section, -1) {
		rawMagnet := attrValue(reDataMagnet, row)
		if rawMagnet == "" {
			continue
		}
		magnet := strings.TrimSpace(html.UnescapeString(rawMagnet))
		hash, ok := magnetHash(magnet)
		if !ok {
			continue
		}
		seen[hash] = struct{}{}
		rel := domain.TorrentRelease{
			Hash:   hash,
			Group:  group,
			Magnet: magnet,
			Page:   base + "/Home/Episode/" + hash,
		}
		if m := reEpisodeLink.FindStringSubmatch(row); len(m) > 3 {
			href := m[1]
			if href == "" {
				href = m[2]
			}
			if href != "" {
				rel.Page = resolveURL(base, html.UnescapeString(href))
			}
			rel.Title = strings.TrimSpace(html.UnescapeString(reHTMLTag.ReplaceAllString(m[3], "")))
		}
		if href := attrValue(reTorrentHref, row); href != "" {
			rel.Torrent = resolveURL(base, html.UnescapeString(href))
		}
		for _, cell := range reTableCell.FindAllStringSubmatch(row, -1) {
			text := strings.TrimSpace(html.UnescapeString(reHTMLTag.ReplaceAllString(cell[1], "")))
			if text == "" {
				continue
			}
			if rel.Size == 0 {
				if sz, ok := parseHumanSize(text); ok {
					rel.Size = sz
					continue
				}
			}
			if rel.Published.IsZero() {
				if ts, ok := parseMikanTime(text); ok {
					rel.Published = ts
				}
			}
		}
		out = append(out, rel)
	}

	// Fallback if data-magnet attributes appear outside <tr> elements.
	for _, m := range reDataMagnet.FindAllStringSubmatch(section, -1) {
		rawMagnet := m[1]
		if rawMagnet == "" {
			rawMagnet = m[2]
		}
		magnet := strings.TrimSpace(html.UnescapeString(rawMagnet))
		hash, ok := magnetHash(magnet)
		if !ok {
			continue
		}
		if _, exists := seen[hash]; exists {
			continue
		}
		seen[hash] = struct{}{}
		out = append(out, domain.TorrentRelease{
			Hash:   hash,
			Group:  group,
			Magnet: magnet,
			Page:   base + "/Home/Episode/" + hash,
		})
	}
	return out
}

func parseHumanSize(s string) (int64, bool) {
	m := reSizeText.FindStringSubmatch(strings.TrimSpace(s))
	if len(m) < 3 {
		return 0, false
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil || v < 0 {
		return 0, false
	}
	var mult float64 = 1
	switch strings.ToLower(m[2]) {
	case "k":
		mult = 1 << 10
	case "m":
		mult = 1 << 20
	case "g":
		mult = 1 << 30
	case "t":
		mult = 1 << 40
	}
	return int64(v * mult), true
}

type mikanRSS struct {
	XMLName xml.Name `xml:"rss"`
	Channel struct {
		Items []mikanRSSItem `xml:"item"`
	} `xml:"channel"`
}

type mikanRSSItem struct {
	Title   string `xml:"title"`
	Link    string `xml:"link"`
	PubDate string `xml:"pubDate"`
	Torrent struct {
		Link          string `xml:"link"`
		ContentLength string `xml:"contentLength"`
		PubDate       string `xml:"pubDate"`
	} `xml:"torrent"`
	Enclosure struct {
		URL    string `xml:"url,attr"`
		Length string `xml:"length,attr"`
	} `xml:"enclosure"`
}

func parseMikanFeed(data []byte, base string) ([]domain.TorrentRelease, error) {
	var feed mikanRSS
	if err := xml.Unmarshal(data, &feed); err != nil {
		return nil, domain.E(domain.CodeUnavailable, "mikan feed", errors.New("invalid RSS"))
	}
	out := make([]domain.TorrentRelease, 0, len(feed.Channel.Items))
	for _, item := range feed.Channel.Items {
		pageLink := strings.TrimSpace(item.Link)
		if pageLink == "" {
			pageLink = strings.TrimSpace(item.Torrent.Link)
		}
		torrentURL := resolveURL(base, item.Enclosure.URL)
		hash, ok := extractFeedHash(pageLink, torrentURL)
		if !ok {
			continue
		}
		size := parseInt64(item.Torrent.ContentLength)
		if size <= 0 {
			size = parseInt64(item.Enclosure.Length)
		}
		if size < 0 {
			size = 0
		}
		pubStr := strings.TrimSpace(item.Torrent.PubDate)
		if pubStr == "" {
			pubStr = strings.TrimSpace(item.PubDate)
		}
		pub, _ := parseMikanTime(pubStr)
		out = append(out, domain.TorrentRelease{
			Hash:      hash,
			Title:     strings.TrimSpace(item.Title),
			Size:      size,
			Published: pub,
			Torrent:   torrentURL,
			Magnet:    "magnet:?xt=urn:btih:" + hash,
			Page:      resolveURL(base, pageLink),
		})
	}
	return out, nil
}

func extractFeedHash(pageLink, torrentURL string) (string, bool) {
	if h, ok := magnetHash(pageLink); ok {
		return h, true
	}
	if m := reEpisodeHash.FindStringSubmatch(pageLink); len(m) > 1 {
		if h, ok := normalizeHash(m[1]); ok {
			return h, true
		}
	}
	if m := reTorrentHash.FindStringSubmatch(torrentURL); len(m) > 1 {
		if h, ok := normalizeHash(m[1]); ok {
			return h, true
		}
	}
	return "", false
}

func parseInt64(s string) int64 {
	v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func parseMikanTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC1123Z, time.RFC1123} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	for _, layout := range []string{
		"2006-01-02T15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006/01/02 15:04",
		"2006-01-02 15:04",
	} {
		if t, err := time.ParseInLocation(layout, s, beijingZone); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// joinMikan merges page entries and feed entries by info hash: Group comes
// from the page, everything else prefers the feed, and entries present in only
// one source are preserved.
func joinMikan(page, feed []domain.TorrentRelease) []domain.TorrentRelease {
	byHash := make(map[string]domain.TorrentRelease, len(page))
	pageOrder := make([]string, 0, len(page))
	for _, r := range page {
		h, ok := normalizeHash(r.Hash)
		if !ok {
			continue
		}
		r.Hash = h
		if prev, exists := byHash[h]; exists {
			if prev.Group == "" && r.Group != "" {
				prev.Group = r.Group
				byHash[h] = prev
			}
			continue
		}
		byHash[h] = r
		pageOrder = append(pageOrder, h)
	}

	out := make([]domain.TorrentRelease, 0, len(feed)+len(pageOrder))
	used := make(map[string]struct{}, len(feed))
	for _, f := range feed {
		h, ok := normalizeHash(f.Hash)
		if !ok {
			continue
		}
		if _, dup := used[h]; dup {
			continue
		}
		used[h] = struct{}{}
		f.Hash = h
		if p, ok := byHash[h]; ok {
			f.Group = p.Group
			if p.Magnet != "" {
				f.Magnet = p.Magnet
			}
			if f.Title == "" {
				f.Title = p.Title
			}
			if f.Size == 0 {
				f.Size = p.Size
			}
			if f.Published.IsZero() {
				f.Published = p.Published
			}
			if f.Torrent == "" {
				f.Torrent = p.Torrent
			}
			if f.Page == "" {
				f.Page = p.Page
			}
		}
		out = append(out, f)
	}
	for _, h := range pageOrder {
		if _, ok := used[h]; ok {
			continue
		}
		out = append(out, byHash[h])
	}
	return out
}
