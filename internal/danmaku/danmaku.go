// Package danmaku reads, filters and fetches timed comments. Drawing them is
// up to the user interface.
package danmaku

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"utsuri/internal/domain"
)

// Mode is how a comment moves.
type Mode string

const (
	Scroll Mode = "scroll"
	Top    Mode = "top"
	Bottom Mode = "bottom"
)

// Comment is one line shown at Time.
type Comment struct {
	Time  time.Duration
	Mode  Mode
	Color uint32 // 0xRRGGBB
	Text  string
	Count int // identical comments merged into this one, at least 1
}

const maxBytes = 64 << 20

// parse builds a comment from its leading "time,mode" fields. Positioned and
// scripted comments (modes 7 to 9) make no sense as plain lines.
func parse(at, mode, color, text string) (Comment, bool) {
	c := Comment{Text: strings.TrimSpace(text), Count: 1, Color: 0xffffff}
	seconds, err := strconv.ParseFloat(strings.TrimSpace(at), 64)
	if err != nil || !(seconds >= 0) || seconds > math.MaxInt32 || c.Text == "" {
		return c, false
	}
	c.Time = time.Duration(seconds * float64(time.Second))
	switch strings.TrimSpace(mode) {
	case "1", "2", "3", "6":
		c.Mode = Scroll
	case "4":
		c.Mode = Bottom
	case "5":
		c.Mode = Top
	default:
		return c, false
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(color), 10, 64); err == nil {
		c.Color = uint32(n & 0xffffff)
	}
	return c, true
}

func order(list []Comment) []Comment {
	slices.SortStableFunc(list, func(a, b Comment) int { return cmp.Compare(a.Time, b.Time) })
	return list
}

// ParseXML reads the Bilibili format, which most download tools write. The
// result is sorted by time. Unusable comments are skipped.
func ParseXML(r io.Reader) ([]Comment, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, domain.E(domain.CodeUnavailable, "danmaku: read", err)
	}
	if len(data) > maxBytes {
		return nil, domain.E(domain.CodeUnsupported, "danmaku: file too large", nil)
	}
	// Viewers typed control characters that XML forbids, and one of them would
	// otherwise cost the whole file.
	data = bytes.Map(func(r rune) rune {
		if r < ' ' && r != '\t' && r != '\n' && r != '\r' || r == 0xfffe || r == 0xffff {
			return -1
		}
		return r
	}, data)
	var doc struct {
		XMLName xml.Name `xml:"i"`
		Lines   []struct {
			P    string `xml:"p,attr"`
			Text string `xml:",chardata"`
		} `xml:"d"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, domain.E(domain.CodeUnsupported, "danmaku: not a danmaku file", err)
	}
	var list []Comment
	for _, d := range doc.Lines {
		if f := strings.Split(d.P, ","); len(f) >= 4 {
			if c, ok := parse(f[0], f[1], f[3], d.Text); ok {
				list = append(list, c)
			}
		}
	}
	return order(list), nil
}

// Sidecar returns the danmaku file stored next to a video under the same name,
// or "" when there is none.
func Sidecar(video string) (string, error) {
	fold := func(s string) string { return norm.NFC.String(cases.Fold().String(s)) }
	dir, name := filepath.Split(video)
	entries, err := os.ReadDir(filepath.Clean(dir))
	if err != nil {
		return "", domain.E(domain.CodeUnavailable, "danmaku: read directory", err)
	}
	base := fold(strings.TrimSuffix(name, filepath.Ext(name)))
	for _, want := range []string{base + ".xml", base + ".danmaku.xml"} {
		for _, e := range entries {
			if e.Type().IsRegular() && fold(e.Name()) == want {
				return filepath.Join(dir, e.Name()), nil
			}
		}
	}
	return "", nil
}

// Load reads a danmaku file.
func Load(path string) ([]Comment, error) {
	f, err := os.Open(path)
	if err != nil {
		code := domain.CodeUnavailable
		if errors.Is(err, os.ErrNotExist) {
			code = domain.CodeNotFound
		}
		return nil, domain.E(code, "danmaku: open", err)
	}
	defer f.Close()
	return ParseXML(f)
}

// Shift delays comments, or advances them when by is negative. Those pushed
// before the start are dropped.
func Shift(list []Comment, by time.Duration) []Comment {
	out := make([]Comment, 0, len(list))
	for _, c := range list {
		if c.Time += by; c.Time >= 0 {
			out = append(out, c)
		}
	}
	return out
}

// Filter reduces noise. The zero value keeps everything.
type Filter struct {
	Hide  []Mode
	Block []string      // text to hide, in any letter case
	Merge time.Duration // identical comments within this span become one
}

// Apply expects comments sorted by time and does not modify them.
func (f Filter) Apply(list []Comment) []Comment {
	fold := cases.Fold()
	var block []string
	for _, s := range f.Block {
		if s = fold.String(strings.TrimSpace(s)); s != "" {
			block = append(block, s)
		}
	}
	out := make([]Comment, 0, len(list))
	first := map[string]int{}
	for _, c := range list {
		if slices.Contains(f.Hide, c.Mode) {
			continue
		}
		key := fold.String(c.Text)
		if slices.ContainsFunc(block, func(s string) bool { return strings.Contains(key, s) }) {
			continue
		}
		if f.Merge > 0 {
			if i, ok := first[key]; ok && c.Time-out[i].Time <= f.Merge {
				out[i].Count += c.Count
				continue
			}
			first[key] = len(out)
		}
		out = append(out, c)
	}
	return out
}
