# AcayFlower

AcayFlower 是用 Go 和 NSGo 编写的个人媒体播放器，支持本地目录、手动选择的照片和视频、SMB 共享以及开放的剧集目录。默认使用完整播放区，底部控制条提供播放、暂停、切换和进度拖动。

## 快速开始

安装 Go 1.27.5 或允许 Go 自动选择工具链。构建当前平台需要相应的原生 SDK。以下示例在 Apple Silicon Mac 上运行。

```sh
git clone https://github.com/mcxen/AGP.git
cd AGP
go mod download
go tool nsgo build -version 0.5.0 -target macos_arm64 -installers=false
open dist/AcayFlower-0.5.0-macos_arm64/AcayFlower.app
```

`nsgo build` 会获取播放器的原生依赖。已有 FFmpeg 9 动态库时也可以直接执行 `go run . /path/to/media`。支持从桌面拖入本地目录、单个媒体文件或剧集 JSON。

| 平台 | 构建目标 | 视频后端 |
| --- | --- | --- |
| macOS | `macos_arm64`、`macos_x64` | nsgo-media |
| Windows | `windows_x64` | nsgo-media |
| Linux | `linux_x64` | nsgo-media |
| iOS | `ios_simulator`、`ios` | nsgo-media |
| Android | `android_arm64` | NSGo `core.Video` |

把构建命令中的目标替换为表内值。Android 需要 JDK、Android SDK 和 NDK，默认 APK 使用调试签名。iOS 真机需要开发团队签名。

## 操作

选中「媒体源」添加来源。每个目录可设置文件名自然排序、文件类型、修改时间、拍摄时间、大小或随机排序，可以切换升降序、递归读取和图片分组。拍摄时间使用媒体源提供的 `Taken`，缺失时使用修改时间。内置目录源当前只提供修改时间。

播放列表先排序，再把相邻图片合成一组。例如 `1.mp4`、`2.jpg`、`3.png`、`4.mov` 会显示为三项。缩略图可以直接跳转。收藏和历史按当前目录筛选。

桌面端侧栏采用「固定顶层 + 当前源上下文 + 固定底部」结构；本地目录与 SMB 提供懒加载文件树，在线插件按能力显示推荐、分类和站内搜索。设置页分为「播放（全局）/ 当前源 / 插件 / MCP」，只显示当前源有效的控件。手机端底部导航固定为「播放 / 探索 / 媒体源 / 设置」四项。

需要连续浏览时，在「设置 → 播放 → 刷播模式」开启 TikTok 式刷播。开启后可上下滑动或滚轮切组、双击中间收藏。切换模式保留当前媒体、进度和暂停状态，应用会记住选择。

| 操作 | 快捷键 / 手势 |
| --- | --- |
| 上一项 / 下一项 | 播放区底部按钮，按播放顺序切换 |
| 上一组 / 下一组 | ↑ / ↓、Page Up / Page Down |
| 图片组内翻页 | ← / →、左右滑动 |
| 播放 / 瀑布流 | `G`（网格态 ↑ / ↓ 选择，Enter / 空格打开） |
| 暂停或继续 | 空格 / 单击视频（播放时控制条 2.6 秒自动淡出，悬停即现） |
| 临时倍速快进 | 长按画面临时 2× 倍速，松手恢复 |
| 视频快退 / 快进 5 秒 | ← / →（刷播时为组内切换）、J / K、双击画面左侧 / 右侧 |
| 收藏 / 取消收藏 | `L` 或心形按钮 |
| 逐帧后退 / 前进 | , / . |
| 静音、倍速、循环/连播 | M、V（记忆倍速）、R（记忆循环/自动连播） |
| 画布充满 / 适应 | C / 双指捏合（记忆比例） |
| 边栏、播放队列、沉浸、退出 | B、Q、F、Esc |
| 打开目录、播放与字幕设置、指南 | O / ⌘O、S / ⌘,、H |
| 文件树移动、折叠、展开、打开 | ↑ / ↓、← / →、Enter |
| 当前插件源站内搜索 | ⌘K / `/`（回车执行，清空返回推荐首页） |
| 音轨/字幕/画质/定时/复制文件 | 右键画面或队列项、系统原生菜单栏 |

