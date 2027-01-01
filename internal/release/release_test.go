package release

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/domain"
)

// Compile-time check against app.Releases without importing app.
var _ interface {
	Find(context.Context, int, []string) ([]domain.TorrentRelease, error)
	Search(context.Context, string) ([]domain.TorrentRelease, error)
	Torrent(context.Context, string) ([]byte, error)
} = (*Client)(nil)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func httpResp(status int, body string, headers ...string) *http.Response {
	h := make(http.Header)
	for i := 0; i+1 < len(headers); i += 2 {
		h.Set(headers[i], headers[i+1])
	}
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

const (
	hashA = "442684dea8f3ec33d30f22653a6240be1e1bd3a5"
	hashB = "c9ef9cb58fd959e961dba8d9c3efde08597ed59f" // base32: ZHXZZNMP3FM6SYO3VDM4H366BBMX5VM7
	hashC = "90b8e954575d0959df8536e443fbbbf4466e8964"
	hashD = "b13e00e0202866a3f0cda26addb8d4b4546fdd33"
	b32B  = "ZHXZZNMP3FM6SYO3VDM4H366BBMX5VM7"
)

func newTestClient(t *testing.T, rt roundTripFunc) *Client {
	t.Helper()
	return &Client{
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if got := r.Header.Get("User-Agent"); got != "utsuri" {
				t.Errorf("User-Agent = %q, want utsuri", got)
			}
			return rt(r)
		})},
		MikanBase:  "https://mikan.test",
		GardenBase: "https://garden.test",
	}
}

