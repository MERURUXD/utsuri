package subtitle

import (
	"os"
	"path/filepath"
	"testing"

	"utsuri/internal/domain"
)

func files(t *testing.T, names ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range names {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestDiscover(t *testing.T) {
	root := files(t, "Café - 1.mkv", "Café - 10.mkv", "cafe\u0301 - 1.ASS", "Café - 10.srt", "Café - 1x.ass", "SUBS/Café - 1[chs_jp].ssa", "SubTitles/Café - 1-zh-tw.forced.srt", "sub/Café - 1 (eng).vtt", "字幕/Café - 1_日.ass", "other/Café - 1.srt", "subs/sub/Café - 1.ass", "SUBS/Café - 10.ja.ass", "Café - 1.txt")
	for _, tc := range []struct {
		name string
		want map[string]string
	}{
		{"Café - 1.mkv", map[string]string{"ass": "", "ssa": "zh-Hans", "srt": "zh-Hant", "vtt": "en", "日.ass": "ja"}},
		{"Café - 10.mkv", map[string]string{"srt": "", "ass": "ja"}},
	} {
		tracks, err := Discover(filepath.Join(root, tc.name))
		if err != nil || len(tracks) != len(tc.want) {
			t.Fatalf("%v: %+v %v", tc.name, tracks, err)
		}
		for _, tr := range tracks {
			key := tr.Format
			if filepath.Base(filepath.Dir(tr.Path)) == "字幕" {
				key = "日.ass"
			}
			if want, ok := tc.want[key]; !ok || want != tr.Language || tr.AssetID != 0 || tr.Format == "ssa" && tr.Title != "zh-Hans+ja" {
				t.Errorf("bad track %+v", tr)
			}
			delete(tc.want, key)
			if _, err := os.Stat(tr.Path); err != nil {
				t.Error(err)
			}
		}
	}
}

func TestFallback(t *testing.T) {
	for _, tc := range []struct {
		extra string
		want  int
	}{{"", 1}, {"other.mp4", 0}, {"another.srt", 0}} {
		names := []string{"a.mkv", "subs/english.en.ass"}
		if tc.extra != "" {
			names = append(names, tc.extra)
		}
		tracks, err := Discover(filepath.Join(files(t, names...), "a.mkv"))
		if err != nil || len(tracks) != tc.want {
			t.Errorf("%q: %v %v", tc.extra, tracks, err)
		}
	}
	if _, err := Discover(filepath.Join(t.TempDir(), "missing", "a.mkv")); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal(err)
	}
}

func TestTags(t *testing.T) {
	for lang, values := range map[string][]string{
		"zh-Hans": {"sc", "chs", "gb", "zh-cn", "zh-hans", "简"},
		"zh-Hant": {"tc", "cht", "big5", "zh-tw", "繁"},
		"ja":      {"jp", "ja", "jpn", "日"}, "en": {"en", "eng"}, "": {"default", "forced", "english"},
	} {
		for _, v := range values {
			if got, title := tags("." + v + ".default.forced"); got != lang || title != "" {
				t.Errorf("%s: %s %s", v, got, title)
			}
		}
	}
	for _, v := range []string{"jpsc", "chs_jp", "简日"} {
		if got, title := tags(v); got != "zh-Hans" || title != "zh-Hans+ja" {
			t.Errorf("%s: %s %s", v, got, title)
		}
	}
}

func TestChoose(t *testing.T) {
	tracks := []domain.SubtitleTrack{{Language: "zh-Hant", Format: "ass"}, {Language: "zh-Hans", Format: "srt"}, {Language: "en", Format: "vtt"}, {Language: "en-US", Format: "srt"}, {Language: "en", Format: "ass"}}
	for _, tc := range []struct {
		n     int
		want  []string
		index int
	}{
		{0, nil, -1}, {5, []string{"zh"}, 0}, {5, []string{"zh-CN"}, 1}, {5, []string{"zh-hans"}, 1}, {5, []string{"en"}, 4}, {4, []string{"en"}, 3}, {1, []string{"zh-Hans"}, 0}, {5, nil, 0},
	} {
		if got := Choose(tracks[:tc.n], tc.want); got != tc.index {
			t.Errorf("%v got %d want %d", tc, got, tc.index)
		}
	}
	if got := Choose([]domain.SubtitleTrack{tracks[0], tracks[2]}, []string{"zh-Hans", "en"}); got != 1 {
		t.Fatal(got)
	}
}

func TestSoleSubtitleEpisodeConflict(t *testing.T) {
	for _, pair := range [][2]string{{"Show - 1.mkv", "Show - 10.ass"}, {"Show - 10.mkv", "Subs/Show - 1.en.ass"}} {
		tracks, err := Discover(filepath.Join(files(t, pair[0], pair[1]), pair[0]))
		if err != nil || len(tracks) != 0 {
			t.Errorf("%v: %v %v", pair, tracks, err)
		}
	}
}

func TestMixedTags(t *testing.T) {
	for in, want := range map[string][2]string{
		".tc.jp": {"zh-Hant", "zh-Hant+ja"}, ".cht&jp": {"zh-Hant", "zh-Hant+ja"}, ".jp.sc": {"zh-Hans", "zh-Hans+ja"},
		".chs.中文": {"zh-Hans", ""}, ".zh_hans": {"zh-Hans", ""}, ".zh_tw": {"zh-Hant", ""}, ".zh": {"zh", ""},
	} {
		if lang, title := tags(in); lang != want[0] || title != want[1] {
			t.Errorf("%s: %q %q", in, lang, title)
		}
	}
	if !differentEpisode("第1", "第10") || !differentEpisode("第10", "第1") || differentEpisode("第1", "第1") {
		t.Error("episode numbers after a multibyte character")
	}
}
