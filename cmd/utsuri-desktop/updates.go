package main

import (
	"log/slog"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"

	"utsuri/internal/desktop"
)

func updateOptions(log *slog.Logger) updater.Options {
	return updater.Options{
		DisableAutomaticChecks: true,
		Language:               "zh-Hans",
		Strings: map[string]updater.Strings{
			"zh-Hans": {
				UpToDate:           "已是最新版本",
				UpToDateMessage:    "%[1]s %[2]s",
				UnavailableMessage: "无法在当前位置更新 %[1]s，请从 GitHub 下载新版",
				DevelopmentBuild:   "从源码运行时无法更新",
				Error:              "更新失败",
				CheckError:         "无法检查更新，请稍后重试",
				InstallError:       "无法安装更新，请稍后重试",
				Available:          "%[1]s 有新版本",
				AvailableMessage:   "可更新到 %[1]s %[2]s，当前版本为 %[3]s",
				ReleaseNotes:       "更新内容",
				AutomaticDownloads: "自动检查时下载并安装更新",
				Skip:               "跳过此版",
				RemindLater:        "稍后提醒",
				Ready:              "更新已就绪",
				ReadyMessage:       "下次打开时将使用 %[1]s %[2]s",
				Relaunch:           "立即重启",
			},
		},
		ErrorDetail: func(err error) string {
			log.Warn("software update failed", "error", err)
			return ""
		},
	}
}

func configureUpdates(log *slog.Logger) *desktop.SoftwareUpdates {
	// The manual menu can explain why a development or read-only copy
	// cannot update. Only offer background preferences on writable installs.
	mygo.Use(updater.New(updateOptions(log)))
	if !mygo.Updater.Enabled() {
		return nil
	}
	source := "来自 GitHub，需要联网"
	if releaseChannel == "preview" {
		source = "预览版，只检查本地更新包"
	}
	return &desktop.SoftwareUpdates{
		Version: mygo.App.Version(), Source: source, Check: updater.CheckForUpdates,
		AutomaticChecks: updater.AutomaticChecks, SetAutomaticChecks: updater.SetAutomaticChecks,
		AutomaticDownloads: updater.AutomaticDownloads, SetAutomaticDownloads: updater.SetAutomaticDownloads,
		OnChange: updater.OnChange,
	}
}