func TestFindExactSubjectMatchAndGroupJoin(t *testing.T) {
	// Search returns S2 (3822) and S1 (3519) plus a near-prefix subject (9999 -> 4306990).
	searchHTML := `<ul>
		<li><a href="/Home/Bangumi/3822">Medalist S2</a></li>
		<li><a href="/Home/Bangumi/9999">Prefix Subject</a></li>
		<li><a href="/Home/Bangumi/3519">Medalist S1</a></li>
	</ul>`
	page3822 := `<a href="https://bgm.tv/subject/550001">bgm</a>`
	page9999 := `<a href="http://chii.in/subject/4306990">bgm</a>`
	page3519 := `
		<p><a href="http://bangumi.tv/subject/430699">Bangumi</a></p>
		<div class="subgroup-text" id="202">
			&#x751F;&#x8089;/&#x4E0D;&#x660E;&#x5B57;&#x5E55; <a class="mikan-rss" href="/RSS/Bangumi?bangumiId=3519&subgroupid=202"><i></i></a>
		</div>
		<table><tbody>
			<tr>
				<td><input data-magnet="magnet:?xt=urn:btih:` + strings.ToUpper(hashC) + `&amp;tr=udp%3A%2F%2Ftracker.test" /></td>
				<td><a class="magnet-link-wrap" href="/Home/Episode/` + hashC + `">Raw Release</a></td>
				<td>7.6GB</td><td>2025/06/10 12:10</td>
				<td><a href="/Download/20250610/` + hashC + `.torrent">dl</a></td>
			</tr>
		</tbody></table>
		<div class="subgroup-text" id="370">
			<a href="/Home/PublishGroup/223">&#x55B5;&#x840C;&#x5976;&#x8336;&#x5C4B; &amp; LoliHouse</a>
			<a class="mikan-rss" href="/RSS/Bangumi?bangumiId=3519&subgroupid=370"><i></i></a>
		</div>
		<table><tbody>
			<tr>
				<td><input data-magnet="magnet:?xt=urn:btih:` + b32B + `&amp;tr=udp%3A%2F%2Ft.test" /></td>
				<td><a class="magnet-link-wrap" href="/Home/Episode/` + hashB + `">Ep 13 Page Title</a></td>
				<td>523.67 MB</td><td>2025/03/30 22:25</td>
				<td><a href="/Download/20250330/` + hashB + `.torrent">dl</a></td>
			</tr>
			<tr>
				<td><input data-magnet="magnet:?xt=urn:btih:` + hashD + `" /></td>
				<td><a class="magnet-link-wrap" href="/Home/Episode/` + hashD + `">Page Only &amp; Special</a></td>
				<td>3.5 GB</td><td>2025/06/04 19:25</td>
				<td><a href="/Download/20250604/` + hashD + `.torrent">dl</a></td>
			</tr>
			<tr>
				<td><input data-magnet="magnet:?xt=urn:btih:not-a-valid-hash" /></td>
			</tr>
		</tbody></table>`

	// Feed has hashC (unknown group on page), hashB (named group on page),
	// hashA (feed-only, missing on page), plus a duplicate hashB and a broken hash.
	feedXML := `<?xml version="1.0" encoding="utf-8"?><rss version="2.0"><channel>
		<item>
			<title>Feed Ep 13</title>
			<link>https://mikan.test/Home/Episode/` + hashB + `</link>
			<torrent xmlns="https://mikanani.me/0.1/">
				<contentLength>549107776</contentLength>
				<pubDate>2025-03-30T22:25:11.73</pubDate>
			</torrent>
			<enclosure type="application/x-bittorrent" length="549107776" url="https://mikan.test/Download/20250330/` + hashB + `.torrent" />
		</item>
		<item>
			<title>Duplicate Ep 13</title>
			<link>https://mikan.test/Home/Episode/` + strings.ToUpper(hashB) + `</link>
			<torrent xmlns="https://mikanani.me/0.1/"><contentLength>123</contentLength><pubDate>2025-03-30T22:25:11.73</pubDate></torrent>
		</item>
		<item>
			<title>Feed Only Ep</title>
			<link>https://mikan.test/Home/Episode/` + hashA + `</link>
			<torrent xmlns="https://mikanani.me/0.1/">
				<contentLength>725509760</contentLength>
				<pubDate>2025-04-04T01:31:02.265997</pubDate>
			</torrent>
			<enclosure type="application/x-bittorrent" length="725509760" url="https://mikan.test/Download/20250404/` + hashA + `.torrent" />
		</item>
		<item>
			<title>Raw Pack</title>
			<link>https://mikan.test/Home/Episode/` + hashC + `</link>
			<torrent xmlns="https://mikanani.me/0.1/">
				<contentLength>8160437760</contentLength>
				<pubDate>2025-06-10T12:10:00</pubDate>
			</torrent>
			<enclosure type="application/x-bittorrent" length="8160437760" url="https://mikan.test/Download/20250610/` + hashC + `.torrent" />
		</item>
		<item>
			<title>Invalid Hash Entry</title>
			<link>https://mikan.test/Home/Episode/short</link>
		</item>
	</channel></rss>`

	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "garden.test" {
			t.Fatal("Anime Garden should not be called when Mikan matched")
		}
		switch r.URL.RequestURI() {
		case "/Home/Search?searchstr=" + url.QueryEscape("金牌得主"):
			return httpResp(200, searchHTML), nil
		case "/Home/Bangumi/3822":
			return httpResp(200, page3822), nil
		case "/Home/Bangumi/9999":
			return httpResp(200, page9999), nil
		case "/Home/Bangumi/3519":
			return httpResp(200, page3519), nil
		case "/RSS/Bangumi?bangumiId=3519":
			return httpResp(200, feedXML), nil
		default:
			t.Fatalf("unexpected request: %s", r.URL.String())
			return nil, nil
		}
	})

	got, err := c.Find(t.Context(), 430699, []string{"金牌得主"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("len = %d, want 4: %+v", len(got), got)
	}

	// Newest first: hashC (Jun 10) -> hashD (Jun 4) -> hashA (Apr 4) -> hashB (Mar 30).
	wantHashes := []string{hashC, hashD, hashA, hashB}
	for i, wh := range wantHashes {
		if got[i].Hash != wh {
			t.Fatalf("got[%d].Hash = %s, want %s", i, got[i].Hash, wh)
		}
	}

	// hashC: unknown group "生肉/不明字幕" -> "", feed fields win, Beijing time -> UTC.
	if got[0].Group != "" || got[0].Title != "Raw Pack" || got[0].Size != 8160437760 {
		t.Errorf("got[0] = %+v", got[0])
	}
	wantT0 := time.Date(2025, 6, 10, 4, 10, 0, 0, time.UTC)
	if !got[0].Published.Equal(wantT0) {
		t.Errorf("got[0].Published = %v, want %v", got[0].Published, wantT0)
	}

	// hashD: page-only entry still listed with group, title, size, date, torrent.
	if got[1].Group != "喵萌奶茶屋 & LoliHouse" || got[1].Title != "Page Only & Special" ||
		got[1].Size != int64(3.5*(1<<30)) || got[1].Torrent != "https://mikan.test/Download/20250604/"+hashD+".torrent" {
		t.Errorf("got[1] = %+v", got[1])
	}

	// hashA: feed-only entry still listed with empty group and synthetic magnet.
	if got[2].Group != "" || got[2].Title != "Feed Only Ep" || got[2].Magnet != "magnet:?xt=urn:btih:"+hashA {
		t.Errorf("got[2] = %+v", got[2])
	}
	wantT2 := time.Date(2025, 4, 3, 17, 31, 2, 265997000, time.UTC)
	if !got[2].Published.Equal(wantT2) {
		t.Errorf("got[2].Published = %v, want %v", got[2].Published, wantT2)
	}

	// hashB: base32 magnet joined with hex feed item; Group from page, Title/Size/Torrent from feed.
	if got[3].Ambiguous || got[3].Group != "喵萌奶茶屋 & LoliHouse" || got[3].Title != "Feed Ep 13" ||
		got[3].Size != 549107776 || !strings.Contains(got[3].Magnet, b32B) {
		t.Errorf("got[3] = %+v", got[3])
	}
}

