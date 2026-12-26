package parser

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"

	"utsuri/internal/domain"
)

// The corpus was written independently of the parser. Expectations name only
// the fields their author was certain about.
func TestCorpus(t *testing.T) {
	data, err := os.ReadFile("testdata/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name   string
		Dirs   []string
		Note   string
		Expect map[string]json.RawMessage
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			r := Parse(c.Name, c.Dirs)
			for field, raw := range c.Expect {
				if msg := checkField(r, field, raw); msg != "" {
					t.Errorf("%s: %s (dirs %q; %s)", field, msg, c.Dirs, c.Note)
				}
			}
		})
	}
}

func checkField(r Result, field string, raw json.RawMessage) string {
	equal := func(got, want any) string {
		if err := json.Unmarshal(raw, want); err != nil {
			return err.Error()
		}
		if w := reflect.ValueOf(want).Elem().Interface(); !reflect.DeepEqual(got, w) {
			return fmt.Sprintf("got %v, want %s", got, raw)
		}
		return ""
	}
	numbers := func(got []float64) string {
		if got == nil {
			got = []float64{}
		}
		return equal(got, new([]float64))
	}
	switch field {
	case "title":
		var titles []string
		if raw[0] != '[' {
			titles = make([]string, 1)
			if err := json.Unmarshal(raw, &titles[0]); err != nil {
				return err.Error()
			}
		} else if err := json.Unmarshal(raw, &titles); err != nil {
			return err.Error()
		}
		if !slices.ContainsFunc(titles, func(s string) bool { return MatchKey(s) == MatchKey(r.Title) }) {
			return fmt.Sprintf("got %q, want one of %q", r.Title, titles)
		}
		return ""
	case "season":
		var want *int
		if err := json.Unmarshal(raw, &want); err != nil {
			return err.Error()
		}
		if !reflect.DeepEqual(r.Season, want) {
			got := "unknown"
			if r.Season != nil {
				got = fmt.Sprint(*r.Season)
			}
			return fmt.Sprintf("got %s, want %s", got, raw)
		}
		return ""
	case "kind":
		return equal(r.Kind, new(domain.EpisodeKind))
	case "episodes":
		return numbers(r.Episodes)
	case "absolute":
		return numbers(r.Absolute)
	case "year":
		return equal(r.Year, new(int))
	case "group":
		return equal(r.Release.Group, new(string))
	case "resolution":
		return equal(r.Release.Resolution, new(string))
	case "source":
		return equal(r.Release.Source, new(string))
	case "video_codec":
		return equal(r.Release.VideoCodec, new(string))
	case "bit_depth":
		return equal(r.Release.BitDepth, new(int))
	case "subtitle_langs":
		return equal(r.Release.SubtitleLangs, new([]string))
	case "version":
		return equal(r.Release.Version, new(int))
	case "confident":
		return equal(r.Confidence >= MinConfidence, new(bool))
	}
	return "unknown field in corpus"
}
