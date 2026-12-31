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

// The selection and the radio buttons use the same pitch, including the gap.
const (
	ratingCell  = 44
	ratingGap   = 8
	ratingPitch = ratingCell + ratingGap
	ratingDigit = 32
	ratingPlot  = 88
	ratingWidth = 10*ratingPitch - ratingGap
)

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
		h := float32(math.Round(ratingPlot * float64(n) / float64(hi)))
		heights[i] = max(3, h)
	}
	return heights, true
}

type ratingKey struct {
	subID int
	owner int
}

// Only later work for this account and subject waits. A slow initial read
// or online pull must never hold up a local edit.
func waitForRatingWrite(ctx context.Context, pending <-chan struct{}) bool {
	if pending == nil {
		return true
	}
	select {
	case <-pending:
		return true
	case <-ctx.Done():
		return false
	}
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

	// Zero means the season is confirmed unrated.
	const (
		loading    = -1
		readFailed = -2
	)
	confirmed := make(map[ratingKey]int)
	score := ui.NewSignal(loading)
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
		case next < 0:
			pillAlpha.Jump(0)
		case next > 0 && prev <= 0:
			pillX.Jump(float32(next-1) * ratingPitch)
			pillScale.Jump(0.8)
			pillScale.Set(1)
			pillAlpha.Set(1)
		case next > 0 && prev > 0:
			pillX.Set(float32(next-1) * ratingPitch)
			pillScale.Set(1)
			pillAlpha.Set(1)
		default:
			pillScale.Set(0.8)
			pillAlpha.Set(0)
		}
	})

	// A turn owns the visible score until a navigation, edit or cleanup.
	ratingTurn := 0
	ui.OnCleanup(func() { ratingTurn++ })
	loadRating := func(k ratingKey, pull bool) {
		ratingTurn++
		mine := ratingTurn
		if last, ok := confirmed[k]; !pull && ok {
			score.Set(last)
		} else {
			score.Set(loading)
		}
		if k.subID <= 0 {
			return
		}
		pending := d.calls.ratingWrites[k]
		d.run(func(ctx context.Context) func() {
			if !waitForRatingWrite(ctx, pending) {
				return nil
			}
			ctx = app.ForAccount(ctx, k.owner)
			rt, err := d.calls.rating(ctx, k.subID)
			if err != nil && ctx.Err() == nil {
				d.Logger.Warn("read rating", "subject", k.subID, "error", err)
			}
			return func() {
				if !alive() || mine != ratingTurn {
					return
				}
				if err == nil {
					confirmed[k] = rt.Score
				}
				if last, ok := confirmed[k]; ok {
					score.Set(last)
				} else {
					score.Set(readFailed)
				}
				if !pull || k.owner == 0 {
					return
				}
				d.run(func(ctx context.Context) func() {
					ctx = app.ForAccount(ctx, k.owner)
					if _, err := d.calls.pullRating(ctx, k.subID); err != nil {
						if ctx.Err() == nil {
							d.Logger.Warn("pull rating", "subject", k.subID, "error", err)
						}
						return nil
					}
					// An earlier view's pull can commit between our local read
					// and this pull, so even an unchanged result needs a reread.
					fresh, err := d.calls.rating(ctx, k.subID)
					if err != nil {
						if ctx.Err() == nil {
							d.Logger.Warn("read rating after pull", "subject", k.subID, "error", err)
						}
						return nil
					}
					return func() {
						if !alive() || mine != ratingTurn {
							return
						}
						confirmed[k] = fresh.Score
						score.Set(fresh.Score)
					}
				})
			}
		})
	}
	ui.Watch(func() ratingKey {
		k := ratingKey{owner: d.account.Get().me.ID}
		if sub := activeSubject.Get(); sub != nil {
			k.subID = sub.ID
		}
		return k
	}, func(k, _ ratingKey) {
		hovered.Set(0)
		focused.Set(0)
		loadRating(k, true)
	})

	setRating := func(subID, next int) {
		k := ratingKey{subID: subID, owner: d.account.Peek().me.ID}
		ratingTurn++
		mine := ratingTurn
		score.Set(next)

		// Take our place on the UI thread, before a later click can race
		// this goroutine. Release waiters as soon as the store has committed.
		previous := d.calls.ratingWrites[k]
		done := make(chan struct{})
		d.calls.ratingWrites[k] = done
		d.run(func(ctx context.Context) func() {
			defer close(done)
			if !waitForRatingWrite(ctx, previous) {
				return nil
			}
			err := d.calls.rate(app.ForAccount(ctx, k.owner), subID, next)
			if ctx.Err() != nil {
				return nil
			}
			// Queue the confirmation before releasing the next write: it
			// may fail and need this value before its own reread completes.
			d.c.Post(func() {
				latest := d.calls.ratingWrites[k] == done
				if latest {
					delete(d.calls.ratingWrites, k)
				}
				if err == nil {
					confirmed[k] = next
					d.syncRatings()
					return
				}
				d.Logger.Error("rate subject", "subject", subID, "code", domain.CodeOf(err))
				// Switching seasons ends the edit's turn on screen, but only
				// a newer write for this subject supersedes its failure.
				if !latest || d.account.Peek().me.ID != k.owner {
					return
				}
				if alive() && mine == ratingTurn {
					// The previous optimistic score may itself have failed.
					loadRating(k, false)
				}
				d.fail(failure(err))
			})
			return nil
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

			ui.Column().Style(s.Width(ratingWidth), s.NoShrink(true), s.Gap(12)).Children(func() {
				ui.Row().Style(s.Height(32), s.Gap(12), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					ui.Text(headingText).Role(ui.RoleHeading).Style(h2, cut, s.MinWidth(0), s.Grow(1)).TooltipTruncated()
					if !unbegun {
						// Reserve room for the longest verdict and Clear, so even
						// a truncated season title stays still during a preview.
						ui.Row().Style(s.Width(192), s.NoShrink(true), s.Align(s.Center), s.Justify(s.End), s.Gap(12)).Children(func() {
							ui.Text(func() string {
								p := preview()
								sc := score.Get()
								if sc == readFailed {
									return "无法读取评分"
								}
								if p > 0 && p != sc {
									return fmt.Sprintf("%d 分，%s", p, ratingWords[p])
								}
								if sc > 0 {
									return fmt.Sprintf("我的评分 %d，%s", sc, ratingWords[sc])
								}
								if sc == loading {
									return ""
								}
								return "还没打分"
							}).Style(
								s.FontSize(13), s.FixedLineHeight(20), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.NoWrap(true), s.NoShrink(true),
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
							ui.Show(func() bool { return score.Get() == readFailed }, func() {
								button("重试", dressing{dress: link, size: small32}, func() {
									loadRating(ratingKey{subID: st.sub.ID, owner: d.account.Peek().me.ID}, true)
								}).Style(s.MarginRight(-10))
							})
							ui.Show(func() bool { return score.Get() > 0 }, func() {
								button("清除", dressing{dress: ghost, size: small32}, func() {
									setRating(st.sub.ID, 0)
								}).Style(s.Padding(0, 8), s.MarginRight(-8), s.TextColor(muted), s.Hover(s.TextColor(ink)))
							})
						})
					}
				})

				// Keep the subject's rating together with its sample size. The
				// personal score above can change without moving these numbers.
				if sub.Score > 0 || metaText != "" {
					ui.Row().Style(s.Align(s.Baseline), s.Gap(12)).Children(func() {
						if sub.Score > 0 {
							ui.Text(fmt.Sprintf("%.1f", sub.Score)).Style(s.FontSize(28), s.FixedLineHeight(32), s.FontWeight(s.Bold), s.TextColor(ink), s.FontFeatures("tnum"))
						}
						if metaText != "" {
							ui.Text(metaText).Style(s.FontSize(13), s.FixedLineHeight(20), s.TextColor(muted), s.FontFeatures("tnum"))
						}
					})
				}

				if unbegun {
					ui.Text("开播后可以打分").Style(s.FontSize(13), s.FixedLineHeight(20), s.TextColor(muted), s.PaddingTop(4))
					return
				}

				// Bars + digits radio group.
				var pillTop float32
				if hasCounts {
					pillTop = ratingPlot + ratingGap
				}
				groupH := pillTop + ratingDigit
				ui.Row().Role(ui.RoleRadioGroup).Label("给这一季打分").FocusGroup(ui.Horizontal).
					Busy(func() bool { return score.Get() == loading }).Style(
					s.Gap(ratingGap), s.Position(s.Relative), s.Height(groupH), s.Align(s.End),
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
						w := ratingCell * sc
						h := ratingDigit * sc
						cx := x + (ratingCell-w)/2
						cy := y + (ratingDigit-h)/2
						col := p.Theme().Resolve(accent).Alpha(a)
						p.Fill(ui.Rect{X: cx, Y: cy, W: w, H: h}, col, h/2)
					})

					for i := 1; i <= 10; i++ {
						val := i
						barAnim := barAnims[i-1]
						on := func() bool { return score.Get() == val }
						highlighted := func() bool {
							return val == preview() || on()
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
							s.Width(ratingCell), s.Height(groupH), s.Gap(ratingGap), s.NoShrink(true),
						).Children(func() {
							if hasCounts {
								ui.Box().AccessHidden(true).Style(s.Width(ratingCell), s.Height(ratingPlot), s.Justify(s.End), s.Align(s.Center)).Children(func() {
									ui.Box().Style(
										s.Width(32),
										s.Height(func() s.Length { return s.Px(max(3, barAnim.Get())) }),
										s.Radius(4, 4, 0, 0),
										s.Background(func() s.Color {
											if highlighted() {
												return accent
											}
											return muted.Alpha(0.36)
										}),
										fadeColors,
									)
								})
							}
							ui.Row().Style(
								center, s.Width(ratingCell), s.Height(ratingDigit), s.Radius(ratingDigit/2),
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
					ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
						ui.Text("只存在本机").Style(small)
						button("登录并同步", dressing{dress: link, size: small32}, d.beginSignIn).Style(s.MarginLeft(-10))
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
		section := s.Of(s.MarginTop(44), s.PaddingLeft(d.edge), s.PaddingRight(edge), s.Width(s.Fill))
		if !lo.hasRatings {
			ui.Column().Style(section).Children(renderFacts)
			return
		}
		if lo.wide {
			ui.Row().Style(section, s.Gap(64), s.Align(s.Start)).Children(func() {
				renderRatings()
				ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(renderFacts)
			})
			return
		}
		ui.Column().Style(section, s.Gap(36), s.Align(s.Start)).Children(func() {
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
	ui.Column().Style(s.Gap(12), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.MinHeight(32), s.Align(s.Center)).Children(func() {
			ui.Text("资料").Role(ui.RoleHeading).Style(h2)
		})
		ui.Column().Style(s.Gap(12), s.Width(s.Fill)).Children(func() {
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
		ui.Text(name).Style(s.Width(56), s.NoShrink(true), s.FontSize(13), s.FixedLineHeight(24), s.TextColor(muted))
		ui.Text(text).Selectable().Style(body, s.FixedLineHeight(24), s.Grow(1), s.Basis(0), s.MinWidth(0), s.Pretty(true))
	})
}