func TestSeasonStrippedSearchAndNameOrder(t *testing.T) {
	var queries []string
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/Home/Search" {
			q := r.URL.Query().Get("searchstr")
			queries = append(queries, q)
			if q == "Medalist" {
				return httpResp(200, `<a href="/Home/Bangumi/3822">S2</a>`), nil
			}
			return httpResp(200, `<ul></ul>`), nil
		}
		if r.URL.Path == "/Home/Bangumi/3822" {
			return httpResp(200, `<a href="https://bgm.tv/subject/550001">bgm</a>`), nil
		}
		if r.URL.Path == "/RSS/Bangumi" {
			return httpResp(200, `<rss><channel><item><title>S2E1</title><link>https://mikan.test/Home/Episode/`+hashA+`</link></item></channel></rss>`), nil
		}
		return httpResp(404, ""), nil
	})

	got, err := c.Find(t.Context(), 550001, []string{"金牌得主 第二季", "Medalist 2nd Season", "Should Not Reach"})
	if err != nil || len(got) != 1 || got[0].Hash != hashA {
		t.Fatalf("got = %+v, err = %v", got, err)
	}
	wantQueries := []string{"金牌得主 第二季", "金牌得主", "Medalist 2nd Season", "Medalist"}
	if !slices.Equal(queries, wantQueries) {
		t.Fatalf("queries = %v, want %v", queries, wantQueries)
	}

	// Verify Season N stripping variants.
	for _, tc := range [][2]string{
		{"金牌得主 第二季", "金牌得主"},
		{"金牌得主 第2期", "金牌得主"},
		{"Medalist 2nd Season", "Medalist"},
		{"Medalist Season 2", "Medalist"},
		{"Medalist: Season 3 Part 2", "Medalist"},
		{"Medalist (Season 2)", "Medalist"},
		{"第二季", ""},
		{"Steins;Gate 0", "Steins;Gate 0"},
	} {
		if got := stripSeason(tc[0]); got != tc[1] {
			t.Errorf("stripSeason(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
	if got := searchTerms([]string{"Season 2", "  ", "第二季"}); !slices.Equal(got, []string{"Season 2", "第二季"}) {
		t.Errorf("searchTerms = %v", got)
	}
}

func TestCandidateLimitAndConcurrency(t *testing.T) {
	// 10 candidates returned by search; at most 6 should be fetched, 2 at a time.
	var searchBuf strings.Builder
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&searchBuf, `<a href="/Home/Bangumi/%d">s%d</a>`, i, i)
	}
	var inFlight, maxInFlight, fetched atomic.Int32
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once

	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/Home/Search":
			return httpResp(200, searchBuf.String()), nil
		case "/resources":
			return httpResp(200, `{"status":"OK","resources":[],"pagination":{"page":1,"pageSize":100,"complete":true}}`), nil
		}
		if strings.HasPrefix(r.URL.Path, "/Home/Bangumi/") {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			n := fetched.Add(1)
			// Synchronize the first pair so both are guaranteed to overlap.
			if n <= 2 {
				entered <- struct{}{}
				<-release
			}
			inFlight.Add(-1)
			return httpResp(200, `<a href="https://bgm.tv/subject/999">other</a>`), nil
		}
		return httpResp(404, ""), nil
	})

	done := make(chan error, 1)
	go func() {
		_, err := c.Find(t.Context(), 12345, []string{"Many"})
		done <- err
	}()
	// Wait until 2 candidate requests are in-flight concurrently, then release them.
	<-entered
	<-entered
	releaseOnce.Do(func() { close(release) })

	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := fetched.Load(); got != maxMikanCandidates {
		t.Fatalf("fetched = %d, want %d", got, maxMikanCandidates)
	}
	if got := maxInFlight.Load(); got != 2 {
		t.Fatalf("maxInFlight = %d, want 2", got)
	}
}

func TestAnimeGardenPaginationAndFilter(t *testing.T) {
	// Test max 5 pages cap when complete stays false, type filtering, base32, size in bytes.
	var pages []int
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "mikan.test" {
			return httpResp(200, `<ul></ul>`), nil
		}
		if r.URL.Path != "/resources" || r.URL.Query().Get("subject") != "430699" || r.URL.Query().Get("pageSize") != "100" {
			t.Fatalf("unexpected garden request: %s", r.URL.String())
		}
		p := 1
		if ps := r.URL.Query().Get("page"); ps != "" {
			var err error
			p, err = strconv.Atoi(ps)
			if err != nil {
				t.Fatal(err)
			}
		}
		pages = append(pages, p)
		hashHex := fmt.Sprintf("%040x", p)
		kind := "动画"
		if p == 2 {
			kind = "合集"
		}
		// Include an ignored type ("音乐"), a base32 magnet on page 1, and a bad magnet.
		body := fmt.Sprintf(`{"status":"OK","resources":[
			{"title":"Ep %d","href":"https://dmhy.test/%d","type":"%s","magnet":"magnet:?xt=urn:btih:%s","size":%d,"createdAt":"2025-04-0%dT10:00:00Z","fansub":{"name":"Group%d"}},
			{"title":"OST %d","href":"https://dmhy.test/ost","type":"音乐","magnet":"magnet:?xt=urn:btih:%040x","size":999,"createdAt":"2025-04-09T10:00:00Z","fansub":{"name":"Music"}},
			{"title":"Bad","type":"动画","magnet":"magnet:?xt=urn:btih:bad","size":10,"createdAt":"2025-04-01T00:00:00Z"}
		],"pagination":{"page":%d,"pageSize":100,"complete":false}}`,
			p, p, kind, hashHex, int64(p)*725530624, p, p, p, p+100, p)
		if p == 1 {
			body = fmt.Sprintf(`{"status":"OK","resources":[
				{"title":"Base32 Ep","href":"https://dmhy.test/b32","type":"动画","magnet":"magnet:?xt=urn:btih:%s","size":549138432,"createdAt":"2025-04-01T10:00:00Z","fansub":{"name":"LoliHouse"}}
			],"pagination":{"page":1,"pageSize":100,"complete":false}}`, b32B)
		}
		return httpResp(200, body), nil
	})

	got, err := c.Find(t.Context(), 430699, []string{"Missing"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pages, []int{1, 2, 3, 4, 5}) {
		t.Fatalf("pages = %v, want [1 2 3 4 5]", pages)
	}
	if len(got) != 5 {
		t.Fatalf("len = %d, want 5", len(got))
	}
	// Newest first: page 5 down to page 1.
	if got[0].Title != "Ep 5" || got[0].Size != 5*725530624 || got[0].Group != "Group5" {
		t.Errorf("got[0] = %+v", got[0])
	}
	if got[4].Hash != hashB || got[4].Size != 549138432 || got[4].Group != "LoliHouse" {
		t.Errorf("got[4] = %+v", got[4])
	}

	// Verify pagination stops early when complete=true.
	var earlyPages int
	c2 := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "mikan.test" {
			return httpResp(200, `<ul></ul>`), nil
		}
		earlyPages++
		return httpResp(200, `{"status":"OK","resources":[{"title":"Only","type":"动画","magnet":"magnet:?xt=urn:btih:`+hashA+`","size":100,"createdAt":"2025-04-01T00:00:00Z"}],"pagination":{"page":1,"pageSize":100,"complete":true}}`), nil
	})
	got2, err := c2.Find(t.Context(), 430699, []string{"Missing"})
	if err != nil || len(got2) != 1 || earlyPages != 1 {
		t.Fatalf("earlyPages=%d len=%d err=%v", earlyPages, len(got2), err)
	}
}

