# Utsuri

本地优先的动漫媒体库与播放核心：扫描你已经下载好的番剧，识别剧集，用 libmpv 播放，并记住看到哪里。

有 macOS 桌面端和命令行，两者都只调用 `internal/app`。

## 现在能做什么

- 扫描文件夹，识别常见字幕组命名、`Season 2` 目录、合集、OVA、剧场版；拿不准的放进"待确认"，不乱猜。
- 文件改名、搬家后，进度和已看状态不丢；硬盘没接上时，记录保留。
- 播放、续播、自动连播、同一集多个版本切换、外挂字幕自动匹配。同一季可以沿用选过的音轨和字幕，单个文件的设置优先。
- 按"真正播过的部分"判断是否看完，直接拖到片尾不算。
- 从 Bangumi 获取封面、简介、评分和分集标题，也可以在放送日历里浏览，或在探索页按季度、标签找还没下载的番剧。匹配不准的不乱配，可以自己选。
- 在追番页管理想看、在看、看过、搁置和抛弃。登录后，Bangumi 上还没有本地文件的番剧也会出现在这里。本机的「喜欢」单独保留。
- 在番剧页按字幕组挑选资源并下载，下完自动进媒体库。资源来自蜜柑计划，找不到时用 Anime Garden；也可以添加磁力链接。
- 为正在播出的番剧开启追更，按选定的字幕组、清晰度和字幕自动下载新集，默认跳过已看集，也可以补齐缺集或只接收提醒。搁置或抛弃后暂停自动下载，恢复在看时沿用原设置。只在应用打开时检查。
- 播放时显示视频旁的弹幕文件，也可以在线匹配或搜索弹幕：B 站大陆版有的番剧直接可用，弹弹play 需要密钥。
- 用 Anime4K 超分，电脑跟不上时自动降档。
- 识别错了可以改名、合并番剧，或更正某个文件的集数，重新扫描后不会丢。
- 从不写入、移动或删除你已有的媒体文件；只有通过 Utsuri 下载的视频，才能在下载页选择删除。不读写你的 mpv 或 IINA 配置。

## 联网

未登录时默认关闭联网功能。查找和下载资源由你发起，没下完的会在下次打开应用时继续。各功能只发送下面这些内容：

| 功能 | 服务 | 发送 |
|---|---|---|
| 放送日历 | Bangumi | 不发送你的数据 |
| 探索 | Bangumi | 选择的季度、标签、排序，以及你输入的搜索词 |
| 番剧资料 | Bangumi | 番名 |
| 收藏同步 | Bangumi | 账号标识、番剧与分集编号、收藏状态、私密设置、个人评分和分集已看标记 |
| 在线弹幕 | B 站 | 所看番剧和分集的 B 站编号，不发送文件信息和搜索词 |
| 在线弹幕（需要密钥） | 弹弹play | 文件名、大小、时长、前 16 MiB 的哈希，以及你输入的搜索词 |
| 查找下载资源 | 蜜柑计划、Anime Garden | 番名、Bangumi 条目编号，以及你输入的搜索词 |
| 追更 | Bangumi、蜜柑计划、Anime Garden | 追更番剧的条目编号与番名（仅在应用打开时检查） |
| BT 下载 | 其他下载者、Tracker 和 DHT 网络 | 你的 IP 地址和正在下载的资源；下载时也会上传 |

登录 Bangumi 后默认开启双向同步，可以在设置中关闭。登录前的本机记录须经你确认才会补传。退出账号会隐藏该账号的在线收藏，待上传的修改留给原账号。本地文件、播放位置、观看次数和播放历史不会上传。

看完一集会将未收藏或想看的作品标为在看。可以关闭自动收藏。新建收藏默认私密，已有收藏沿用原来的公开范围。更新进度可能在 Bangumi 生成动态。只有在正片总数明确、全部已播出并已看完时，才会自动标为看过。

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

构建 macOS 播放栏需要 Xcode 26 或更新版本。MyGo 打包时会一起编译 AppKit 控件和系统玻璃。

```bash
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.17 build -skip-dmg -skip-notarize
```

在 `cmd/utsuri-desktop` 里运行，应用生成在 `dist/darwin-arm64/Utsuri.app`。它使用 Homebrew 安装的 libmpv 和 ffprobe。

在仓库根目录开发时，首次运行或修改 Swift 代码后先执行第一行。`-data` 指定独立资料目录，不影响平时用的媒体库。

```bash
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.17 native build -target host ./cmd/utsuri-desktop
go run ./cmd/utsuri-desktop -data /tmp/utsuri-dev
```

macOS 26 及以上使用系统液态玻璃，早期版本使用系统磨砂材质。未编译原生库时，直接 `go run` 仍可使用 MyGo 播放栏。

没有合适的视频时，可以生成一套测试媒体（需要 ffmpeg），它会显示启动命令：

```bash
go run ./cmd/utsuri-testlib /tmp/utsuri-test
```

B 站番剧的对应表随程序打包，新番上线后用 `go generate ./internal/danmaku` 更新。

运行日志在资料目录的 `logs/utsuri.log`，崩溃信息在 `logs/crash.log`。提交前运行全部检查：

```bash
scripts/check.sh
```

弹弹play 弹幕和 Bangumi 登录需要开发者密钥，没有密钥的构建不提供这两项，其余功能不受影响。密钥不在仓库里，自己构建时可以用环境变量提供：`UTSURI_DANDANPLAY_ID`、`UTSURI_DANDANPLAY_SECRET`、`UTSURI_BANGUMI_ID`、`UTSURI_BANGUMI_SECRET`。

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

贡献规则见 [AGENTS.md](AGENTS.md)，界面规范见 [design/foundations.md](design/foundations.md)。

## 许可证

代码以 [Apache License 2.0](LICENSE) 发布，取自其他项目的部分见 [NOTICE](NOTICE)。仓库不含 libmpv；Homebrew 的 mpv 是 GPL 构建，把它打包进应用时要遵守 GPL。
