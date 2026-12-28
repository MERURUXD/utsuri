//go:build ignore

// Gen writes bilibili.tsv, the works Bilibili streams in mainland China, from
// bangumi-data (CC BY 4.0): media ID, Bangumi subject or 0, and titles.
package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
)

const source = "https://unpkg.com/bangumi-data@0.3/dist/data.json"

type item struct {
	Title     string              `json:"title"`
	Translate map[string][]string `json:"titleTranslate"`
	Sites     []struct {
		Site string `json:"site"`
		ID   string `json:"id"`
	} `json:"sites"`
}

type row struct {
	media, subject int
	titles         []string
}

func (i item) id(site string) int {
	for _, s := range i.Sites {
		if s.Site == site {
			n, _ := strconv.Atoi(s.ID)
			return n
		}
	}
	return 0
}

func main() {
	resp, err := http.Get(source)
	if err != nil {
		log.Fatal(err)
	}
	defer resp.Body.Close()
	var data struct {
		Items []item `json:"items"`
	}
	if resp.StatusCode != http.StatusOK {
		log.Fatal(resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		log.Fatal(err)
	}
	byMedia, subjects := map[int]*row{}, map[int]int{}
	for _, it := range data.Items {
		media, subject := it.id("bilibili"), it.id("bangumi")
		if media <= 0 {
			continue
		}
		if subject > 0 {
			subjects[subject]++
		}
		r := byMedia[media]
		if r == nil {
			r = &row{media: media, subject: subject}
			byMedia[media] = r
		} else {
			r.subject = 0 // several subjects share it, so none can be told apart
		}
		titles := []string{it.Title}
		for _, lang := range []string{"zh-Hans", "zh-Hant", "en"} {
			titles = append(titles, it.Translate[lang]...)
		}
		for _, t := range titles {
			t = strings.Join(strings.Fields(t), " ")
			if t != "" && !slices.Contains(r.titles, t) {
				r.titles = append(r.titles, t)
			}
		}
	}
	rows := make([]*row, 0, len(byMedia))
	for _, r := range byMedia {
		if subjects[r.subject] > 1 {
			r.subject = 0
		}
		rows = append(rows, r)
	}
	if len(rows) < 3000 {
		log.Fatalf("only %d works: has the format changed?", len(rows))
	}
	slices.SortFunc(rows, func(a, b *row) int { return cmp.Compare(a.media, b.media) })
	var out strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&out, "%d\t%d\t%s\n", r.media, r.subject, strings.Join(r.titles, "\t"))
	}
	if err := os.WriteFile("bilibili.tsv", []byte(out.String()), 0o644); err != nil {
		log.Fatal(err)
	}
}