func TestFallbackRules(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const (
			agOne   = `{"status":"OK","resources":[{"title":"AG","type":"动画","magnet":"magnet:?xt=urn:btih:` + hashA + `","size":10,"createdAt":"2025-04-01T00:00:00Z"}],"pagination":{"page":1,"pageSize":100,"complete":true}}`
			agEmpty = `{"status":"OK","resources":[],"pagination":{"page":1,"pageSize":100,"complete":true}}`
		)
		cases := []struct {
			name       string
			mikanResp  func() (*http.Response, error)
			gardenResp func() (*http.Response, error)
			wantLen    int
			wantCode   domain.Code
		}{
			{
				name:       "mikan empty, garden ok",
				mikanResp:  func() (*http.Response, error) { return httpResp(200, `<ul></ul>`), nil },
				gardenResp: func() (*http.Response, error) { return httpResp(200, agOne), nil },
				wantLen:    1,
			},
			{
				name:       "mikan empty, garden empty",
				mikanResp:  func() (*http.Response, error) { return httpResp(200, `<ul></ul>`), nil },
				gardenResp: func() (*http.Response, error) { return httpResp(200, agEmpty), nil },
				wantLen:    0,
			},
			{
				name:       "mikan empty, garden fails -> empty without error",
				mikanResp:  func() (*http.Response, error) { return httpResp(200, `<ul></ul>`), nil },
				gardenResp: func() (*http.Response, error) { return httpResp(502, ""), nil },
				wantLen:    0,
			},
			{
				name:       "mikan fails, garden ok -> garden results",
				mikanResp:  func() (*http.Response, error) { return httpResp(503, ""), nil },
				gardenResp: func() (*http.Response, error) { return httpResp(200, agOne), nil },
				wantLen:    1,
			},
			{
				name:       "mikan fails, garden empty -> mikan error",
				mikanResp:  func() (*http.Response, error) { return nil, timeoutErr{} },
				gardenResp: func() (*http.Response, error) { return httpResp(200, agEmpty), nil },
				wantCode:   domain.CodeTimeout,
			},
			{
				name:       "both fail -> mikan error",
				mikanResp:  func() (*http.Response, error) { return nil, timeoutErr{} },
				gardenResp: func() (*http.Response, error) { return httpResp(500, ""), nil },
				wantCode:   domain.CodeTimeout,
			},
		}

		for _, tc := range cases {
			c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "mikan.test" {
					return tc.mikanResp()
				}
				return tc.gardenResp()
			})
			got, err := c.Find(t.Context(), 42, []string{"Show"})
			if tc.wantCode != "" {
				if domain.CodeOf(err) != tc.wantCode {
					t.Errorf("Find %s: err = %v (code %q), want %q", tc.name, err, domain.CodeOf(err), tc.wantCode)
				}
			} else if err != nil || len(got) != tc.wantLen {
				t.Errorf("Find %s: len=%d err=%v, want len=%d nil", tc.name, len(got), err, tc.wantLen)
			}

			// Same rules apply to Search(text).
			cSearch := newTestClient(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "mikan.test" {
					if r.URL.Path != "/RSS/Search" {
						t.Fatalf("unexpected mikan search path: %s", r.URL.Path)
					}
					resp, err := tc.mikanResp()
					if err == nil && resp.StatusCode == 200 {
						return httpResp(200, `<rss><channel></channel></rss>`), nil
					}
					return resp, err
				}
				if r.URL.Path != "/resources" || r.URL.Query().Get("search") != "Show" {
					t.Fatalf("unexpected garden search request: %s", r.URL.String())
				}
				return tc.gardenResp()
			})
			gotS, errS := cSearch.Search(t.Context(), "Show")
			if tc.wantCode != "" {
				if domain.CodeOf(errS) != tc.wantCode {
					t.Errorf("Search %s: err = %v (code %q), want %q", tc.name, errS, domain.CodeOf(errS), tc.wantCode)
				}
			} else if errS != nil || len(gotS) != tc.wantLen {
				t.Errorf("Search %s: len=%d err=%v, want len=%d nil", tc.name, len(gotS), errS, tc.wantLen)
			}
		}
	})
}

