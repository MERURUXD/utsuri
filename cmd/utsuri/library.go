package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/width"
	"utsuri/internal/domain"
	"utsuri/internal/library"
)

func catalog() map[string][2]string {
	return map[string][2]string{
		"Video":               {"Video", "视频"},
		"Audio":               {"Audio", "音频"},
		"Version":             {"Version", "版本"},
		"eof":                 {"Finished", "已播完"},
		"stopped":             {"Stopped", "已停止"},
		"error":               {"Error", "错误"},
		"interrupted":         {"Interrupted", "中断"},
		"":                    {"Playing", "播放中"},
		"usage":               {usageEN, usageZH},
		"not_found":           {"Not found", "未找到"},
		"invalid_argument":    {"Invalid argument", "参数无效"},
		"invalid_state":       {"Invalid state", "状态无效"},
		"conflict":            {"Conflict", "冲突"},
		"unavailable":         {"Unavailable", "不可用"},
		"unsupported":         {"Unsupported", "不支持"},
		"canceled":            {"Canceled", "已取消"},
		"timeout":             {"Timed out", "超时"},
		"open_failed":         {"Could not open media", "无法打开媒体"},
		"backend_unavailable": {"Backend unavailable", "后端不可用"},
		"closed":              {"Closed", "已关闭"},
		"internal":            {"Internal error", "内部错误"},
		"title":               {"Title", "标题"},
		"episodes":            {"Episodes", "集数"},
		"duration":            {"Duration", "时长"},
		"played":              {"Watched", "已看"},
		"next":                {"Next", "下一集"},
		"asset":               {"Asset", "文件编号"},
		"path":                {"Path", "路径"},
		"name":                {"Name", "名称"},
		"position":            {"Position", "进度"},
		"online":              {"Online", "在线"},
		"offline":             {"Offline", "离线"},
		"time":                {"Time", "时间"},
		"status":              {"Status", "状态"},
		"season":              {"Season", "季"},
		"favorite":            {"Favorite", "收藏"},
		"upscaleLowered":      {"Dropping frames, upscaling lowered to", "掉帧过多，超分已降为"},
		"danmaku":             {"Comments", "弹幕"},
		"source":              {"Source", "来源"},
		"noDanmaku":           {"No danmaku found", "没有找到弹幕"},
		"pickDanmaku":         {"Not certain. Choose one with: utsuri danmaku link <file> <id>", "无法确定，请选择一个：utsuri danmaku link <文件> <编号>"},
		"noDandanplay":        {"Online danmaku is off: use --bilibili, or set UTSURI_DANDANPLAY_ID and UTSURI_DANDANPLAY_SECRET", "在线弹幕未启用：请使用 --bilibili，或设置 UTSURI_DANDANPLAY_ID 和 UTSURI_DANDANPLAY_SECRET"},
		"noProbe":             {"ffprobe unavailable, skipping metadata", "未找到 ffprobe，跳过媒体探测"},
		"scan":                {"Processed %d/%d files, %d problems", "已处理 %d/%d 个文件，%d 个问题"},
		"opening":             {"Opening", "正在打开"},
		"playing":             {"Playing", "播放中"},
		"paused":              {"Paused", "已暂停"},
		"ended":               {"Ended", "播放结束"},
		"idle":                {"Stopped", "已停止"},
		"failed":              {"Failed", "失败"},
		"skipped":             {"Skipped", "已跳过"},
		"ok":                  {"Passed", "通过"},
		"test":                {"Playback test", "播放自检"},
		"softwareClip":        {"software for the test clip (normal; real files decide per codec)", "自检片段使用软件解码（正常，实际播放按编码决定）"},
		"hardware":            {"Hardware decoding", "硬件解码"},
		"database":            {"Database", "数据库"},
		"schema":              {"Schema", "架构版本"},
		"integrity":           {"Integrity", "完整性"},
	}
}

func (c *cli) msg(key string) string {
	v, ok := c.messages[key]
	if !ok {
		return key
	}
	if c.lang == "zh-Hans" {
		return v[1]
	}
	return v[0]
}

func (c *cli) failure(err error) {
	fmt.Fprintf(c.err, "%s: %v\n", c.msg(string(domain.CodeOf(err))), err)
}

