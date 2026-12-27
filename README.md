# Utsuri

本地优先的动漫媒体库与播放核心：扫描你已经下载好的番剧，识别剧集，用 libmpv 播放，并记住看到哪里。

目前只有核心和命令行，**还没有图形界面**。设计上，未来的界面与命令行一样，只调用 `internal/app`。

## 现在能做什么

- 扫描文件夹，识别常见字幕组命名、`Season 2` 目录、合集、OVA、剧场版；拿不准的放进"待确认"，不乱猜。
- 文件改名、搬家后，进度和已看状态不丢；硬盘没接上时，记录保留。
- 播放、续播、自动连播、同一集多个版本切换、外挂字幕自动匹配。
- 按"真正播过的部分"判断是否看完，直接拖到片尾不算。
- 读取视频旁的弹幕文件，或在你配置后从弹弹play 获取；目前只能查看，还不能显示在画面上。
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

## 使用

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

规则见 [AGENTS.md](AGENTS.md)，文档从 [架构](docs/architecture.md) 开始：[数据模型](docs/data-model.md)、[播放器接入](docs/player-integration.md)、[UI 接入分析](docs/ui-integration.md)、[路线图](docs/roadmap.md)、[依赖](docs/dependencies.md)、[超分](docs/upscaling.md)、[弹幕](docs/danmaku.md)。

## 许可证

尚未决定。Homebrew 的 mpv 是 GPL 构建，公开分发前要先处理，见 [依赖](docs/dependencies.md)。