func TestRetriesLimitsErrorsAndNoSearchLeak(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const secret = "SecretAnimeQueryXYZ"

		// 5xx retries once and succeeds on second attempt.
		var calls int
		c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return httpResp(503, ""), nil
			}
			return httpResp(200, `<rss><channel><item><title>OK</title><link>https://mikan.test/Home/Episode/`+hashA+`</link></item></channel></rss>`), nil
		})
		got, err := c.Search(t.Context(), secret)
		if err != nil || len(got) != 1 || calls != 2 {
			t.Fatalf("5xx retry: calls=%d len=%d err=%v", calls, len(got), err)
		}

		// 4xx does NOT retry, returns CodeUnavailable, and does not leak search text.
		calls = 0
		c403 := newTestClient(t, func(r *http.Request) (*http.Response, error) {
			calls++
			return httpResp(403, ""), nil
		})
		_, err = c403.Search(t.Context(), secret)
		if domain.CodeOf(err) != domain.CodeUnavailable || calls != 2 { // 1 mikan + 1 garden, neither retried
			t.Fatalf("4xx: calls=%d err=%v", calls, err)
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked search text: %v", err)
		}

		// Network error retries once, returns CodeUnavailable, strips *url.Error so search text never leaks.
		calls = 0
		cNet := newTestClient(t, func(r *http.Request) (*http.Response, error) {
			calls++
			return nil, &url.Error{Op: "Get", URL: r.URL.String(), Err: errors.New("connection reset")}
		})
		_, err = cNet.Search(t.Context(), secret)
		if domain.CodeOf(err) != domain.CodeUnavailable || calls != 4 { // 2 mikan + 2 garden
			t.Fatalf("net err: calls=%d err=%v", calls, err)
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "searchstr") {
			t.Fatalf("error leaked search text: %v", err)
		}

		// Unreadable RSS -> CodeUnavailable.
		cBadXML := newTestClient(t, func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "mikan.test" {
				return httpResp(200, `<html>blocked</html>`), nil
			}
			return httpResp(200, `{bad json`), nil
		})
		_, err = cBadXML.Search(t.Context(), secret)
		if domain.CodeOf(err) != domain.CodeUnavailable {
			t.Fatalf("bad xml: err=%v", err)
		}

		// Page size cap (4 MiB).
		cBigPage := newTestClient(t, func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "mikan.test" {
				return httpResp(200, `<a href="/Home/Bangumi/1">a</a>`+strings.Repeat("a", pageLimit+1)), nil
			}
			return httpResp(200, `{"status":"OK","resources":[],"pagination":{"page":1,"pageSize":100,"complete":true}}`), nil
		})
		_, err = cBigPage.Find(t.Context(), 1, []string{"Big"})
		if domain.CodeOf(err) != domain.CodeUnavailable {
			t.Fatalf("big page: err=%v", err)
		}

		// Feed size cap (16 MiB).
		cBigFeed := newTestClient(t, func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "mikan.test" {
				return httpResp(200, strings.Repeat("a", feedLimit+1)), nil
			}
			return httpResp(200, `{"status":"OK","resources":[],"pagination":{"page":1,"pageSize":100,"complete":true}}`), nil
		})
		_, err = cBigFeed.Search(t.Context(), "Big")
		if domain.CodeOf(err) != domain.CodeUnavailable {
			t.Fatalf("big feed: err=%v", err)
		}
	})
}

func TestCancel(t *testing.T) {
	started := make(chan struct{})
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := c.Find(ctx, 1, []string{"Slow"})
		done <- err
	}()
	<-started
	cancel()
	err := <-done
	if domain.CodeOf(err) != domain.CodeCanceled {
		t.Fatalf("cancel: err=%v (code %q), want CodeCanceled", err, domain.CodeOf(err))
	}
}

