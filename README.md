# Utsuri

本地优先的动漫媒体库与播放核心：扫描你已经下载好的番剧，识别剧集，用 libmpv 播放，并记住看到哪里。

有 macOS 桌面端和命令行，两者都只调用 `internal/app`。

## 安装与更新

需要 Apple 芯片的 Mac 和 macOS 14 或更新版本。打开 DMG，把应用拖入可写的「应用程序」文件夹，再从那里打开。应用自带 libmpv、ffprobe 和所需的动态库，播放和扫描都不需要 Homebrew。

- [下载 Utsuri Dev](https://github.com/MERURUXD/utsuri/releases/download/dev/utsuri-dev-arm64.dmg) · [开发版说明](https://github.com/MERURUXD/utsuri/releases/tag/dev)。跟随 main 滚动更新，可能包含尚未稳定的功能。可以和稳定版并装，媒体库、设置和更新渠道各自独立。
- 稳定版发布后，可在 [GitHub Releases](https://github.com/MERURUXD/utsuri/releases) 下载。稳定版只接收正式更新。

从应用菜单选择「检查更新…」，或前往「设置 → 通用 → 软件更新」查看新版本和更新内容。默认只手动检查。可以单独开启自动检查，再选择是否自动下载安装。安装完成后可以立即重启，也可以等下次打开。应用会验证更新包的签名。从只读磁盘映像或源码运行时无法就地更新。

Utsuri Dev 使用 ad hoc 签名，未经 Apple 公证，macOS 可能阻止首次打开。请确认从本仓库下载，在下载目录运行 `shasum -a 256 utsuri-dev-arm64.dmg`，与 [SHA256SUMS](https://github.com/MERURUXD/utsuri/releases/download/dev/SHA256SUMS) 中同名文件的校验值核对。遇到安全提示时请参阅 [Apple 的说明](https://support.apple.com/zh-cn/102445)，不要关闭系统安全保护。更新签名只能验证后续更新。

## 现在能做什么

- 扫描文件夹，识别常见字幕组命名、`Season 2` 目录、合集、OVA、剧场版；拿不准的放进"待确认"，不乱猜。
- 文件改名、搬家后，进度和已看状态不丢；硬盘没接上时，记录保留。
- 播放、续播、自动连播、同一集多个版本切换、外挂字幕自动匹配。同一季可以沿用选过的音轨和字幕，单个文件的设置优先。
- 按"真正播过的部分"判断是否看完，直接拖到片尾不算。
- 从 Bangumi 获取封面、简介、评分和分集标题，也可以在放送日历里浏览，或在探索页按季度、标签找还没下载的番剧。匹配不准的不乱配，可以自己选。
- 在追番页管理想看、在看、看过、搁置和抛弃。登录后，Bangumi 上还没有本地文件的番剧也会出现在这里。本机的「喜欢」单独保留。
- 在番剧页选字幕组和版本，按集下载。默认勾选已播出的缺集，也可以从单集旁的下载按钮进入。下载完成后自动进媒体库。资源来自蜜柑计划，找不到时用 Anime Garden，也可以添加磁力链接。
- 为正在播出的番剧开启追更，按选定的字幕组、清晰度和字幕自动下载新集，默认跳过已看集，也可以补齐缺集或只接收提醒。搁置或抛弃后暂停自动下载，恢复在看时沿用原设置。只在应用打开时检查。
- 播放时显示视频旁的弹幕文件。也可以在「设置 → 弹幕」启用在线匹配，查看可用来源、调整样式和屏蔽关键词。B 站无需密钥，弹弹play 需要单独启用。
- 用 Anime4K 超分，电脑跟不上时自动降档。
- 识别错了可以改名、合并番剧，或更正某个文件的集数，重新扫描后不会丢。
- 从不写入、移动或删除你已有的媒体文件；只有通过 Utsuri 下载的视频，才能在下载页选择删除。不读写你的 mpv 或 IINA 配置。

### 补齐一季

在番剧页点「下载」。如果第 1 集已入库，第 2 到 12 集都已播出且有匹配资源，会直接选中这 11 集。切换字幕组时保留选集范围，按住 Shift 可以连选。有缺集时，可以只为那一集换版本。勾选「本季记住这个版本」后，下次打开沿用主版本，不会改动追更规则。合集、特典或集号不清的资源可从「全部资源」手动选择。

### 给番剧配弹幕

在「设置 → 弹幕」打开「在线匹配弹幕」，再启用弹弹play。已在本机登录钥匙串配置凭证的 Utsuri Dev 用户可以点「使用钥匙串…」。从访达打开应用也能使用这项授权。仅开启在线匹配时仍可使用 B 站。

番剧关联了 Bangumi 条目后，播放时会优先用条目编号查找弹弹play 番剧，确认集号后只取当前集的弹幕。可在番剧页的「更多 → 弹幕来源…」查看对应关系，用番名或弹弹play 作品编号重新关联，或恢复自动匹配。播放器的「弹幕」浮层显示当前来源和条数，可以重新获取或只为当前视频选择弹幕。单集手动选择优先于整季设置。

## 联网

未登录时默认关闭联网功能。查找和下载资源由你发起，没下完的会在下次打开应用时继续。各功能只发送下面这些内容：

| 功能 | 服务 | 发送 |
|---|---|---|
| 放送日历 | Bangumi | 不发送你的数据 |
| 探索 | Bangumi | 选择的季度、标签、排序，以及你输入的搜索词 |
| 番剧资料 | Bangumi | 番名 |
| 收藏同步 | Bangumi | 账号标识、番剧与分集编号、收藏状态、私密设置、个人评分和分集已看标记 |
| 在线弹幕 | B 站 | 所看番剧和分集的 B 站编号，不发送文件信息和搜索词 |
| 在线弹幕（单独启用） | 弹弹play | Bangumi 条目编号、弹弹play 作品和分集编号。按文件匹配时会发送文件名、大小、时长及前 16 MiB 的哈希值。搜索时发送番名和可用的集数 |
| 查找下载资源 | 蜜柑计划、Anime Garden | 番名、Bangumi 条目编号，以及你输入的搜索词 |
| 追更 | Bangumi、蜜柑计划、Anime Garden | 追更番剧的条目编号与番名（仅在应用打开时检查） |
| BT 下载 | 其他下载者、Tracker 和 DHT 网络 | 你的 IP 地址和正在下载的资源；下载时也会上传 |
| 软件更新 | GitHub Releases | 检查时请求当前平台和架构的版本清单，下载时请求对应版本的完整包或差分包 |

登录 Bangumi 后默认开启双向同步，可以在设置中关闭。登录前的本机记录须经你确认才会补传。退出账号会隐藏该账号的在线收藏，待上传的修改留给原账号。本地文件、播放位置、观看次数和播放历史不会上传。

看完一集会将未收藏或想看的作品标为在看。可以关闭自动收藏。新建收藏默认私密，已有收藏沿用原来的公开范围。更新进度可能在 Bangumi 生成动态。只有在正片总数明确、全部已播出并已看完时，才会自动标为看过。

## 从源码运行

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

### 桌面端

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

macOS 26 及以上使用系统液态玻璃，早期版本使用系统磨砂材质。播放器的弹幕、选集和探索页的年份选择使用 AppKit 浮层。未编译原生库时，直接 `go run` 仍可使用 MyGo 播放栏和备用菜单。

没有合适的视频时，可以生成一套测试媒体（需要 ffmpeg），它会显示启动命令：

```bash
go run ./cmd/utsuri-testlib /tmp/utsuri-test
```

B 站番剧的对应表随程序打包，新番上线后用 `go generate ./internal/danmaku` 更新。

运行日志在资料目录的 `logs/utsuri.log`，崩溃信息在 `logs/crash.log`。提交前运行全部检查：

```bash
scripts/check.sh
```

弹弹play 弹幕和 Bangumi 登录需要开发者密钥。密钥不在仓库里，自己构建时可以用环境变量 `UTSURI_DANDANPLAY_ID`、`UTSURI_DANDANPLAY_SECRET`、`UTSURI_BANGUMI_ID` 和 `UTSURI_BANGUMI_SECRET` 提供。桌面端仍需在弹幕设置中启用弹弹play。只有打包的 macOS Dev 版提供读取既有登录钥匙串凭证的选项，设置文件只保存授权选择。

## macOS 打包与发布

在仓库根目录运行。构建机需要 Apple 芯片、Xcode 26 或更新版本、Go 1.27、Python 3、jq 和生成测试片段用的 ffmpeg，创建草稿还需要已登录的 GitHub CLI。首次构建按 [runtime.lock](scripts/runtime.lock) 下载并校验源码，在临时目录编译播放依赖。后续使用 `dist/runtime/` 下与构建脚本、源码和 Xcode 版本对应的缓存。草稿流程使用随包的 libmpv 和 ffprobe 运行完整测试。

### 本地演练

```bash
scripts/release.sh preview 0.1.0
```

可以从尚未提交的已跟踪文件构建。脚本使用一次性更新密钥和 ad hoc 签名，结果放在新建的 `dist/preview-v0.1.0.*` 目录。直接打开其中的 `Rehearsal.app`，检查更新、安装并重启，即可验证从预览版升级到 0.1.0。保留同目录的清单和压缩包。预览版只读取本地更新，默认使用独立的 `utsuri-preview` 资料目录。不要分发预览产物。

### Dev 滚动发布

每次推送 main 都会触发 [Utsuri Dev 工作流](https://github.com/MERURUXD/utsuri/actions/workflows/dev.yml)。它先用随包播放器运行检查，再打包、签名，最后更新同一个 `dev` 预发布和标签。连续推送时只发布仍在 main 顶端的版本。版本号在 `mygo.json` 的版本后追加 `-dev.<提交总数>`，因此构建需要完整 Git 历史。

GitHub 托管的 Mac 如果没有硬件加速的 OpenGL 3.2，检查摘要会列出无法运行的 5 个画面测试。真实 libmpv 播放、跳转、字幕、音轨和观看记录仍会测试。请在支持硬件加速的 Mac 上运行 `scripts/release.sh verify` 验证画面、缩放和超分。

工作流使用仅允许 main 的 GitHub 环境 `dev`。环境变量 `UTSURI_DEV_UPDATE_PUBLIC_KEY` 对应公钥，环境 Secret `UTSURI_DEV_UPDATE_KEY` 对应私钥。单独备份这对密钥并沿用，切勿与正式版混用。用 `scripts/release.sh dev` 在本地构建时，脚本从仓库外的 `~/.config/utsuri/dev-update-keys/` 或 `UTSURI_DEV_UPDATE_KEYS` 读取开发版密钥，不上传文件。

更新归档按版本命名。工作流校验新附件后才切换安装包和清单，保留上一版归档以便已开始的更新完成。发布失败时可在 Actions 重跑，已发布的同一提交不会重复发布。

### 正式版本

1. 首次发布前运行一次 `scripts/release.sh keygen`，备份 `~/.config/utsuri/update-keys/` 中的 Ed25519 密钥对。可用 `UTSURI_UPDATE_KEYS` 指定仓库外的绝对目录。后续版本必须使用原密钥，丢失时已安装的客户端需要手动重装。请勿把私钥放入仓库或发布附件。
2. 准备非空的 Markdown 更新说明，文件内容从正文开始。提交所有变更后运行 `scripts/release.sh build 0.1.0 /path/to/notes.md` 做本地构建。版本号使用递增的 `X.Y.Z`，同时用于应用、磁盘映像和更新清单。脚本只在临时目录中生成构建配置。
3. 确认允许创建草稿后，在与 GitHub 上 main 相同的提交运行 `scripts/release.sh draft 0.1.0 /path/to/notes.md`。脚本会检查版本和更新公钥指纹，运行完整测试，重新构建并上传到 GitHub 草稿。已有同名标签或草稿会中止操作。上传中断时先检查草稿中已有的文件。
4. 核对目标提交、说明和附件，确认无误后在 GitHub 发布为最新稳定版，标签为 `v0.1.0`。保留 DMG、更新归档、差分包（如有）、`update-darwin-arm64.json`、播放依赖源码包、`update-key.sha256` 和 `SHA256SUMS`。在下载目录运行 `shasum -a 256 -c SHA256SUMS` 核对附件。已发布的版本有问题时，用更高版本号发布修复。

默认使用免费的 ad hoc 签名。需要 Apple 签名与公证时，在运行 `build` 或 `draft` 前同时设置 `UTSURI_SIGN_IDENTITY`（完整的 `Developer ID Application` 身份）和 `UTSURI_NOTARY_PROFILE`（已配置的 notarytool 钥匙串配置名称）。开发用的 Apple Development 证书不适用于这一步。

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

Utsuri 的代码以 [Apache License 2.0](LICENSE) 发布。涉及的第三方程序、库和素材各自保留原许可，见 [NOTICE](NOTICE)。安装包中可在 `Contents/Resources/licenses` 查看许可。随包的 libmpv 和 FFmpeg 采用 LGPL 构建，源码及构建脚本在同一版本的 `utsuri-<版本>-playback-sources.tar`。解包后运行 `sources/runtime.sh 新目录` 可离线重建，产物对应 `Contents/Resources/playback`。自行替换应用内文件会改变签名，需要重新签名。
