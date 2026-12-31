package playback

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/domain"
)

func TestChapterControls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		m := NewMock()
		m.Sections = []Chapter{{}, {Title: "OP", Start: 15 * time.Second}}
		p := New(m, Options{})
		defer p.Close()
		code(t, p.JumpChapter(ctx, 0), domain.CodeInvalidState)
		check(t, p.Load(ctx, items(), 0))
		synctest.Wait()
		first := p.For(1)
		ch, err := first.Chapters(ctx)
		check(t, err)
		if !slices.Equal(ch, m.Sections) {
			t.Fatal(ch)
		}
		ch[1].Start = 0
		for _, i := range []int{-1, 2} {
			code(t, p.JumpChapter(ctx, i), domain.CodeInvalidArgument)
		}
		check(t, p.Pause(ctx))
		synctest.Wait()
		updates, off := p.Subscribe()
		defer off()
		check(t, p.JumpChapter(ctx, 1))
		synctest.Wait()
		if u := <-updates; u.Kind != UpdateSeekStarted {
			t.Fatal(u)
		}
		if u := <-updates; u.Kind != UpdateSeeked || u.Snapshot.Position != 15*time.Second || u.Snapshot.State != StatePaused {
			t.Fatal(u)
		}
		check(t, p.Next(ctx))
		synctest.Wait()
		code(t, first.JumpChapter(ctx, 0), domain.CodeInvalidState)
		if !slices.Equal(m.State().Seeks, []time.Duration{15 * time.Second}) {
			t.Fatal(m.State())
		}
	})
}