func TestTorrentHostRulesAndLimits(t *testing.T) {
	var otherHostHit atomic.Bool
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "mikan.test" {
			otherHostHit.Store(true)
			return httpResp(200, "d8:announce0:e"), nil
		}
		switch r.URL.Path {
		case "/Download/ok.torrent":
			return httpResp(200, "d4:infod4:name1:aee"), nil
		case "/Download/same-redir.torrent":
			return httpResp(302, "", "Location", "https://mikan.test/Download/ok.torrent"), nil
		case "/Download/evil-redir.torrent":
			return httpResp(302, "", "Location", "https://evil.test/Download/ok.torrent"), nil
		case "/Download/http-redir.torrent":
			return httpResp(302, "", "Location", "http://mikan.test/Download/ok.torrent"), nil
		case "/Download/html.torrent":
			return httpResp(200, "<html>not a torrent</html>"), nil
		case "/Download/huge.torrent":
			return httpResp(200, "d"+strings.Repeat("x", torrentLimit)), nil
		default:
			return httpResp(404, ""), nil
		}
	})

	data, err := c.Torrent(t.Context(), "https://mikan.test/Download/ok.torrent")
	if err != nil || string(data) != "d4:infod4:name1:aee" {
		t.Fatalf("ok torrent: data=%q err=%v", data, err)
	}
	data, err = c.Torrent(t.Context(), "https://mikan.test/Download/same-redir.torrent")
	if err != nil || string(data) != "d4:infod4:name1:aee" {
		t.Fatalf("same-host redirect: data=%q err=%v", data, err)
	}

	for _, bad := range []string{
		"http://mikan.test/Download/ok.torrent",
		"https://evil.test/Download/ok.torrent",
		"https://sub.mikan.test/Download/ok.torrent",
		"https://mikan.test:8443/Download/ok.torrent",
		"https://user@mikan.test/Download/ok.torrent",
		"/Download/ok.torrent",
	} {
		if _, err := c.Torrent(t.Context(), bad); domain.CodeOf(err) != domain.CodeInvalidArgument {
			t.Errorf("Torrent(%q): err=%v, want CodeInvalidArgument", bad, err)
		}
	}

	for _, path := range []string{
		"https://mikan.test/Download/evil-redir.torrent",
		"https://mikan.test/Download/http-redir.torrent",
		"https://mikan.test/Download/html.torrent",
		"https://mikan.test/Download/huge.torrent",
	} {
		if _, err := c.Torrent(t.Context(), path); domain.CodeOf(err) != domain.CodeUnavailable {
			t.Errorf("Torrent(%q): err=%v, want CodeUnavailable", path, err)
		}
	}
	if otherHostHit.Load() {
		t.Fatal("Torrent followed a redirect to another host")
	}
}

func TestSubjectDiskCacheAndMemoryCache(t *testing.T) {
	dir := t.TempDir()
	// Pre-seed a corrupt cache file to verify it is tolerated.
	if err := os.WriteFile(filepath.Join(dir, subjectsFile), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	counts := map[string]int{}
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		counts[r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/Home/Search":
			if r.URL.Query().Get("searchstr") == "Hit" {
				return httpResp(200, `<a href="/Home/Bangumi/77">Hit</a>`), nil
			}
			return httpResp(200, `<ul></ul>`), nil
		case "/Home/Bangumi/77":
			return httpResp(200, `<a href="https://bgm.tv/subject/700">bgm</a>`), nil
		case "/RSS/Bangumi":
			return httpResp(200, `<rss><channel><item><title>E1</title><link>https://mikan.test/Home/Episode/`+hashA+`</link></item></channel></rss>`), nil
		case "/resources":
			return httpResp(200, `{"status":"OK","resources":[],"pagination":{"page":1,"pageSize":100,"complete":true}}`), nil
		}
		return httpResp(404, ""), nil
	})

	c1 := newTestClient(t, rt)
	c1.Dir = dir
	c1.Now = func() time.Time { return now }

	// A miss is not stored.
	if got, err := c1.Find(t.Context(), 701, []string{"Miss"}); err != nil || len(got) != 0 {
		t.Fatalf("miss: got=%v err=%v", got, err)
	}
	// A hit overwrites the corrupt file and caches page+feed in memory.
	if got, err := c1.Find(t.Context(), 700, []string{"Hit"}); err != nil || len(got) != 1 {
		t.Fatalf("hit: got=%v err=%v", got, err)
	}
	// Second call within 5 minutes uses memory cache: zero additional HTTP calls.
	now = now.Add(cacheTTL - time.Second)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := c1.Find(t.Context(), 700, []string{"Hit"})
			if err != nil || len(got) != 1 {
				t.Errorf("concurrent cached Find: got=%v err=%v", got, err)
				return
			}
			got[0].Title = "mutated"
		}()
	}
	wg.Wait()
	if counts["/Home/Search"] != 2 || counts["/Home/Bangumi/77"] != 1 || counts["/RSS/Bangumi"] != 1 {
		t.Fatalf("unexpected counts while fresh: %v", counts)
	}

	// After 5 minutes, page and feed are refreshed, but /Home/Search is NOT called again.
	now = now.Add(2 * time.Second)
	got, err := c1.Find(t.Context(), 700, []string{"Hit"})
	if err != nil || len(got) != 1 || got[0].Title != "E1" {
		t.Fatalf("after TTL: got=%+v err=%v", got, err)
	}
	if counts["/Home/Search"] != 2 || counts["/Home/Bangumi/77"] != 2 || counts["/RSS/Bangumi"] != 2 {
		t.Fatalf("unexpected counts after TTL: %v", counts)
	}

	// A new Client using the same Dir skips /Home/Search for 700 (persisted hit),
	// but still searches for 701 (miss was not stored).
	c2 := newTestClient(t, rt)
	c2.Dir = dir
	c2.Now = func() time.Time { return now }
	if got, err := c2.Find(t.Context(), 700, nil); err != nil || len(got) != 1 {
		t.Fatalf("persisted hit: got=%v err=%v", got, err)
	}
	if counts["/Home/Search"] != 2 {
		t.Fatalf("persisted hit should not search: %v", counts)
	}
	if _, err := c2.Find(t.Context(), 701, []string{"Miss"}); err != nil {
		t.Fatal(err)
	}
	if counts["/Home/Search"] != 3 {
		t.Fatalf("miss should not be cached on disk: %v", counts)
	}

	// Verify memory cache stays bounded at maxCacheEntries.
	for i := range maxCacheEntries + 10 {
		now = now.Add(time.Millisecond)
		c1.cacheSet(fmt.Sprintf("k%d", i), i)
	}
	c1.mu.Lock()
	n := len(c1.cache)
	c1.mu.Unlock()
	if n > maxCacheEntries {
		t.Fatalf("cache grew to %d, want <= %d", n, maxCacheEntries)
	}
}

