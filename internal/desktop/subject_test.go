package desktop

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/schedule"
	"utsuri/internal/settings"
)

func showCalendar(r *rig, entries ...schedule.Entry) *week {
	r.desk.set(func(p *settings.Settings) { p.Schedule = true })
	w := &week{Week: schedule.Week{FetchedAt: time.Now()}}
	w.Days[time.Monday] = entries
	r.desk.week.Set(w)
	r.press("放送日历")
	r.see(entries[0].Title)
	r.rest()
	return w
}

func TestSubjectPage(t *testing.T) {
	var calls atomic.Int32
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 4, 6))); err != nil {
		t.Fatal(err)
	}
	r := metadataRig(t, func(req *http.Request) (int, string) {
		switch req.URL.Path {
		case "/v0/subjects/7":
			if calls.Add(1) == 1 {
				return 404, ""
			}
			return 200, `{"id":7,"name":"風","name_cn":"风","summary":"` + strings.Repeat("风吹过山谷。", 100) + `","tags":[{"name":"奇幻"}],"images":{"large":"https://lain.bgm.tv/cover"}}`
		case "/v0/episodes":
			return 200, `{"data":[{"type":0,"ep":1,"name":"山谷","airdate":"2024-03-04"}]}`
		case "/cover":
			return 200, cover.String()
		}
		t.Errorf("unexpected path %s", req.URL.Path)
		return 404, ""
	})
	r.Resize(900, 720)
	showCalendar(r, schedule.Entry{ID: 7, Title: "春风", Score: 8, Votes: 53, Weekday: time.Monday, URL: "https://bgm.tv/subject/7"})
	r.press("春风")
	r.see("重试")
	r.see("春风")
	r.see("8.0 分（53 人评分）")
	r.see("在 Bangumi 查看")
	r.rest()
	r.press("重试")
	r.see("山谷")
	r.see("2024-03-04")
	r.see("奇幻")
	r.see("展开")
	r.press("展开")
	r.see("收起")
	r.desk.jobs.Wait()
	r.rest()
	files, err := os.ReadDir(filepath.Join(r.dir, "covers"))
	if err != nil || len(files) != 1 || r.HasText("重试") || r.HasText("播放第 1 集") || r.prefs.Get().Metadata {
		t.Fatal("foreign page")
	}
	for _, dark := range []bool{false, true} {
		r.SetDark(dark)
		r.Image()
	}
	r.press("返回")
	r.see("春风")
	if r.desk.at.Peek().page != pageSchedule {
		t.Fatal("back")
	}
	if missed := r.Untracked(); len(missed) > 0 {
		t.Errorf("untracked reads: %q", missed)
	}
}

func TestSubjectLeave(t *testing.T) {
	var started, canceled atomic.Bool
	r := metadataRig(t, func(req *http.Request) (int, string) {
		started.Store(true)
		<-req.Context().Done()
		canceled.Store(true)
		return 200, "{}"
	})
	showCalendar(r, schedule.Entry{ID: 8, Title: "大海", Original: "海"})
	r.press("大海")
	r.until("subject request", started.Load)
	r.see("海")
	r.rest()
	r.press("返回")
	r.until("subject canceled", canceled.Load)
	if r.desk.at.Peek().page != pageSchedule {
		t.Fatal("back")
	}
}

func TestSubjectOwned(t *testing.T) {
	r := metadataRig(t, func(req *http.Request) (int, string) { t.Error("owned subject requested"); return 404, "" }, "山谷", "海边")
	cards := r.desk.shelf.Peek().cards
	first, second := cards[0].Series, cards[1].Series
	m := domain.Metadata{SeriesID: first.ID, Subject: domain.Subject{ID: 5}, Origin: domain.OriginManual, CheckedAt: time.Now()}
	if ok, err := r.app.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(err)
	}
	w := showCalendar(r, schedule.Entry{ID: 5, Title: second.Title}, schedule.Entry{ID: 6, Title: second.Title})
	ids := r.desk.owned(t.Context(), w.Week)
	if ids[5] != first.ID || ids[6] != second.ID {
		t.Fatalf("matches %v", ids)
	}
	// The calendar on screen predates the link.
	r.desk.openEntry(w, w.Days[time.Monday][0])
	r.see("第 3 集")
	if r.desk.at.Peek().series != first.ID {
		t.Fatal("wrong series")
	}
	r.rest()
	r.press("返回")
	if r.desk.at.Peek().page != pageSchedule {
		t.Fatal("extra history entry")
	}
}
