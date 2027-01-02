package desktop

import (
	"testing"

	"utsuri/internal/domain"
)

func TestSidebarNativeActions(t *testing.T) {
	r := newRig(t, "海边来信")
	r.see("最近添加")
	d := r.desk
	settings := 0
	d.OpenSettings = func() { settings++ }
	d.drop.Set(true)
	d.sidebarAction(3)
	d.sidebarAction(-1)
	d.drop.Set(false)
	d.sidebarAction(-2)
	d.sidebarAction(len(places))
	if settings != 0 || d.at.Peek().page != pageHome {
		t.Fatal("covered or invalid actions changed the page")
	}
	d.sidebarAction(-1)
	if settings != 1 {
		t.Fatal("settings did not open exactly once")
	}
	d.filter = domain.FilterWatching
	d.sidebarAction(3)
	d.query.Set("海边")
	d.sidebarAction(3)
	if d.query.Peek() != "" || d.at.Peek() != (route{page: pageLibrary, filter: domain.FilterWatching}) {
		t.Fatal("reselecting the library should clear only the search")
	}
	d.open(route{page: pageFolders})
	d.sidebarAction(3)
	if d.at.Peek().page != pageLibrary || len(d.trail) != 0 {
		t.Fatal("sidebar did not leave the nested page")
	}
}

func TestSidebarRejectsActionsDuringPlayback(t *testing.T) {
	r := newRig(t, "海边来信")
	r.see("开始播放")
	r.rest()
	r.press("开始播放")
	nextMock(r)
	d := r.desk
	d.OpenSettings = func() { t.Fatal("opened settings over the player") }
	d.sidebarAction(-1)
	r.until("player ready", func() bool { return d.under.Peek() })
	d.sidebarAction(3)
	if d.at.Peek().page != pageHome {
		t.Fatal("navigated under the player")
	}
}