func TestFindRechecksCachedSubject(t *testing.T) {
	const feed = `<rss><channel><item><title>Show [01]</title><link>/Home/Episode/` + hashA + `</link></item></channel></rss>`
	for _, tc := range []struct {
		name, page, query, wantID string
	}{
		{"rediscover", `<a href="https://bgm.tv/subject/701">other</a>`, "Show", "88"},
		{"no replacement", `<a href="https://bgm.tv/subject/701">other</a>`, "Missing", ""},
		{"no names", `<a href="https://bgm.tv/subject/701">other</a>`, "", ""},
		{"unmarked page", `<p>Show</p>`, "Show", "77"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
				switch r.URL.RequestURI() {
				case "/Home/Bangumi/77":
					return httpResp(200, tc.page), nil
				case "/Home/Search?searchstr=Show":
					return httpResp(200, `<a href="/Home/Bangumi/88">Show</a>`), nil
				case "/Home/Search?searchstr=Missing":
					return httpResp(200, `<ul></ul>`), nil
				case "/Home/Bangumi/88":
					return httpResp(200, `<a href="https://bgm.tv/subject/700">Show</a>`), nil
				case "/RSS/Bangumi?bangumiId=" + tc.wantID:
					return httpResp(200, feed), nil
				case "/resources?subject=700&pageSize=100":
					return httpResp(200, `{"resources":[]}`), nil
				}
				t.Errorf("unexpected request: %s", r.URL)
				return httpResp(404, ""), nil
			})
			c.Dir = t.TempDir()
			c.saveSubject(700, "77")
			got, err := c.Find(t.Context(), 700, []string{tc.query})
			if err != nil || (tc.wantID == "" && len(got) != 0) || (tc.wantID != "" && (len(got) != 1 || got[0].Hash != hashA)) {
				t.Fatalf("Find = %+v, err = %v", got, err)
			}
			restarted := &Client{Dir: c.Dir}
			if mem, disk := c.lookupSubject(700), restarted.lookupSubject(700); mem != tc.wantID || disk != tc.wantID {
				t.Errorf("mapping in memory = %q, on disk = %q, want %q", mem, disk, tc.wantID)
			}
		})
	}
}

func TestLateSubjectConflictKeepsNewMapping(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var c *Client
	c = newTestClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/Home/Bangumi/77":
			// Simulate a second lookup finishing before this page arrives.
			c.saveSubject(700, "88")
			return httpResp(200, `<a href="https://bgm.tv/subject/701">other</a>`), nil
		case "/Home/Search":
			cancel()
			return nil, ctx.Err()
		}
		t.Errorf("unexpected request: %s", r.URL)
		return httpResp(404, ""), nil
	})
	c.saveSubject(700, "77")
	if _, err := c.Find(ctx, 700, []string{"Show"}); domain.CodeOf(err) != domain.CodeCanceled {
		t.Fatalf("Find error = %v, want cancellation", err)
	}
	if got := c.lookupSubject(700); got != "88" {
		t.Fatalf("late response overwrote new mapping: %q", got)
	}
}

func TestConflictingEpisodeLabels(t *testing.T) {
	first := domain.TorrentRelease{Hash: hashB, Title: "[A] 星海 [01][1080p]", Group: "A"}
	other := domain.TorrentRelease{Hash: b32B, Title: "[A] 星海 [02][1080p]"}
	same := domain.TorrentRelease{Hash: strings.ToUpper(hashB), Title: "【Ａ】 星海 - １ [1080P]"}
	unknown := domain.TorrentRelease{Hash: hashB}
	flagged := first
	flagged.Ambiguous = true
	for _, tc := range []struct {
		name string
		rows []domain.TorrentRelease
		want bool
	}{
		{"search or garden", finalize([]domain.TorrentRelease{first, other, same}), true},
		{"page", joinMikan([]domain.TorrentRelease{first, other}, nil), true},
		{"feed", joinMikan(nil, []domain.TorrentRelease{other, first}), true},
		{"page and feed", joinMikan([]domain.TorrentRelease{first}, []domain.TorrentRelease{other}), true},
		{"missing first title", joinMikan([]domain.TorrentRelease{unknown, other}, []domain.TorrentRelease{first}), true},
		{"missing first feed title", joinMikan(nil, []domain.TorrentRelease{unknown, first, other}), true},
		{"already flagged", joinMikan([]domain.TorrentRelease{flagged}, []domain.TorrentRelease{same}), true},
		{"format only", joinMikan([]domain.TorrentRelease{first}, []domain.TorrentRelease{same}), false},
		{"missing title", finalize([]domain.TorrentRelease{first, unknown}), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.rows
			if len(got) != 1 || got[0].Hash != hashB || got[0].Ambiguous != tc.want {
				t.Fatalf("got %+v, want one release with Ambiguous=%t", got, tc.want)
			}
		})
	}
}

