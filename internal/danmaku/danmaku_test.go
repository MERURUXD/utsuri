package danmaku

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestParseXML(t *testing.T) {
	list, err := ParseXML(strings.NewReader(`<?xml version="1.0" encoding="UTF-8"?><i><chatserver>x</chatserver>
<d p="12.5,1,25,16777215,1,0,a,1"> later ` + "\x01\x08" + `</d>
<d p="1.25,5,25,255,1,0,a,2,10">顶 &amp; 部</d>
<d p="2,4,25,-1,1,0,a,3">bottom</d>
<d p="3,7,25,1,1,0,a,4">[0,0,"1-1",4.5,"positioned"]</d>
<d p="NaN,1,25,1,1,0,a,5">nan</d><d p="-1,1,25,1,1,0,a,6">early</d><d p="4,1">short</d><d p="5,1,25,1,1,0,a,7">  </d></i>`))
	check(t, err)
	want := []Comment{{1250 * time.Millisecond, Top, 255, "顶 & 部", 1}, {2 * time.Second, Bottom, 0xffffff, "bottom", 1}, {12500 * time.Millisecond, Scroll, 0xffffff, "later", 1}}
	if len(list) != len(want) {
		t.Fatal(list)
	}
	for i := range want {
		if list[i] != want[i] {
			t.Error(list[i], want[i])
		}
	}
	for _, bad := range []string{"", "{}", "<movie><title>x</title></movie>", "<i><d p="} {
		if _, err := ParseXML(strings.NewReader(bad)); domain.CodeOf(err) != domain.CodeUnsupported {
			t.Error(bad, err)
		}
	}
}

func TestSidecar(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"Show 01.mkv", "Show 1.xml", "Show 010.xml"} {
		check(t, os.WriteFile(filepath.Join(dir, name), nil, 0600))
	}
	video := filepath.Join(dir, "Show 01.mkv")
	got, err := Sidecar(video)
	check(t, err)
	if got != "" {
		t.Fatal("took another episode's file", got)
	}
	for _, name := range []string{"show 01.danmaku.xml", "show 01.XML"} {
		path := filepath.Join(dir, name)
		check(t, os.WriteFile(path, nil, 0600))
		if got, err = Sidecar(video); err != nil || got != path {
			t.Fatal(got, err)
		}
	}
}

func TestFilterAndShift(t *testing.T) {
	s := time.Second
	list := []Comment{{s, Scroll, 0, "哈哈", 1}, {2 * s, Top, 0, "Spoiler!", 1}, {3 * s, Scroll, 0, "哈哈", 1}, {4 * s, Bottom, 0, "end", 1}, {9 * s, Scroll, 0, "哈哈", 1}}
	got := Filter{Merge: 5 * s, Block: []string{" SPOILER ", ""}, Hide: []Mode{Bottom}}.Apply(list)
	if len(got) != 2 || got[0].Count != 2 || got[1].Count != 1 || got[1].Time != 9*s {
		t.Fatal(got)
	}
	if list[0].Count != 1 || len(Filter{}.Apply(list)) != 5 {
		t.Fatal("changed its input")
	}
	if got := Shift(list, -2*s); len(got) != 4 || got[0].Time != 0 || list[0].Time != s {
		t.Fatal(got, list)
	}
}
