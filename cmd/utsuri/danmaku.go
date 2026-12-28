package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
)

func (c *cli) danmaku(ctx context.Context) error {
	online := c.bilibili || c.dandanID != "" && c.dandanSecret != ""
	service := domain.Dandanplay
	if c.bilibili {
		service = domain.Bilibili
	}
	switch c.cmd {
	case "danmaku link":
		id := number(c.args[1])
		if id <= 0 {
			return invalid()
		}
		return c.app.LinkDanmaku(ctx, c.args[0], danmaku.Episode{Service: service, ID: id, Shift: c.shift})
	case "danmaku unlink":
		return c.app.UnlinkDanmaku(ctx, c.args[0])
	case "danmaku search":
		if !online {
			fmt.Fprintln(c.err, c.msg("noDandanplay"))
		}
		v, err := c.app.SearchDanmaku(ctx, c.args[0], c.episode)
		if err != nil {
			return err
		}
		return c.output(v, c.choices(v))
	}
	v, err := c.app.Danmaku(ctx, c.args[0], app.DanmakuOptions{
		Refresh: c.refresh,
		Filter:  danmaku.Filter{Merge: c.merge, Block: strings.FieldsFunc(c.block, func(r rune) bool { return r == ',' || r == '，' })},
	})
	if err != nil {
		return err
	}
	var rows [][]string
	switch {
	case v.Source == app.DanmakuNone && len(v.Candidates) > 0:
		fmt.Fprintln(c.err, c.msg("pickDanmaku"))
		rows = c.choices(v.Candidates)
	case v.Source == app.DanmakuNone:
		fmt.Fprintln(c.err, c.msg("noDanmaku"))
		if !online {
			fmt.Fprintln(c.err, c.msg("noDandanplay"))
		}
	default:
		source := v.Path
		if v.Source == app.DanmakuOnline {
			source = fmt.Sprintf("%s %d %s", v.Link.Service, v.Link.EpisodeID, v.Link.Title)
		}
		rows = [][]string{{c.msg("source"), source}, {c.msg("danmaku"), fmt.Sprintf("%d / %d", len(v.Comments), v.Total)}}
		for _, x := range v.Comments[:min(10, len(v.Comments))] {
			text := x.Text
			if x.Count > 1 {
				text += fmt.Sprintf(" ×%d", x.Count)
			}
			rows = append(rows, []string{x.Time.Round(time.Second).String(), text})
		}
	}
	return c.output(v, rows)
}

func (c *cli) choices(list []danmaku.Episode) [][]string {
	rows := [][]string{{"ID", c.msg("title"), c.msg("episodes"), c.msg("source")}}
	for _, e := range list {
		rows = append(rows, []string{fmt.Sprint(e.ID), e.Anime, e.Title, string(e.Service)})
	}
	return rows
}
