# AcayFlower

AcayFlower 是用 Go 和 NSGo 编写的个人媒体播放器。打开一个目录，上下切换视频和图片组，左右翻看组内的照片。支持本地目录、手动选择的照片和视频、SMB 共享以及开放的剧集目录。

## 快速开始

安装 Go 1.27.5 或允许 Go 自动选择工具链。构建当前平台需要相应的原生 SDK。以下示例在 Apple Silicon Mac 上运行。

```sh
git clone https://github.com/mcxen/AGP.git
cd AGP
go mod download
go tool nsgo build -target macos_arm64 -installers=false
open dist/AcayFlower-0.1.0-macos_arm64/AcayFlower.app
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

| 操作 | 快捷键 |
| --- | --- |
| 上一项 / 下一项 | ↑ / ↓、Page Up / Page Down、滚轮 |
| 图片组内翻页 | ← / → |
| 暂停或继续 | 空格 |
| 后退或前进 5 秒 | J / K |
| 静音、倍速、循环 | M、V、R |
| 收藏、沉浸模式、退出 | L、F、Esc |
| 打开目录、目录设置、播放队列 | O、S、Q |
| 重试、快捷键帮助 | Enter、H |

## 接入媒体

- 手机可通过相册选择照片，也可以用系统文件选择器多选视频和图片。当前版本没有自动扫描整部手机的相册。
- 添加 SMB 时分别填写主机、共享名或 `共享名/子目录`、用户及密码。应用通过本机回环地址按需读取视频，支持 HTTP Range。密码不写入偏好文件，关闭应用后需要重新连接。
- 「短剧订阅」可导入 [示例目录](examples/catalog.json) 或读取 HTTPS JSON。示例使用 MDN 和 W3C 的公开测试片段。导入后选择剧集文件夹开始播放。请只添加可信且有权访问的来源。
- 开发者可以通过 [媒体源接口](docs/providers.md) 接入其他平台。Emby 暂未实现。

应用将目录偏好、最近的本地目录、收藏和最近浏览的文件标识保存在应用数据目录下的 `AcayFlower/library.json`。远程源会向所选服务发起请求。

## 切换机制

两层播放器常驻。选中下一项时暂停上一条音频并保留上一次画面，目标视频确认首帧或图片解码完成后才切换可见层。连续输入只提交最新目标，停留后预载相邻项。桌面和 iOS 用 `Snapshot` 判断解码结果，Android 依据系统播放器首次正向进度判断。切换慢时有可能短暂保留前一帧。

验收范围与后续计划见 [TODO](TODO.md)。

## 许可

项目源码采用 [GNU AGPL v3](LICENSE)。第三方库及示例片段保留各自的许可。构建时引入的 FFmpeg 动态库有独立分发要求，分发二进制前请核对 [nsgo-media 的 FFmpeg 说明](https://github.com/nsgo-dev/nsgo-media/blob/v0.2.0/docs/ffmpeg.md) 并提供对应源码和通知。