## 接入媒体

- 手机可通过相册选择照片，也可以用系统文件选择器多选视频和图片。当前版本没有自动扫描整部手机的相册。
- 添加 SMB 时分别填写主机、共享名或 `共享名/子目录`、用户及密码。应用通过本机回环地址按需读取视频，支持 HTTP Range。密码不写入偏好文件，关闭应用后需要重新连接。
- 「短剧订阅」可导入 [示例目录](examples/catalog.json) 或读取 HTTPS JSON。示例使用 MDN 和 W3C 的公开测试片段。导入后选择剧集文件夹开始播放。请只添加可信且有权访问的来源。
- 开发者可以通过 [媒体源接口](docs/providers.md) 接入其他平台。Emby 暂未实现。

应用将目录偏好、最近的本地目录、收藏和最近浏览的文件标识保存在应用数据目录下的 `AcayFlower/library.json`。远程源会向所选服务发起请求。

## 切换机制与性能

- **播放与预载**：普通播放不预开相邻视频，看图时只预读相邻的非懒加载图片。刷播模式使用三槽双向预载。切换时暂停旧槽音频，目标视频首帧或图片解码及 EXIF 方向校正完成后再切换可见层。解码后的图片进入有界 LRU 缓存（16 张 / 72 MiB 上限）。
- **虚拟化队列与 LIFO 缩略图池**：播放队列基于 NSGo 原生 `core.List` 复用单元格并支持实时搜索，万级目录流畅滚动；视频缩略图采用 256 项 LRU 与可见优先（LIFO）工作池，并直接复用已解码首帧。
- **自然排序与惰性 EXIF**：排序键预分配后稳定排序，当前 Apple M4 基准中 10,000 项约 `8.05 ms`、`3 allocs/op`；选择「拍摄时间」时仅并行读取 JPEG EXIF 头部。
- **跟随系统外观与全原生控件**：采用 `core.AppearanceSystem` 实时响应系统浅色与深色模式；背景、表面和强调色仍使用 AcayFlower 自定义调色板，并非完全系统原生调色板。Apple 平台启用原生 `NSSegmentedControl`/`UISegmentedControl`、`NSSlider`/`UISlider`、`NSProgressIndicator`/`UIActivityIndicatorView` 与 `NSSwitch`/`UISwitch`；iOS / Android 采用原生 `ui.TabShell`（`UITabBar` / Material 3 导航栏）、`ui.NavPage`（`UINavigationBar` 大标题与 SF Symbols 栏按钮）及 `mobile.Immersive` 沉浸式全屏；桌面端保留原生菜单栏、右键菜单、`KeepAwake` 防休眠、弹簧布局动画与单轴对齐三栏浮空工作区。
- **视频播放**：支持自动隐藏控制条、长按临时倍速、双击两侧进退、双指捏合切换铺满/适应、断点续播与倍速/比例记忆、多音轨与内外挂字幕（自动发现同名字幕 `.srt`/`.vtt`/`.ass` 并实时渲染）、定时关闭及 GPU 实时画质增强。

核心源码位于 [src/app](src/app) 与 [src/source](src/source)，根目录 [main.go](main.go) 仅为构建入口。

验收范围与后续计划见 [TODO](TODO.md)。

## 许可

项目源码采用 [GNU AGPL v3](LICENSE)。第三方库及示例片段保留各自的许可。构建时引入的 FFmpeg 动态库有独立分发要求，分发二进制前请核对 [nsgo-media 的 FFmpeg 说明](https://github.com/nsgo-dev/nsgo-media/blob/v0.2.0/docs/ffmpeg.md) 并提供对应源码和通知。
