package desktop

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

var ratingWords = [11]string{
	"", "不忍直视", "很差", "差", "较差", "不过不失", "还行", "推荐", "力荐", "神作", "超神作",
}

var ratingBarIdle = s.LightDark(s.Hex("#B9C8E4"), s.Hex("#FFFFFF38"))

func subjectNotStarted(sub domain.Subject, now time.Time) bool {
	if sub.AirDate == "" {
		return false
	}
	t, err := time.Parse(time.DateOnly, sub.AirDate)
	if err != nil {
		return false
	}
	y, m, day := now.Date()
	today := time.Date(y, m, day, 0, 0, 0, 0, time.UTC)
	return t.After(today)
}

func ratingBarHeights(counts [10]int) (heights [10]float32, hasAny bool) {
	hi := 0
	for _, n := range counts {
		if n > hi {
			hi = n
		}
	}
	if hi == 0 {
		return heights, false
	}
	for i, n := range counts {
		h := float32(math.Round(100 * float64(n) / float64(hi)))
		heights[i] = max(3, h)
	}
	return heights, true
}

func (d *desk) seriesLowerSection(v *detail, tab *ui.Signal[int], alive func() bool) {
	// Keep one animated height per bar so switching seasons glides heights smoothly.
	activeSubject := ui.NewMemo(func() *domain.Subject {
		if len(v.seasons) == 0 {
			return nil
		}
		i := min(max(tab.Get(), 0), len(v.seasons)-1)
		sn := v.seasons[i]
		if sn.Number == 0 || len(sn.Subjects) == 0 || sn.Subjects[0].ID <= 0 {
			return nil
		}
		return &v.seasons[i].Subjects[0]
	})

	regularSeasons := 0
	for _, sn := range v.seasons {
		if sn.Number != 0 {
			regularSeasons++
		}
	}

	var barAnims [10]*ui.Animated
	for i := range 10 {
		idx := i
		barAnims[i] = ui.AnimateTo(func() float32 {
			sub := activeSubject.Get()
			if sub == nil {
				return 0
			}
			hs, ok := ratingBarHeights(sub.Counts)
			if !ok {
				return 0
			}
			return hs[idx]
		}, ui.Animation{Duration: enterTime, Ease: glide})
	}

	score := ui.NewSignal(0)
	hovered := ui.NewSignal(0)
	focused := ui.NewSignal(0)
	preview := func() int {
		if h := hovered.Get(); h > 0 {
			return h
		}
		return focused.Get()
	}

	// Sliding pill animation: jumps X on first appearance and scales from 0.8,
	// slides with spring when moving between scores.
	pillX := ui.NewAnimated(0, slide)
	pillScale := ui.NewAnimated(0.8, ui.Animation{Duration: menuTime, Ease: arrive})
	pillAlpha := ui.NewAnimated(0, ui.Animation{Duration: menuTime})
	ui.Watch(score.Get, func(next, prev int) {
		switch {
		case next > 0 && prev == 0:
			pillX.Jump(float32(next-1) * 50)
			pillScale.Jump(0.8)
			pillScale.Set(1)
			pillAlpha.Set(1)
		case next > 0 && prev > 0:
			pillX.Set(float32(next-1) * 50)
			pillScale.Set(1)
			pillAlpha.Set(1)
		default:
			pillScale.Set(0.8)
			pillAlpha.Set(0)
		}
	})

	// Load local rating and pull online rating when switching season or signing in.
	ratingTurn := 0
	ui.OnCleanup(func() { ratingTurn++ })
	type ratingLoadKey struct {
		subID int
		owner int
	}
	ui.Watch(func() ratingLoadKey {
		subID := 0
		if sub := activeSubject.Get(); sub != nil {
			subID = sub.ID
		}
		return ratingLoadKey{
			subID: subID,
			owner: d.account.Get().me.ID,
		}
	}, func(k ratingLoadKey, _ ratingLoadKey) {
		ratingTurn++
		mine := ratingTurn
		hovered.Set(0)
		focused.Set(0)
		if k.subID <= 0 {
			score.Set(0)
			return
		}
		d.run(func(ctx context.Context) func() {
			rt, err := d.calls.rating(ctx, k.subID)
			if err != nil && ctx.Err() == nil {
				d.Logger.Warn("read rating", "subject", k.subID, "error", err)
			}
			return func() {
				if !alive() || mine != ratingTurn {
					return
				}
				score.Set(rt.Score)
				if k.owner == 0 {
					return
				}
				d.run(func(ctx context.Context) func() {
					changed, err := d.calls.pullRating(ctx, k.subID)
					if err != nil {
						if ctx.Err() == nil {
							d.Logger.Warn("pull rating", "subject", k.subID, "error", err)
						}
						return nil
					}
					if !changed {
						return nil
					}
					fresh, err := d.calls.rating(ctx, k.subID)
					if err != nil {
						return nil
					}
					return func() {
						if !alive() || mine != ratingTurn {
							return
						}
						score.Set(fresh.Score)
					}
				})
			}
		})
	})

	setRating := func(subID, next int) {
		prev := score.Peek()
		ratingTurn++ // what is still being read is older than this
		score.Set(next)
		owner, mine := d.account.Peek().me.ID, ratingTurn
		d.run(func(ctx context.Context) func() {
			err := d.calls.rate(app.ForAccount(ctx, owner), subID, next)
			return func() {
				if !alive() {
					return
				}
				if err != nil {
					d.Logger.Error("rate subject", "subject", subID, "error", err)
					if cur := activeSubject.Peek(); mine == ratingTurn && cur != nil && cur.ID == subID {
						score.Set(prev)
					}
					d.fail(failure(err))
					return
				}
				d.syncRatings()
			}
		})
	}

	renderRatings := func() {
		ui.DynamicOn(func() struct {
			sub *domain.Subject
			sn  int
		} {
			i := 0
			if len(v.seasons) > 0 {
				i = min(max(tab.Get(), 0), len(v.seasons)-1)
			}
			sub := activeSubject.Get()
			num := 0
			if len(v.seasons) > 0 {
				num = v.seasons[i].Number
			}
			return struct {
				sub *domain.Subject
				sn  int
			}{sub: sub, sn: num}
		}, func(st struct {
			sub *domain.Subject
			sn  int
		}) {
			if st.sub == nil || st.sub.ID <= 0 || st.sn == 0 {
				return
			}
			sub := *st.sub
			headingText := "评分"
			if regularSeasons > 1 {
				for _, sn := range v.seasons {
					if sn.Number == st.sn {
						headingText = seasonTabName(sn) + "评分"
						break
					}
				}
			}
			var metaText string
			if sub.Votes > 0 && sub.Rank > 0 {
				metaText = fmt.Sprintf("%d 人，第 %d 名", sub.Votes, sub.Rank)
			} else if sub.Votes > 0 {
				metaText = fmt.Sprintf("%d 人", sub.Votes)
			}
			unbegun := subjectNotStarted(sub, time.Now())
			_, hasCounts := ratingBarHeights(sub.Counts)

			ui.Column().Style(s.Width(494), s.NoShrink(true), s.Gap(10)).Children(func() {
				// Header row: heading, votes/rank, right status + clear button.
				ui.Row().Style(s.Height(32), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					ui.Text(headingText).Role(ui.RoleHeading).Style(
						s.FontSize(18), s.FixedLineHeight(26), s.FontWeight(s.Bold), s.TextColor(ink), s.NoWrap(true),
					)
					ui.Text(metaText).Style(
						s.Grow(1), s.PaddingLeft(12), s.FontSize(12), s.FixedLineHeight(18), s.TextColor(muted), s.NoWrap(true),
					)
					if !unbegun {
						ui.Text(func() string {
							p := preview()
							sc := score.Get()
							if p > 0 && p != sc {
								return fmt.Sprintf("%d 分，%s", p, ratingWords[p])
							}
							if sc > 0 {
								return fmt.Sprintf("我的评分 %d，%s", sc, ratingWords[sc])
							}
							return "还没打分"
						}).Style(
							s.FontSize(13), s.FixedLineHeight(20), s.FontWeight(s.Semibold), s.NoWrap(true),
							s.TextColor(func() s.Color {
								p := preview()
								sc := score.Get()
								if p > 0 && p != sc {
									return ink
								}
								if sc > 0 {
									return accent
								}
								return muted
							}),
						)
						ui.Show(func() bool { return score.Get() > 0 }, func() {
							ui.ButtonBase().OnClick(func() { setRating(st.sub.ID, 0) }).Style(
								s.Height(28), s.Padding(0, 8), s.MarginLeft(8), s.MarginRight(-8), s.Radius(9),
								s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(muted),
								fadeColors, s.Hover(s.Background(wash), s.TextColor(ink)), s.Pressed(s.Background(washDown)),
							).Children(func() {
								ui.Text("清除")
							})
						})
					}
				})

				if unbegun {
					ui.Text("开播后可以打分").Style(s.FontSize(13), s.FixedLineHeight(20), s.TextColor(muted), s.PaddingTop(4))
					return
				}

				// Bars + digits radio group.
				groupH := float32(32)
				pillTop := float32(0)
				if hasCounts {
					groupH = 140
					pillTop = 108
				}
				ui.Row().Role(ui.RoleRadioGroup).Label("给这一季打分").FocusGroup(ui.Horizontal).Style(
					s.Gap(6), s.Position(s.Relative), s.Height(groupH), s.Align(s.End),
				).Children(func() {
					// Sliding accent pill behind digits 1..10.
					live(ui.Box().PassThrough(true).AccessHidden(true).Style(cover), func() {
						pillX.Get()
						pillScale.Get()
						pillAlpha.Get()
						d.shades.Get()
					}, func(p *ui.Painter, r ui.Rect) {
						a := pillAlpha.Peek()
						if a <= 0.005 {
							return
						}
						sc := pillScale.Peek()
						x := r.X + pillX.Peek()
						y := r.Y + pillTop
						w := float32(44) * sc
						h := float32(32) * sc
						cx := x + (44-w)/2
						cy := y + (32-h)/2
						col := p.Theme().Resolve(accent).Alpha(a)
						p.Fill(ui.Rect{X: cx, Y: cy, W: w, H: h}, col, 9*sc)
					})

					for i := 1; i <= 10; i++ {
						val := i
						barAnim := barAnims[i-1]
						on := func() bool { return score.Get() == val }
						highlighted := func() bool {
							p := preview()
							sc := score.Get()
							return val == p || (p == 0 && val == sc) || val == sc
						}
						hoverDigit := func() bool {
							return !on() && (hovered.Get() == val || focused.Get() == val)
						}
						btn := ui.ButtonBase().Role(ui.RoleRadio).Checked(on).
							Label(fmt.Sprintf("打 %d 分，%s", val, ratingWords[val])).
							OnClick(func() { setRating(st.sub.ID, val) }).
							OnHover(func(in bool) {
								if in {
									hovered.Set(val)
								} else if hovered.Peek() == val {
									hovered.Set(0)
								}
							}).
							OnFocus(func(in bool) {
								if in {
									focused.Set(val)
								} else if focused.Peek() == val {
									focused.Set(0)
								}
							})
						btn.Style(
							s.Direction(s.Vertical), s.Justify(s.End), s.Align(s.Center),
							s.Width(44), s.Height(groupH), s.Gap(6), s.NoShrink(true),
						).Children(func() {
							if hasCounts {
								ui.Box().AccessHidden(true).Style(s.Width(44), s.Height(100), s.Justify(s.End), s.Align(s.Center)).Children(func() {
									ui.Box().Style(
										s.Width(44),
										s.Height(func() s.Length { return s.Px(max(3, barAnim.Get())) }),
										s.Radius(6, 6, 2, 2),
										s.Background(func() s.Color {
											if highlighted() {
												return accent
											}
											return ratingBarIdle
										}),
										fadeColors,
									)
								})
							}
							ui.Row().Style(
								center, s.Width(44), s.Height(32), s.Radius(9),
								s.Background(func() s.Color {
									if hoverDigit() {
										return raised
									}
									return s.Transparent
								}),
								fadeColors,
							).Children(func() {
								ui.Text(strconv.Itoa(val)).Style(
									s.FontSize(14), s.FontWeight(s.Semibold), s.FontFeatures("tnum"),
									s.TextColor(func() s.Color {
										if on() {
											return onAccent
										}
										return ink
									}),
									fadeColors,
								)
							})
						})
					}
				})

				// Local-only note when AccountAvailable, not signed in, and rated.
				ui.Show(func() bool {
					return d.App.AccountAvailable() && d.account.Get().me.ID == 0 && score.Get() > 0
				}, func() {
					ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
						ui.Text("只存在本机").Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(muted))
						button("登录并同步", dressing{dress: link}, d.beginSignIn).Style(s.FontSize(12), s.Height(22), s.Padding(0, 6), s.MarginLeft(-6))
					})
				})
			})
		})
	}

	renderFacts := func() {
		ui.DynamicOn(activeSubject.Get, func(snSub *domain.Subject) {
			var sub domain.Subject
			if snSub != nil {
				sub = *snSub
			}
			d.detailFacts(v, sub)
		})
	}

	ui.DynamicOn(func() struct {
		wide       bool
		hasRatings bool
	} {
		sub := activeSubject.Get()
		return struct {
			wide       bool
			hasRatings bool
		}{wide: d.room() >= 900, hasRatings: sub != nil && sub.ID > 0}
	}, func(lo struct {
		wide       bool
		hasRatings bool
	}) {
		if !lo.hasRatings {
			ui.Column().Style(s.MarginTop(32), s.PaddingLeft(d.edge), s.PaddingRight(edge), s.Width(s.Fill)).Children(renderFacts)
			return
		}
		if lo.wide {
			ui.Row().Style(s.MarginTop(32), s.PaddingLeft(d.edge), s.PaddingRight(edge), s.Gap(64), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
				renderRatings()
				ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(renderFacts)
			})
			return
		}
		ui.Column().Style(s.MarginTop(32), s.PaddingLeft(d.edge), s.PaddingRight(edge), s.Gap(28), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
			renderRatings()
			renderFacts()
		})
	})
}