func TestEpisodeLabelVariants(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"[A] 86 - 01 [1080p]", "[A] 86 - 02 [1080p]", true},
		{"[2025] 星海 [01][1080p]", "[2025] 星海 [02][1080p]", true},
		{"Show_S01E01_1080p", "Show_S01E02_1080p", true},
		{"星海 01", "星海 02", true},
		{"星海 [00]", "星海 [01]", true},
		{"星海 S00E01", "星海 S01E01", true},
		{"星海 第02话", "星海 [02.5]", true},
		{"星海 S01E01", "星海 S02E01", true},
		{"[A] 86 - 01 [1080p]", "【Ａ】86 第１話 [1080P]", false},
		{"[2025] 星海 [01][1080p]", "星海 第1集 [1080p]", false},
		{"[A] 星海 [01v2][1080p]", "星海 - 1 [WebRip 1080p]", false},
		{"星海 S02E01", "星海 EP 1", false},
		{"星海 S02E01.50", "星海 S2E1.5", false},
		{"星海 [1080p]", "星海 [01][1080p]", false},
	} {
		got := finalize([]domain.TorrentRelease{{Hash: hashA, Title: tc.a}, {Hash: hashA, Title: tc.b}})
		if len(got) != 1 || got[0].Ambiguous != tc.want {
			t.Errorf("%q and %q: got %+v, want Ambiguous=%t", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestSearchMikanSuccessAndEmptyInputs(t *testing.T) {
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "garden.test" {
			t.Fatal("Anime Garden should not be called when Mikan Search succeeds")
		}
		if r.URL.RequestURI() != "/RSS/Search?searchstr="+url.QueryEscape("Medalist") {
			t.Fatalf("unexpected request: %s", r.URL.String())
		}
		return httpResp(200, `<rss><channel>
			<item>
				<title>Older</title>
				<link>https://mikan.test/Home/Episode/`+hashA+`</link>
				<torrent xmlns="https://mikanani.me/0.1/"><contentLength>100</contentLength><pubDate>2025-03-01T10:00:00</pubDate></torrent>
				<enclosure url="https://mikan.test/Download/20250301/`+hashA+`.torrent" />
			</item>
			<item>
				<title>Newer</title>
				<link>https://mikan.test/Home/Episode/`+hashB+`</link>
				<torrent xmlns="https://mikanani.me/0.1/"><contentLength>200</contentLength><pubDate>2025-03-02T10:00:00</pubDate></torrent>
				<enclosure url="https://mikan.test/Download/20250302/`+hashB+`.torrent" />
			</item>
		</channel></rss>`), nil
	})
	if got, err := c.Find(t.Context(), 0, []string{"x"}); err != nil || len(got) != 0 {
		t.Fatalf("Find(0): got=%v err=%v", got, err)
	}
	if got, err := c.Search(t.Context(), "   "); err != nil || len(got) != 0 {
		t.Fatalf("Search(blank): got=%v err=%v", got, err)
	}
	got, err := c.Search(t.Context(), "Medalist")
	if err != nil || len(got) != 2 || got[0].Hash != hashB || got[1].Hash != hashA {
		t.Fatalf("Search: got=%+v err=%v", got, err)
	}
}

func TestPopularSearchAndDeletedPage(t *testing.T) {
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/Home/Search":
			return httpResp(200, `<a href="/Home/Bangumi/1">a</a><a href="/Home/Bangumi/2">b</a>`+strings.Repeat(" ", pageLimit+1)), nil
		case "/Home/Bangumi/1":
			return httpResp(404, ""), nil
		case "/Home/Bangumi/2":
			return httpResp(200, `<a href="https://bgm.tv/subject/8">x</a>`), nil
		case "/resources":
			return httpResp(200, `{"status":"OK","resources":[]}`), nil
		case "/RSS/Bangumi":
			return httpResp(200, `<rss><channel><item><link>https://mikan.test/Home/Episode/`+hashA+`</link></item></channel></rss>`), nil
		}
		t.Errorf("unexpected %s", r.URL)
		return httpResp(500, ""), nil
	})
	if l, err := c.Find(t.Context(), 7, []string{"x"}); err != nil || len(l) != 0 {
		t.Fatal("a deleted page is no failure:", l, err)
	}
	if l, err := c.Find(t.Context(), 8, []string{"x"}); err != nil || len(l) != 1 {
		t.Fatal(l, err)
	}
}
