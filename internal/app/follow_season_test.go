package app

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
	"utsuri/internal/parser"
	"utsuri/internal/release"
	"utsuri/internal/store/sqlite"
)

// The second season of a show, followed for its whole run through the real
// Mikan client: numbered on from the first, off the air for a week, two
// episodes in another, a correction, an outage of the site and a restart.
func TestFollowSeason(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		japan := time.FixedZone("JST", 9*3600)
		start := time.Now().In(japan).AddDate(0, 0, 3)
		weeks := []int{0, 1, 3, 4, 4, 5, 6}
		last := len(weeks) - 1
		aired := func(i int) time.Time {
			y, m, d := start.AddDate(0, 0, 7*weeks[i]).Date()
			return time.Date(y, m, d, 23, 30, 0, 0, japan)
		}
		type item struct {
			at    time.Time
			group string
			title string
			hash  string
		}
		var items []item
		add := func(at time.Time, group, title string) string {
			hash := fmt.Sprintf("%040x", len(items)+1)
			items = append(items, item{at, group, title, hash})
			return hash
		}
		add(start.AddDate(0, 0, -200), "星组", "[星组] 星海 [01-12][合集][1080p][简日双语]")
		var want []string
		for i := range weeks {
			n := i + 13
			add(aired(i).Add(2*time.Hour), "快组", fmt.Sprintf("[快组] 星海 第二季 - %02d [1080p][CHS]", n))
			add(aired(i).Add(9*time.Hour), "星组", fmt.Sprintf("[星组] 星海 第二季 / Hoshiumi [%02d][1080p][繁日雙語]", n))
			want = append(want, add(aired(i).Add(10*time.Hour), "星组", fmt.Sprintf("[星组] 星海 第二季 / Hoshiumi [%02d][1080p][简日双语]", n)))
			if i == 1 {
				add(aired(i).Add(60*time.Hour), "星组", "[星组] 星海 第二季 / Hoshiumi [14v2][1080p][简日双语]")
			}
		}
		add(aired(last).AddDate(0, 0, 20), "星组", "[星组] 星海 第二季 [13-19][合集][1080p][简日双语]")

		var requests atomic.Int32
		transport := subjectHTTP(func(r *http.Request) (int, string) {
			now := time.Now()
			if strings.HasSuffix(r.URL.Host, "bgm.tv") {
				if r.URL.Path == "/v0/episodes" {
					var rows []string
					for i := range weeks {
						rows = append(rows, fmt.Sprintf(`{"id":%d,"type":0,"ep":%d,"sort":%d,"airdate":%q}`, i+1, i+1, i+13, aired(i).Format(time.DateOnly)))
					}
					return 200, `{"data":[` + strings.Join(rows, ",") + `]}`
				}
				return 200, `{"name":"Hoshiumi 2","name_cn":"星海 第二季","eps":7}`
			}
			requests.Add(1)
			if now.After(aired(2)) && now.Before(aired(2).Add(20*time.Hour)) {
				return 503, ""
			}
			switch r.URL.Path {
			case "/Home/Search":
				return 200, `<a href="/Home/Bangumi/42">星海</a>`
			case "/Home/Bangumi/42":
				var b strings.Builder
				b.WriteString(`<a href="https://bgm.tv/subject/7">bgm</a>`)
				for id, group := range []string{"快组", "星组"} {
					fmt.Fprintf(&b, `<div class="subgroup-text" id="%d"><a href="/Home/PublishGroup/%d">%s</a></div><table><tbody>`, id+1, id+1, group)
					for _, v := range items {
						if v.group == group && !v.at.After(now) {
							fmt.Fprintf(&b, `<tr><td><input data-magnet="magnet:?xt=urn:btih:%s" /></td><td><a class="magnet-link-wrap" href="/Home/Episode/%s">%s</a></td><td>1GB</td><td>%s</td></tr>`,
								v.hash, v.hash, v.title, v.at.In(time.FixedZone("CST", 8*3600)).Format("2006/01/02 15:04"))
						}
					}
					b.WriteString(`</tbody></table>`)
				}
				return 200, b.String()
			case "/RSS/Bangumi":
				return 200, `<rss version="2.0"><channel></channel></rss>`
			}
			return 404, ""
		})

		db, err := sqlite.Open(t.Context(), ":memory:", sqlite.Options{Key: parser.MatchKey})
		followOK(t, err)
		defer db.Close()
		dl := &followDownloads{}
		var offers []float64
		open := func() (a *App, stop func()) {
			client := &http.Client{Transport: transport}
			a = New(Deps{Catalog: db, Follows: db, Downloads: dl, Bangumi: &bangumi.Client{HTTP: client}, Releases: &release.Client{HTTP: client}})
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() {
				defer close(done)
				a.RunFollows(ctx, func(e domain.FollowEvent) {
					if e.Kind == domain.FollowOffers {
						offers = append(offers, e.Episode)
					}
				})
			}()
			return a, func() { cancel(); <-done }
		}
		a, stop := open()
		dir := t.TempDir()
		_, err = a.AddRoot(t.Context(), dir)
		followOK(t, err)
		followOK(t, a.SaveFollow(t.Context(), domain.Follow{Subject: domain.Subject{ID: 7, Title: "星海 第二季"}, Auto: true, Root: dir, Rule: domain.FollowRule{Group: "星组", Resolution: "1080p", Language: "zh-Hans"}}))

		taken := func() (hashes []string) {
			dl.mu.Lock()
			defer dl.mu.Unlock()
			for _, r := range dl.requests {
				hashes = append(hashes, strings.TrimPrefix(r.Magnet, "magnet:?xt=urn:btih:"))
				if r.Folder != filepath.Join(dir, "星海 第二季") || r.Subject != 7 {
					t.Fatalf("download %+v", r)
				}
			}
			return hashes
		}
		until := func(at time.Time) { time.Sleep(time.Until(at)); synctest.Wait() }
		for i := range weeks {
			if i == 4 {
				continue // the same evening as the one before
			}
			n := i + 1
			if i == 3 {
				n = 5
			}
			until(aired(i).Add(9*time.Hour + 50*time.Minute))
			if got := taken(); !slices.Equal(got, want[:i]) {
				t.Fatalf("before the group released episode %d: %v", i+1, got)
			}
			if i == 5 { // closed while the episode comes out
				stop()
				until(aired(i).Add(40 * time.Hour))
				a, stop = open()
				until(time.Now().Add(time.Minute))
			}
			wait := 45 * time.Minute
			if i == 2 {
				wait = 11 * time.Hour
			}
			until(aired(i).Add(10*time.Hour + wait))
			if got := taken(); !slices.Equal(got, want[:n]) {
				t.Fatalf("after episode %d: %v", i+1, got)
			}
		}
		until(aired(last).AddDate(0, 0, 30))
		if got := taken(); !slices.Equal(got, want) || !slices.Equal(offers, []float64{2}) {
			t.Fatalf("season: %v, offers %v", got, offers)
		}
		all, err := a.Follows(t.Context())
		followOK(t, err)
		if len(all) != 1 || !a.FollowComplete(all[0]) || len(all[0].Unsure) != 0 {
			t.Fatalf("follow %+v", all)
		}
		before := requests.Load()
		until(time.Now().AddDate(0, 0, 10))
		if requests.Load() != before {
			t.Errorf("%d requests after the last episode", requests.Load()-before)
		}
		t.Logf("%d requests in the season", before)
		stop()
	})
}