func cells(s string) int {
	n := 0
	for _, r := range s {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		n++
		switch width.LookupRune(r).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			n++
		}
	}
	return n
}

func (c *cli) output(value any, rows [][]string) error {
	if c.json {
		return json.NewEncoder(c.out).Encode(value)
	}
	widths := map[int]int{}
	for _, row := range rows {
		for i, s := range row {
			widths[i] = max(widths[i], cells(s))
		}
	}
	for _, row := range rows {
		var b strings.Builder
		for i, s := range row {
			b.WriteString(s)
			if i+1 < len(row) {
				b.WriteString(strings.Repeat(" ", widths[i]-cells(s)+2))
			}
		}
		if _, err := fmt.Fprintln(c.out, b.String()); err != nil {
			return err
		}
	}
	return nil
}

func number(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return -1
	}
	return n
}

func invalid() error { return domain.E(domain.CodeInvalidArgument, "arguments", nil) }

func (c *cli) library(ctx context.Context) error {
	a := c.app
	var id int64
	if len(c.args) > 0 {
		id = number(c.args[0])
	}
	switch c.cmd {
	case "scan":
		root, err := a.AddRoot(ctx, c.args[0])
		if err != nil {
			return err
		}
		tty := c.tty
		r, err := a.Scan(ctx, root.ID, func(p library.Progress) {
			if tty {
				fmt.Fprintf(c.err, "\r\033[K%d/%d %s", p.Processed, p.Discovered, p.Path)
			}
		})
		if tty {
			fmt.Fprintln(c.err)
		}
		if err != nil {
			return err
		}
		for _, p := range r.Problems[:min(4, len(r.Problems))] {
			fmt.Fprintf(c.err, "%s: ", p.Path)
			c.failure(p.Err)
		}
		summary := fmt.Sprintf(c.msg("scan"), r.Processed, r.Discovered, len(r.Problems))
		if r.Offline {
			summary += " (" + c.msg("offline") + ")"
		}
		return c.output(r, [][]string{{summary}})
	case "roots list":
		v, err := a.Roots(ctx)
		if err != nil {
			return err
		}
		rows := [][]string{{"ID", c.msg("status"), c.msg("path")}}
		for _, x := range v {
			status := "offline"
			if x.Online {
				status = "online"
			}
			rows = append(rows, []string{fmt.Sprint(x.ID), c.msg(status), x.Path})
		}
		return c.output(v, rows)
	case "library list", "library search":
		if c.filter == "all" {
			c.filter = ""
		}
		if c.sort == "title" {
			c.sort = ""
		}
		if !slices.Contains([]string{"", "unwatched", "watching", "watched", "favorite"}, c.filter) || !slices.Contains([]string{"", "recent_watch", "recent_added", "year"}, c.sort) {
			return invalid()
		}
		q := domain.SeriesQuery{Filter: domain.SeriesFilter(c.filter), Sort: domain.SeriesSort(c.sort)}
		if c.cmd == "library search" {
			q.Text = c.args[0]
		}
		v, err := a.Series(ctx, q)
		if err != nil {
			return err
		}
		rows := [][]string{{"ID", c.msg("title"), c.msg("played"), c.msg("next"), c.msg("favorite")}}
		for _, x := range v {
			next := "-"
			if x.Next != nil {
				next = fmt.Sprint(x.Next.ID)
			}
			fav := ""
			if x.Series.Favorite {
				fav = "★"
			}
			rows = append(rows, []string{fmt.Sprint(x.Series.ID), x.Series.Title, fmt.Sprintf("%d/%d", x.Watched, x.Episodes), next, fav})
		}
		return c.output(v, rows)
	case "library pending":
		v, err := a.Pending(ctx)
		if err != nil {
			return err
		}
		rows := [][]string{{c.msg("asset"), c.msg("name"), c.msg("path")}}
		for _, x := range v {
			rows = append(rows, []string{fmt.Sprint(x.Asset.ID), x.Asset.OriginalName, x.Path})
		}
		return c.output(v, rows)
	case "continue":
		v, err := a.Continue(ctx, 0)
		if err != nil {
			return err
		}
		rows := [][]string{{"ID", c.msg("position"), c.msg("name")}}
		for _, x := range v {
			ep := "-"
			if x.Episode != nil {
				ep = fmt.Sprint(x.Episode.ID)
			}
			rows = append(rows, []string{ep, x.Resume.String(), x.Asset.Asset.OriginalName})
		}
		return c.output(v, rows)
	case "history":
		if c.clear {
			return a.ClearHistory(ctx)
		}
		v, err := a.History(ctx, 0, 0)
		if err != nil {
			return err
		}
		rows := [][]string{{"ID", c.msg("time"), c.msg("position"), c.msg("status"), c.msg("name")}}
		for _, x := range v {
			h := x.History
			rows = append(rows, []string{fmt.Sprint(h.ID), h.StartedAt.Local().Format("2006-01-02 15:04"), h.EndPos.String(), c.msg(string(h.Reason)), x.Name})
		}
		return c.output(v, rows)
	}
	if id <= 0 {
		return invalid()
	}
	sid := domain.SeriesID(id)
	switch c.cmd {
	case "library show":
		card, err := a.SeriesByID(ctx, sid)
		if err != nil {
			return err
		}
		eps, err := a.Episodes(ctx, sid)
		if err != nil {
			return err
		}
		rows := [][]string{{card.Series.Title}, {"ID", c.msg("season"), c.msg("episodes"), c.msg("played"), c.msg("asset"), c.msg("path")}}
		for _, x := range eps {
			num, season := "-", "-"
			if x.Episode.Number != nil {
				num = fmt.Sprint(*x.Episode.Number)
			}
			if x.Season != nil && x.Season.Number != nil {
				season = fmt.Sprint(*x.Season.Number)
			}
			row := []string{fmt.Sprint(x.Episode.ID), season, string(x.Episode.Kind) + " " + num, fmt.Sprint(x.Watch.Watched)}
			if len(x.Assets) == 0 {
				rows = append(rows, row)
			}
			for _, v := range x.Assets {
				rows = append(rows, append(slices.Clone(row), fmt.Sprint(v.Asset.ID), v.Path))
			}
		}
		return c.output(struct {
			Card     domain.SeriesCard
			Episodes []domain.EpisodeView
		}{card, eps}, rows)
	case "roots remove":
		return a.RemoveRoot(ctx, domain.RootID(id))
	case "watched", "unwatched":
		return a.SetWatched(ctx, domain.EpisodeID(id), c.cmd == "watched")
	case "library rename":
		return a.RenameSeries(ctx, sid, c.args[1])
	case "library merge":
		from := number(c.args[1])
		if from <= 0 || from == id {
			return invalid()
		}
		return a.MergeSeries(ctx, sid, domain.SeriesID(from))
	case "library favorite":
		v, err := a.SeriesByID(ctx, sid)
		if err != nil {
			return err
		}
		fav := !v.Series.Favorite
		if len(c.args) == 2 {
			switch c.args[1] {
			case "on", "true":
				fav = true
			case "off", "false":
				fav = false
			default:
				return invalid()
			}
		}
		return a.SetFavorite(ctx, sid, fav)
	case "library assign":
		return c.assign(ctx, domain.AssetID(id))
	}
	return invalid()
}

func (c *cli) assign(ctx context.Context, id domain.AssetID) error {
	n, err := strconv.ParseFloat(c.episode, 64)
	if err != nil || !(n >= 0) || math.IsInf(n, 0) || c.season < -1 || strings.TrimSpace(c.series) == "" || !slices.Contains([]string{"regular", "special", "ova", "oad", "movie", "ncop", "nced", "other"}, c.kind) {
		return invalid()
	}
	var season *int
	if c.season >= 0 {
		season = &c.season
	}
	sid, err := strconv.ParseInt(c.series, 10, 64)
	if err == nil && sid <= 0 {
		return invalid()
	}
	e := domain.Episode{Number: &n, Kind: domain.EpisodeKind(c.kind)}
	if err == nil {
		e.SeriesID = domain.SeriesID(sid)
		return c.app.Assign(ctx, id, e, season)
	}
	return c.app.AssignByTitle(ctx, id, c.series, e, season)
}
