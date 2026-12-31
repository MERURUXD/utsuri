package desktop

import (
	"testing"
	"time"
)

func TestDiaryUsesFreeTitleSpaceAtEndOfRow(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local)
	cards := []diaryCard{{series: 1}, {series: 2}, {series: 3}, {series: 3}, {series: 3}, {series: 4}}
	g := smallDiary
	width := g.label + 3*g.card + 2*g.gap
	p := diaryPlanOf([]diaryDay{{date: now, cards: cards}}, g, width, now)
	titles := p.days[0].titles
	if len(titles) != 4 {
		t.Fatal(titles)
	}
	// A long name may use space above empty columns, but never its neighbour's.
	if titles[0].x+titles[0].w > titles[1].x-g.gap || titles[1].x+titles[1].w != width-g.label || titles[3].w != width-g.label {
		t.Fatalf("title widths do not follow the occupied columns: %+v", titles)
	}
}

func TestHistoryNarrowRepeatKeepsTimeAndActions(t *testing.T) {
	h := newHistoryRig(t)
	h.Resize(900, 600)
	h.watched(0, noon(1), 23*time.Minute)
	h.watched(0, noon(0), time.Minute)
	h.open()
	play := h.at("播放 海雾与口琴 第 1 集")
	again, stamp := h.at("重看"), h.at("12:00")
	if again.W == 0 || again.X+again.W > stamp.X || stamp.X+stamp.W > play.X+play.W+1 || stamp.W < 24 {
		t.Fatalf("repeat %+v, time %+v, picture %+v", again, stamp, play)
	}
	action, ok := h.AccessNamed("删除记录")
	if !ok || action.Description != "海雾与口琴 第 1 集" {
		t.Fatalf("delete action lacks episode context: %+v", action)
	}
}
