package desktop

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
	"utsuri/internal/schedule"
)

func (d *desk) matchWeek() {
	w, library := d.week.Peek(), d.shelf.Peek()
	if w == nil || w.busy || w.FetchedAt.IsZero() {
		return
	}
	d.run(func(ctx context.Context) func() {
		owned := d.owned(ctx, w.Week)
		return func() {
			if d.shelf.Peek() == library && d.week.Peek() == w && !maps.Equal(w.owned, owned) {
				next := *w
				next.owned = owned
				d.week.Set(&next)
				if r := d.at.Peek(); r.page == pageSubject && owned[r.entry.ID] != 0 {
					d.at.Set(route{page: pageSeries, series: owned[r.entry.ID]})
				}
			}
		}
	})
}

func (d *desk) visitSubject(url string) {
	if ui.SafeToOpen(url) {
		d.c.OpenURL(url)
	}
}

func subjectFacts(sub domain.Subject, series domain.Series) {
	if sub.Score > 0 {
		score := fmt.Sprintf("%.1f 分", sub.Score)
		if sub.Votes > 0 {
			score += fmt.Sprintf("（%d 人评分）", sub.Votes)
		}
		fact("评分", score)
	}
	if original := cmp.Or(series.OriginalTitle, sub.Original); original != "" && original != series.Title {
		fact("原名", original)
	}
	fact("首播", cmp.Or(sub.AirDate, series.AirDate))
	fact("标签", strings.Join(sub.Tags[:min(len(sub.Tags), 4)], "、"))
}

func subjectSummary(text string, expanded *ui.Signal[bool]) {
	if text == "" {
		return
	}
	paragraph := ui.Text(text).Selectable().Style(s.MarginTop(16), s.FontSize(15), s.FixedLineHeight(24), s.MaxLines(func() int {
		if expanded.Get() {
			return 0
		}
		return 4
	}))
	clipped := paragraph.Truncated()
	ui.Show(func() bool { return expanded.Get() || clipped.Get() }, func() {
		ui.Row().Children(func() {
			button(func() string {
				if expanded.Get() {
					return "收起"
				}
				return "展开"
			}, dressing{dress: link}, func() { expanded.Set(!expanded.Peek()) })
		})
	})
}