func (d *desk) detailFacts(v *detail, snSub domain.Subject) {
	sub := snSub
	if sub.ID == 0 {
		sub = v.meta.Subject
	}
	files, playable := 0, 0
	for _, e := range v.eps {
		files += len(e.Assets)
		if !e.Episode.Kind.Extra() && local(e) != nil {
			playable++
		}
	}
	names := v.card.Series.Aliases
	if len(names) == 0 {
		names = sub.Aliases
	}
	aliases := strings.Join(names[:min(len(names), 4)], "、")
	airDate := cmp.Or(sub.AirDate, v.meta.Subject.AirDate, v.card.Series.AirDate)
	tags := strings.Join(sub.Tags[:min(len(sub.Tags), 4)], "、")
	var localText string
	if v.eps != nil {
		localText = fmt.Sprintf("%d 集，%d 个文件", playable, files)
	}
	if aliases == "" && airDate == "" && tags == "" && localText == "" {
		return
	}
	ui.Column().Style(s.Gap(10), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.MinHeight(32), s.Align(s.Center)).Children(func() {
			ui.Text("资料").Role(ui.RoleHeading).Style(s.FontSize(18), s.FixedLineHeight(26), s.FontWeight(s.Bold), s.TextColor(ink))
		})
		ui.Column().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
			detailFact("别名", aliases)
			detailFact("首播", airDate)
			detailFact("标签", tags)
			detailFact("本地", localText)
		})
	})
}

func detailFact(name, text string) {
	if text == "" {
		return
	}
	ui.Row().Style(s.Align(s.Start), s.Width(s.Fill)).Children(func() {
		ui.Text(name).Style(s.Width(52), s.NoShrink(true), s.FontSize(12.5), s.FixedLineHeight(22), s.TextColor(muted))
		ui.Text(text).Selectable().Style(s.FontSize(14), s.FixedLineHeight(22), s.FontWeight(s.Medium), s.TextColor(ink), s.Grow(1), s.MinWidth(0))
	})
}
