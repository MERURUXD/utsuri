# Utsuri

本地优先的动漫媒体库与播放核心：扫描你已经下载好的番剧，识别剧集，用 libmpv 播放，并记住看到哪里。

有 macOS 桌面端和命令行，两者都只调用 `internal/app`。

## 现在能做什么

- 扫描文件夹，识别常见字幕组命名、`Season 2` 目录、合集、OVA、剧场版；拿不准的放进"待确认"，不乱猜。
- 文件改名、搬家后，进度和已看状态不丢；硬盘没接上时，记录保留。
- 播放、续播、自动连播、同一集多个版本切换、外挂字幕自动匹配。
- 按"真正播过的部分"判断是否看完，直接拖到片尾不算。
- 从不写入、移动或删除你的媒体文件，也不读写你的 mpv 或 IINA 配置。

## 准备

需要 macOS（Apple 芯片）与 Go 1.27。其他平台目前只确认能编译。

```bash
brew install mpv ffmpeg
```

```bash
CGO_ENABLED=0 go build -o bin/utsuri ./cmd/utsuri
```

```bash
./bin/utsuri doctor
```

## 桌面端

```bash
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.17 build -skip-dmg -skip-notarize
```

在 `cmd/utsuri-desktop` 里运行，应用生成在 `dist/darwin-arm64/Utsuri.app`。它使用 Homebrew 安装的 libmpv 和 ffprobe。

开发时可以直接运行，`-data` 换一个资料目录，不影响平时用的媒体库：

```bash
go run ./cmd/utsuri-desktop -data /tmp/utsuri-dev
```

## 命令行

```bash
./bin/utsuri scan ~/Movies/Anime
```

```bash
./bin/utsuri library list
```

```bash
./bin/utsuri play --series 1
```

```bash
./bin/utsuri continue
```

`./bin/utsuri --help` 列出全部命令。播放窗口使用 mpv 的默认快捷键：空格暂停，方向键快进快退，`f` 全屏，`q` 退出。

数据库默认在 `~/Library/Application Support/utsuri/library.db`，可用 `--db` 或环境变量 `UTSURI_DB` 换到别处。

## 开发

```bash
go test -race ./...
```

```bash
go test -tags mpv ./...
```

第二条使用真实 libmpv，画面和声音都是空输出，不会弹窗或出声。

规则见 [AGENTS.md](AGENTS.md)，文档从 [架构](docs/architecture.md) 开始：[数据模型](docs/data-model.md)、[播放器接入](docs/player-integration.md)、[UI 接入分析](docs/ui-integration.md)、[系统组件能力清单](docs/ui-capabilities.md)、[界面设计说明](docs/design-brief.md)、[界面与动画规范](docs/design-system.md)、[路线图](docs/roadmap.md)、[依赖](docs/dependencies.md)。

## 许可证

尚未决定。Homebrew 的 mpv 是 GPL 构建，公开分发前要先处理，见 [依赖](docs/dependencies.md)。
