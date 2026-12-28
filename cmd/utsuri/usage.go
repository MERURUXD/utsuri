package main

const usageEN = `Usage: utsuri <command> [options]

Library
  scan <folder>                      add a folder and scan it (files are never modified)
  library list [--filter F] [--sort S]
                                     F: unwatched, watching, watched, favorite
                                     S: title, recent_watch, recent_added, year
  library search <text>
  library show <series-id>           episodes, versions and their ids
  library pending                    videos that could not be identified safely
  library assign <asset-id> --series <id|title> --episode N [--season N] [--kind K]
                                     K: regular, special, ova, oad, movie, ncop, nced, other
  library rename <series-id> <title>
  library merge <into-id> <from-id>
  library favorite <series-id> [on|off]
  roots list | roots remove <id>

Playback
  play <file> | play --episode <id> | play --series <id>
  continue [--list]                  resume the most recent item, or list all
      --from 1m30s   --start-over   --no-next   --sub <file>
      --speed 1.5    --volume 0-100   --mute     --null (no window, no sound)
      --upscale off|light|standard|restore
                                     sharper enlargement; lowered by itself when frames drop

Danmaku
  danmaku show <file>                comments from <name>.xml next to the video, or online
      --block "a,b"   --merge 5s (join identical comments)   --refresh
  danmaku search <title> [--episode N]
  danmaku link <file> <id> [--shift 1.5s] | danmaku unlink <file>
      --bilibili                     for all three: ask Bilibili for shows it streams in
                                     mainland China; sends nothing about your files
                                     dandanplay needs UTSURI_DANDANPLAY_ID and _SECRET;
                                     it gets the file name, size, length and a partial hash

Records
  history [--clear]
  watched <episode-id> | unwatched <episode-id>

Other
  inspect <file>                     what the name, the media and its subtitles say
  doctor                             check libmpv, decoding, ffprobe and the database
  version

Global options: --db <path>  --json  --lang en|zh-Hans`

const usageZH = `用法：utsuri <命令> [选项]

媒体库
  scan <文件夹>                      添加并扫描文件夹（从不修改你的文件）
  library list [--filter F] [--sort S]
                                     F：unwatched 未看、watching 在看、watched 已看、favorite 收藏
                                     S：title 标题、recent_watch 最近观看、recent_added 最近添加、year 年份
  library search <关键词>
  library show <番剧编号>            查看剧集、各个版本及其编号
  library pending                    无法可靠识别、等待确认的视频
  library assign <文件编号> --series <编号|标题> --episode N [--season N] [--kind K]
                                     K：regular、special、ova、oad、movie、ncop、nced、other
  library rename <番剧编号> <标题>
  library merge <保留的编号> <并入的编号>
  library favorite <番剧编号> [on|off]
  roots list | roots remove <编号>

播放
  play <文件> | play --episode <剧集编号> | play --series <番剧编号>
  continue [--list]                  续播最近一项，或列出全部
      --from 1m30s   --start-over 从头播放   --no-next 不连播   --sub <字幕文件>
      --speed 1.5    --volume 0-100          --mute 静音        --null 无窗口无声音
      --upscale off|light|standard|restore
                                     超分：关闭、省电、标准、修复老片；掉帧时自动降档

弹幕
  danmaku show <文件>                读取视频旁的同名 .xml，或在线获取
      --block "词1,词2" 屏蔽   --merge 5s 合并相同弹幕   --refresh 重新获取
  danmaku search <标题> [--episode N]
  danmaku link <文件> <编号> [--shift 1.5s] | danmaku unlink <文件>
      --bilibili                     以上三个命令可用：向 B 站查询大陆版番剧，不发送文件信息
                                     弹弹play 需设置 UTSURI_DANDANPLAY_ID 和 _SECRET，
                                     会向它发送文件名、大小、时长和部分内容的哈希

记录
  history [--clear]
  watched <剧集编号> | unwatched <剧集编号>

其他
  inspect <文件>                     查看文件名识别结果、媒体信息和字幕
  doctor                             检查 libmpv、硬件解码、ffprobe 和数据库
  version

全局选项：--db <路径>  --json  --lang en|zh-Hans`