func (d *desk) subjectPage(e schedule.Entry) {
	initial := domain.Subject{ID: e.ID, Title: e.Title, Original: e.Original, Score: e.Score, Votes: e.Votes, URL: e.URL}
	if !e.AirDate.IsZero() {
		initial.AirDate = e.AirDate.Format(time.DateOnly)
	}
	view := ui.NewSignal(&domain.Metadata{Subject: initial})
	art := ui.NewSignal("")
	failed := ui.NewSignal(false)
	retry := ui.NewSignal(1)
	expanded := ui.NewSignal(false)
	ui.Watch(func() int {
		if !d.prefs.Get().Schedule {
			return 0
		}
		return retry.Get()
	}, func(n, _ int) {
		if n == 0 {
			d.goBack()
			return
		}
		failed.Set(false)
		ctx, cancel := context.WithCancel(d.ctx)
		ui.OnCleanup(cancel)
		d.run(func(context.Context) func() {
			ids, err := d.App.SeriesOfSubjects(ctx, []int{e.ID})
			if id := ids[e.ID]; id != 0 {
				return func() {
					if ctx.Err() == nil && d.at.Peek().entry == e {
						// Replace the public page so Back leads straight to the calendar.
						d.at.Set(route{page: pageSeries, series: id})
					}
				}
			}
			if err != nil {
				d.Logger.Warn("find series", "code", domain.CodeOf(err))
			}
			m, err := d.App.Subject(ctx, e.ID)
			var path string
			if err == nil {
				sub := &m.Subject
				sub.Title = cmp.Or(sub.Title, e.Title)
				sub.Original = cmp.Or(sub.Original, e.Original)
				sub.AirDate = cmp.Or(sub.AirDate, initial.AirDate)
				if sub.Score == 0 {
					sub.Score, sub.Votes = e.Score, e.Votes
				}
				d.c.Post(func() {
					if ctx.Err() == nil {
						view.Set(&m)
					}
				})
				path, err = d.App.SubjectCover(ctx, *sub)
			}
			return func() {
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					failed.Set(true)
					return
				}
				art.Set(path)
			}
		})
	})
	look := toneOf(domain.SeriesID(e.ID))
	ui.ScrollView().Style(cover).Children(func() {
		ui.Box().Children(func() {
			d.backdrop(look, e, stripH)
			ui.DynamicOn(func() float32 {
				if d.room() < 820 {
					return 168
				}
				return 240
			}, func(w float32) {
				ui.Row().Style(s.Align(s.Start), s.Gap(40), s.PaddingLeft(d.edge), s.PaddingRight(edge), s.PaddingTop(pageTop+34), s.PaddingBottom(60)).Children(func() {
					ui.Column().Style(s.Width(w), s.NoShrink(true), s.Gap(20)).Children(func() {
						ui.Box().Style(s.Width(w), s.Height(w*1.5), s.Radius(14), s.Shadow(lift)).Children(func() {
							ui.DynamicOn(art.Get, func(path string) { d.art(look, path, w, w*1.5).Style(cover, s.Radius(14)) })
						})
						ui.Column().Style(s.Gap(6)).Children(func() {
							ui.DynamicOn(view.Get, func(m *domain.Metadata) { subjectFacts(m.Subject, domain.Series{Title: m.Subject.Title}) })
						})
					})
					ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
						ui.DynamicOn(view.Get, func(m *domain.Metadata) {
							sub := m.Subject
							ui.Text(sub.Title).Role(ui.RoleHeading).Style(s.FontSize(40), s.FontWeight(s.Bold), s.TextColor(heroFill), s.LineHeight(1.2), s.MaxLines(2)).TooltipTruncated()
							parts := []string{weekdays[e.Weekday] + "播出"}
							if e.Doing > 0 {
								parts = append(parts, people(e.Doing)+"在看")
							}
							if sub.Episodes > 0 {
								parts = append(parts, plural(sub.Episodes, "集"))
							}
							ui.Text(strings.Join(parts, "　")).Style(s.FontSize(15), s.TextColor(soft), s.MarginTop(10))
							ui.Row().Style(s.MarginTop(16), s.Gap(8)).Children(func() {
								if d.App.DownloadsAvailable() && sub.ID > 0 {
									plainButton("下载", iconDownload, func() { d.showReleases(sub) })
								}
								if d.App.FollowsAvailable() && canFollow(sub) {
									d.followButton(sub)
								}
								plainButton("在 Bangumi 查看", nil, func() { d.visitSubject(sub.URL) }).Disabled(!ui.SafeToOpen(sub.URL))
							})
							ui.Show(failed.Get, func() {
								ui.Row().Style(s.Gap(8), s.MarginTop(12)).Children(func() {
									ui.Text("获取资料失败").Style(small)
									button("重试", dressing{dress: link}, func() { retry.Set(retry.Peek() + 1) })
								})
							})
							subjectSummary(sub.Summary, expanded)
							subjectEpisodes(m.Episodes)
						})
					})
				})
			})
		})
	})
}

func subjectEpisodes(eps []domain.SubjectEpisode) {
	if len(eps) == 0 {
		return
	}
	ui.Text("剧集").Role(ui.RoleHeading).Style(h3, s.MarginTop(28), s.MarginBottom(10))
	count := ui.NewSignal(folded)
	ui.DynamicOn(count.Get, func(n int) {
		for _, ep := range eps[:min(n, len(eps))] {
			num := cmp.Or(ep.Number, ep.Sort)
			item := domain.Episode{Kind: ep.Kind}
			if num > 0 {
				item.Number = &num
			}
			ui.Row().Style(s.Gap(14), s.Padding(0, 0, 10, 0), s.Align(s.Start)).Children(func() {
				ui.Text(episodeName(item)).Style(small, s.MinWidth(72), s.NoShrink(true))
				ui.Text(ep.Title).Style(s.FontSize(14), s.FixedLineHeight(20), s.Grow(1), s.Basis(0), s.MinWidth(0), s.MaxLines(2)).TooltipTruncated()
				ui.Text(ep.AirDate).Style(small, s.NoShrink(true))
			})
		}
		if len(eps) > n {
			ui.Row().Children(func() { plainButton("显示更多", nil, func() { count.Set(n + folded) }) })
		}
	})
}
