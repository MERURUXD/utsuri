package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"utsuri/internal/domain"
)

var weekdays = [7]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

func number(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func episodeName(e domain.Episode) string {
	var n string
	if e.Number != nil {
		n = number(*e.Number)
	} else if e.Absolute != nil {
		n = number(*e.Absolute)
	}
	named := func(name string) string {
		if n == "" || n == "1" {
			return name
		}
		return name + " " + n
	}
	switch e.Kind {
	case domain.EpisodeMovie:
		return named("剧场版")
	case domain.EpisodeSpecial:
		return named("特别篇")
	case domain.EpisodeOVA:
		return named("OVA")
	case domain.EpisodeOAD:
		return named("OAD")
	case domain.EpisodeOpening:
		return named("无字幕片头")
	case domain.EpisodeEnding:
		return named("无字幕片尾")
	case domain.EpisodeOther:
		return named("其他")
	}
	if n == "" {
		return "未编号"
	}
	return "第 " + n + " 集"
}

func seasonName(v *domain.Season) string {
	switch {
	case v == nil:
		return "剧集"
	case v.Title != "":
		return v.Title
	case v.Number == nil:
		return "剧集"
	case *v.Number == 0:
		return "特别篇"
	case *v.Number <= 10:
		return "第" + [...]string{"一", "二", "三", "四", "五", "六", "七", "八", "九", "十"}[*v.Number-1] + "季"
	}
	return fmt.Sprintf("第 %d 季", *v.Number)
}

func clock(d time.Duration) string {
	n := int(max(0, d) / time.Second)
	if n >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", n/3600, n/60%60, n%60)
	}
	return fmt.Sprintf("%d:%02d", n/60, n%60)
}

func minutes(d time.Duration) string {
	if d < time.Minute {
		return "不到 1 分钟"
	}
	return fmt.Sprintf("%d 分钟", int(d.Round(time.Minute)/time.Minute))
}

// spaced follows a word directly. Only a number is set off from it.
func spaced(d time.Duration) string {
	if v := minutes(d); v[0] >= '0' && v[0] <= '9' {
		return " " + v
	} else {
		return v
	}
}

func spent(d time.Duration) string {
	return "看了" + spaced(d)
}

func days(now, t time.Time) int {
	y, m, d := now.Date()
	today := time.Date(y, m, d, 12, 0, 0, 0, time.UTC)
	y, m, d = t.In(now.Location()).Date()
	return int(today.Sub(time.Date(y, m, d, 12, 0, 0, 0, time.UTC)).Hours() / 24)
}

func dayName(now, t time.Time) string {
	t = t.In(now.Location())
	switch n := days(now, t); {
	case n <= 0:
		return "今天"
	case n == 1:
		return "昨天"
	case n == 2:
		return "前天"
	case n < 7:
		return weekdays[t.Weekday()]
	}
	if t.Year() == now.Year() {
		return fmt.Sprintf("%d 月 %d 日", t.Month(), t.Day())
	}
	return fmt.Sprintf("%d 年 %d 月 %d 日", t.Year(), t.Month(), t.Day())
}

// lastSeen reads as people say it: what happened after 18:00 was "last night".
func lastSeen(now, t time.Time) string {
	if days(now, t) == 1 && t.In(now.Location()).Hour() >= 18 {
		return "昨晚"
	}
	return dayName(now, t)
}

func home(path string) string {
	if dir, err := os.UserHomeDir(); err == nil {
		if rel, err := filepath.Rel(dir, path); err == nil && filepath.IsLocal(rel) {
			return "~/" + filepath.ToSlash(rel)
		}
	}
	return path
}

func release(r domain.Release, info domain.MediaInfo) string {
	var parts []string
	switch {
	case r.Resolution != "":
		parts = append(parts, r.Resolution)
	case info.Height > 0:
		parts = append(parts, fmt.Sprintf("%dp", info.Height))
	}
	if r.Source != "" {
		parts = append(parts, r.Source)
	}
	codec := r.VideoCodec
	if codec == "" {
		codec = info.VideoCodec
	}
	if codec != "" {
		parts = append(parts, strings.ToUpper(codec))
	}
	return strings.Join(parts, " · ")
}

func language(tag string) string {
	low := strings.ToLower(tag)
	switch {
	case low == "" || low == "und":
		return ""
	case low == "zh-hant" || low == "cht" || low == "zh-tw" || low == "zh-hk":
		return "繁体"
	case strings.HasPrefix(low, "zh") || low == "chi" || low == "chs":
		return "简体"
	case strings.HasPrefix(low, "ja") || low == "jpn":
		return "日语"
	case strings.HasPrefix(low, "en"):
		return "英语"
	case strings.HasPrefix(low, "ko"):
		return "韩语"
	}
	return tag
}

func languages(tags []string) string {
	var out []string
	for _, t := range tags {
		if v := language(t); v != "" {
			out = append(out, v)
		}
	}
	return strings.Join(out, "、")
}

func failure(err error) string {
	switch domain.CodeOf(err) {
	case domain.CodeNotFound:
		return "找不到内容"
	case domain.CodeUnavailable:
		return "找不到文件，请检查硬盘是否连接"
	case domain.CodeOpenFailed:
		return "文件可能已损坏或未下载完"
	case domain.CodeBackendUnavailable:
		return "缺少播放组件 libmpv"
	case domain.CodeTimeout:
		return "请求超时"
	case domain.CodeConflict:
		return "有多部同名番剧，请填写完整番名"
	case domain.CodeInvalidArgument:
		return "内容有误，请检查"
	}
	return "出错了，请重试"
}

func followProblem(code domain.Code, offline bool) string {
	if offline {
		return "硬盘未连接"
	}
	switch code {
	case "":
		return ""
	case domain.CodeOpenFailed:
		return "硬盘未连接"
	case domain.CodeTimeout:
		return "检查超时"
	case domain.CodeNotFound:
		return "未找到条目"
	case domain.CodeConflict:
		return "已有同名文件"
	default:
		return "检查失败"
	}
}

func followAirDate(date string) string {
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d 月 %d 日", t.Month(), t.Day())
}

func followEpisodeText(title string, ep float64, suffix string) string {
	if ep > 0 {
		return fmt.Sprintf("《%s》第 %s 集%s", title, number(ep), suffix)
	}
	return fmt.Sprintf("《%s》%s", title, suffix)
}
