package desktop

import (
	"context"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
	"utsuri/internal/settings"
)

type accountView struct {
	me            domain.Account
	waiting, busy bool
	finishing     bool   // the browser came back, still waiting
	problem       string // why the last sign-in failed
}

func (d *desk) loadAccount(notify bool) {
	if !d.App.AccountAvailable() {
		return
	}
	v := d.account.Peek()
	if v.busy || v.waiting || d.ctx.Err() != nil {
		return
	}
	v.busy = true
	d.account.Set(v)
	d.run(func(ctx context.Context) func() {
		me, _, err := d.App.Account(ctx)
		return func() {
			if err != nil {
				d.Logger.Warn("read account", "code", domain.CodeOf(err))
				if notify {
					d.fail("无法读取账号，请重试")
				}
				d.account.Set(accountView{me: v.me})
				return
			}
			d.account.Set(accountView{me: me})
			d.completeAccount(me)
		}
	})
}

func (d *desk) syncRatings() {
	if d.ctx.Err() != nil {
		return
	}
	d.run(func(ctx context.Context) func() {
		if err := d.calls.syncRatings(ctx); err != nil && ctx.Err() == nil {
			d.Logger.Warn("sync ratings", "error", err)
		}
		return nil
	})
}

func (d *desk) accountGroup() {
	ui.Current().Post(func() { d.loadAccount(true) })
	group("Bangumi", func() {
		ui.DynamicOn(d.account.Get, func(v accountView) {
			label, note, action, do := "账号", "登录后发送番名并同步收藏和进度", "登录", d.beginSignIn
			if v.problem != "" {
				note = v.problem
			}
			if v.finishing {
				label, note, action, do = "正在登录", "", "取消", d.cancelSignIn
			} else if v.waiting {
				label, note, action, do = "等待浏览器授权", "", "取消", d.cancelSignIn
			} else if v.me.ID != 0 {
				label, note, action, do = v.me.Nickname, "", "退出登录", d.signOut
				if label == "" {
					label = v.me.Name
				}
				if label == "" {
					label = "已登录"
				}
			}
			ui.Row().Style(s.MinHeight(64), s.Padding(8, rowInset), s.Gap(16)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
					ui.Text(label).Style(strong, cut).TooltipTruncated()
					if note != "" {
						n := ui.Text(note).Style(small)
						if v.problem != "" {
							n.Role(ui.RoleAlert).Style(s.TextColor(danger))
						}
					}
				})
				button(action, dressing{dress: secondary, size: small32}, do).
					Description(note).Busy(v.busy).Disabled(func() bool { return d.syncBusy.Get() || v.busy })
			})
		})
	})
}

func (d *desk) beginSignIn() {
	raw, err := d.App.BeginSignIn()
	if err != nil || d.OpenBrowser == nil || d.OpenBrowser(raw) != nil {
		d.App.CancelSignIn()
		d.fail("无法打开浏览器，请重试")
		return
	}
	d.account.Set(accountView{waiting: true})
	d.expireLogin = d.c.After(10*time.Minute, func() {
		if d.App.CancelSignIn() {
			d.account.Set(accountView{})
			d.fail("登录已过期，请重试")
		}
	})
}

func (d *desk) cancelSignIn() {
	if d.App.CancelSignIn() {
		d.expireLogin()
		d.account.Set(accountView{})
	}
}

// OpenURL runs on the main thread. Only this desk can have started a login.
func (d *Desk) OpenURL(raw string) {
	if d.c == nil || d.ctx.Err() != nil || !d.account.Peek().waiting {
		return
	}
	d.account.Set(accountView{waiting: true, finishing: true})
	d.run(func(ctx context.Context) func() {
		me, err := d.App.FinishSignIn(ctx, raw)
		return func() {
			if d.ctx.Err() != nil {
				return
			}
			if err == nil && me.ID == 0 {
				// Not the link this login waits for, or canceled meanwhile.
				if d.account.Peek().finishing {
					d.account.Set(accountView{waiting: true})
				}
				return
			}
			d.expireLogin()
			if err != nil {
				d.Logger.Warn("sign in", "error", err)
				d.account.Set(accountView{problem: signInProblem(err)})
				d.fail("登录失败，请重试")
				return
			}
			d.account.Set(accountView{me: me})
			d.completeAccount(me)
			d.set(func(v *settings.Settings) { v.Metadata, v.MetadataAsked = true, true })
			d.OpenSettings() // where the login began
		}
	})
}

// completeAccount gets the nickname, which Bangumi can take long to give.
func (d *desk) completeAccount(me domain.Account) {
	if me.ID == 0 || me.Name != "" {
		return
	}
	d.run(func(ctx context.Context) func() {
		full, err := d.App.CompleteAccount(ctx)
		if err != nil {
			d.Logger.Warn("read account name", "error", err)
			return nil
		}
		return func() {
			if v := d.account.Peek(); v.me == me && !v.busy {
				d.account.Set(accountView{me: full})
			}
		}
	})
}

func signInProblem(err error) string {
	switch domain.CodeOf(err) {
	case domain.CodeInvalidState:
		return "授权已失效，请重新登录"
	case domain.CodeInvalidArgument:
		return "Bangumi 不接受此应用的密钥或回调地址"
	case domain.CodeInternal:
		return "无法保存登录信息，请检查钥匙串"
	}
	return "无法连接 Bangumi，请重试"
}

func (d *desk) signOut() {
	v := d.account.Peek()
	d.account.Set(accountView{me: v.me, busy: true})
	d.run(func(ctx context.Context) func() {
		err := d.App.SignOut(ctx)
		return func() {
			if err != nil {
				d.account.Set(v)
				d.fail("退出登录失败，请重试")
				return
			}
			d.account.Set(accountView{})
		}
	})
}
