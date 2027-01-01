package desktop

import (
	"context"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

// Dandanplay offers a separate, immutable set of danmaku services. The
// host supplies either a configured client or an opt-in keychain reader.
// ReadKeychain must return on cancellation even if a system prompt stays
// open. Neither the interface nor its preferences handle credentials.
type Dandanplay struct {
	Supplied     *app.App
	ReadKeychain func(context.Context) (*app.App, error)
}

type danmakuKeychain struct {
	core    *app.App
	busy    bool
	problem domain.Code
}

// A saved online flag alone never selects a client capable of sending file
// information, even if credentials appeared since the last launch.
func (d *desk) danmakuCore() *app.App {
	v := d.prefs.Get()
	if !v.DanmakuOnline {
		return nil
	}
	if v.Dandanplay == settings.DandanplaySupplied && d.Dandanplay.Supplied != nil {
		return d.Dandanplay.Supplied
	}
	if v.Dandanplay == settings.DandanplayKeychain && d.Dandanplay.ReadKeychain != nil {
		// On a new launch wait for the preferred source before trying Bilibili.
		if k := d.keychain.Get(); k.problem == "" {
			return k.core
		}
	}
	if list := d.App.DanmakuServices(); slices.Contains(list, domain.Bilibili) && !slices.Contains(list, domain.Dandanplay) {
		return d.App
	}
	return nil
}

func (d *desk) clearDanmakuKeychain() {
	if d.stopKeychain != nil {
		d.stopKeychain()
		d.stopKeychain = nil
	}
	d.keychain.Set(danmakuKeychain{})
}

// Reopen a saved grant when a visible source control or playback needs it.
// A failure is sticky until the user explicitly tries again.
func (d *desk) resumeDanmakuKeychain() {
	if d.prefs.Peek().Dandanplay == settings.DandanplayKeychain && d.keychain.Peek() == (danmakuKeychain{}) {
		d.readDanmakuKeychain()
	}
}

func (d *desk) readDanmakuKeychain() {
	read := d.Dandanplay.ReadKeychain
	if read == nil || d.Dandanplay.Supplied != nil || !d.prefs.Peek().DanmakuOnline ||
		d.keychain.Peek().busy || d.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(d.ctx)
	d.stopKeychain = cancel
	d.keychain.Set(danmakuKeychain{busy: true})
	if d.keychainSlot == nil {
		d.keychainSlot = make(chan struct{}, 1)
	}
	slot := d.keychainSlot
	d.run(func(context.Context) func() {
		// Do not issue concurrent reads on a fast cancel and retry.
		select {
		case slot <- struct{}{}:
		case <-ctx.Done():
			return nil
		}
		defer func() { <-slot }()
		if ctx.Err() != nil {
			return nil
		}
		core, err := read(ctx)
		return func() {
			// A system prompt can finish after a cancellation and a new read.
			if ctx.Err() != nil {
				return
			}
			cancel()
			d.stopKeychain = nil
			if err != nil || core == nil {
				if d.prefs.Peek().Dandanplay == settings.DandanplayKeychain {
					d.set(func(v *settings.Settings) { v.Dandanplay = "" })
				}
				code := domain.CodeOf(err)
				if code == "" {
					code = domain.CodeUnavailable
				}
				d.keychain.Set(danmakuKeychain{problem: code})
				return
			}
			// Persist only a successful authorization. A failed write must
			// not silently opt the current playback in.
			d.set(func(v *settings.Settings) { v.Dandanplay = settings.DandanplayKeychain })
			if d.prefs.Peek().Dandanplay != settings.DandanplayKeychain {
				d.clearDanmakuKeychain()
				return
			}
			d.keychain.Set(danmakuKeychain{core: core})
		}
	})
}

func (d *desk) changeDandanplay() {
	if !d.prefs.Peek().DanmakuOnline {
		return
	}
	if k := d.keychain.Peek(); k.busy || k.core != nil || d.Dandanplay.Supplied != nil && d.prefs.Peek().Dandanplay == settings.DandanplaySupplied {
		d.set(func(v *settings.Settings) { v.Dandanplay = "" })
		d.clearDanmakuKeychain()
	} else if d.Dandanplay.Supplied != nil {
		d.set(func(v *settings.Settings) { v.Dandanplay = settings.DandanplaySupplied })
	} else {
		d.readDanmakuKeychain()
	}
}

func (d *desk) dandanplayStatus() (status, action string) {
	if d.Dandanplay.Supplied != nil {
		if d.prefs.Get().Dandanplay == settings.DandanplaySupplied {
			return "首选", "停用"
		}
		return "已配置", "启用"
	}
	if d.Dandanplay.ReadKeychain == nil {
		return "未配置", ""
	}
	k := d.keychain.Get()
	if k.busy {
		return "正在读取", "取消"
	}
	if k.core != nil {
		return "首选 · 钥匙串", "停用"
	}
	switch k.problem {
	case "":
		return "未授权", "使用钥匙串…"
	case domain.CodeNotFound:
		return "未找到凭证", "重试"
	case domain.CodeCanceled:
		return "未获授权", "重试"
	case domain.CodeInvalidArgument:
		return "凭证格式有误", "重试"
	case domain.CodeUnsupported:
		return "此版本不支持钥匙串", ""
	default:
		return "读取失败", "重试"
	}
}

// A mounted player or settings page resumes a previous grant on demand.
// Never subscribe to read failures here: only an explicit retry may prompt.
func (d *desk) watchDanmakuGrant() {
	ui.Watch(func() bool {
		v := d.prefs.Get()
		return v.DanmakuOnline && v.Dandanplay == settings.DandanplayKeychain
	}, func(active, _ bool) {
		if active {
			d.resumeDanmakuKeychain()
		}
	})
}

func (d *desk) danmakuSettings(*ui.Context) {
	d.watchDanmakuGrant()
	if d.App.DanmakuAvailable() || d.Dandanplay.Supplied != nil || d.Dandanplay.ReadKeychain != nil {
		online := func() bool { return d.prefs.Get().DanmakuOnline }
		var note string
		if d.Dandanplay.Supplied != nil || d.Dandanplay.ReadKeychain != nil {
			note = "优先发送 Bangumi 条目 ID，未匹配时发送文件名、大小、时长和前 16 MiB 的哈希值。搜索会发送番名和可用的集数。"
			if d.Dandanplay.ReadKeychain != nil {
				note = "启用后自动读取登录钥匙串中的凭证。" + note
			}
		}
		group("来源",
			d.flag("在线匹配弹幕", "", func(v *settings.Settings) *bool { return &v.DanmakuOnline }),
			line("弹弹play", note, func() {
				ui.Row().Style(s.Gap(contentStep), s.Align(s.Center)).Children(func() {
					ui.Text(func() string { status, _ := d.dandanplayStatus(); return status }).Style(s.TextColor(muted), s.NoWrap(true))
					if d.Dandanplay.Supplied != nil || d.Dandanplay.ReadKeychain != nil {
						label := func() string { _, action := d.dandanplayStatus(); return action }
						ui.Show(func() bool { return label() != "" }, func() {
							button(label, dressing{dress: secondary, size: small32}, d.changeDandanplay).Description(note)
						})
					}
				})
			}, online),
			line("B 站", "请求所看番剧的分集和弹幕，不发送文件信息", func() {
				ui.Text(func() string {
					if !slices.Contains(d.App.DanmakuServices(), domain.Bilibili) {
						return "不可用"
					}
					if !online() {
						return "已关闭"
					}
					if d.danmakuCore() != d.App {
						return "备选"
					}
					return "已启用"
				}).Style(s.TextColor(muted))
			}, online))
		ui.Show(d.unsavedConsent.Get, func() {
			ui.Row().Style(s.Gap(contentStep), s.Align(s.Center), s.Padding(0, groupInset)).Children(func() {
				ui.Text("已停用，但未能保存，重启后会恢复原设置").Role(ui.RoleAlert).Style(small, s.TextColor(danger), s.Grow(1))
				button("重试", dressing{dress: secondary, size: small32}, func() { d.set(func(*settings.Settings) {}) })
			})
		})
	}
	rows := []func(){d.showDanmaku(), d.whenDanmaku(line("显示区域", "", d.danmakuAreaControl))}
	rows = append(rows, d.danmakuSliders(170)...)
	rows = append(rows, d.whenDanmaku(d.flag("显示固定弹幕", "", func(v *settings.Settings) *bool { return &v.DanmakuFixed })))
	group("显示", rows...)
	group("过滤",
		d.whenDanmaku(d.flag("合并重复弹幕", "", func(v *settings.Settings) *bool { return &v.DanmakuMerge })),
		d.whenDanmaku(line("屏蔽关键词", "用逗号分隔，不区分大小写", d.danmakuKeywords)))
}

func (d *desk) danmakuKeywords() {
	text := ui.NewSignal(d.prefs.Peek().DanmakuKeywords)
	save := func() {
		if text.Peek() != d.prefs.Peek().DanmakuKeywords {
			d.set(func(v *settings.Settings) { v.DanmakuKeywords = text.Peek() })
			text.Set(d.prefs.Peek().DanmakuKeywords)
		}
	}
	input := ui.TextInput(text).Placeholder("输入关键词").OnSubmit(save)
	look(input.Element).Label("屏蔽关键词").Description("用逗号分隔，不区分大小写").
		Style(s.Width(260), s.Focused(s.BorderColor(accent))).
		OnFocus(func(focused bool) {
			if !focused {
				save()
			}
		})
}
