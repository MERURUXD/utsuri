package watch

import (
	"cmp"
	"slices"
	"time"

	"utsuri/internal/domain"
)

type Policy struct {
	MinCoverage     float64
	EndRemaining    time.Duration
	EndFraction     float64
	CheckpointEvery time.Duration
	ResumeMin       time.Duration
	ResumeRewind    time.Duration
	DeltaTolerance  float64 // fractional allowance for delivery jitter
}

func DefaultPolicy() Policy {
	// Ten percent scales down for shorts; the three-minute cap keeps a
	// feature film's last ten or fifteen minutes out of the credits zone.
	return Policy{
		MinCoverage: .8, EndRemaining: 3 * time.Minute, EndFraction: .1,
		CheckpointEvery: 5 * time.Second, ResumeMin: 10 * time.Second, DeltaTolerance: .25,
	}
}

func (p Policy) Validate() error {
	switch {
	case !(p.MinCoverage > 0 && p.MinCoverage <= 1):
		return domain.E(domain.CodeInvalidArgument, "watch: invalid minimum coverage", nil)
	case !(p.EndFraction >= 0 && p.EndFraction <= 1) || p.EndRemaining < 0:
		return domain.E(domain.CodeInvalidArgument, "watch: invalid end zone", nil)
	case !(p.DeltaTolerance >= 0 && p.DeltaTolerance <= 1):
		return domain.E(domain.CodeInvalidArgument, "watch: invalid delta tolerance", nil)
	case p.CheckpointEvery <= 0 || p.ResumeMin < 0 || p.ResumeRewind < 0:
		return domain.E(domain.CodeInvalidArgument, "watch: invalid checkpoint or resume interval", nil)
	}
	return nil
}

func (p Policy) inEnd(pos, d time.Duration) bool {
	return d > 0 && d-pos <= p.EndRemaining && float64(d-pos) <= p.EndFraction*float64(d)
}

// Finished reports whether a play of a file of the given length stopped at its
// end. It says nothing about how much was watched: that is what counts for an
// episode, and only the tracker decides it.
func (p Policy) Finished(h domain.WatchHistory, length time.Duration) bool {
	return h.Reason == domain.EndEOF || p.inEnd(h.EndPos, length)
}

func ResumePosition(progress *domain.PlaybackProgress, p Policy) time.Duration {
	if progress == nil || progress.Completed || progress.Position < p.ResumeMin || p.inEnd(progress.Position, progress.Duration) {
		return 0
	}
	return max(0, progress.Position-p.ResumeRewind)
}

// Coverage is a union of half-open media intervals. Operations never mutate
// their operands. At the limit forget the shortest spans rather than credit gaps.
type Coverage []domain.Span

const maxSpans = 256

func (c Coverage) Add(start, end time.Duration) Coverage {
	return c.Merge(Coverage{{Start: start, End: end}})
}

func (c Coverage) Merge(other Coverage) Coverage {
	spans := slices.Concat(c, other)
	byStart := func(a, b domain.Span) int { return cmp.Compare(a.Start, b.Start) }
	slices.SortFunc(spans, byStart)
	out := spans[:0]
	for _, s := range spans {
		s.Start = max(0, s.Start)
		if s.End <= s.Start {
			continue
		}
		if n := len(out); n > 0 && out[n-1].End >= s.Start {
			out[n-1].End = max(out[n-1].End, s.End)
		} else {
			out = append(out, s)
		}
	}
	if len(out) > maxSpans {
		slices.SortStableFunc(out, func(a, b domain.Span) int { return cmp.Compare(b.End-b.Start, a.End-a.Start) })
		out = out[:maxSpans]
		slices.SortFunc(out, byStart)
	}
	return out
}

func (c Coverage) Total() time.Duration {
	var total time.Duration
	for _, s := range c.Merge(nil) {
		total += s.End - s.Start
	}
	return total
}
