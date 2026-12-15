# 媒体源与 AcayFlower 通用媒体插件协议 (afp1)

## AcayFlower 通用媒体插件 (`afp1` / `.afplugin`)

AcayFlower 内置纯 Go JS 引擎与完整的原生宿主能力（`src/plugin`，全平台零 C 依赖），采用面向视频、短剧、漫画与创作者订阅的通用协议 **`afp1`**（单文件 `.afplugin` JSON 包），同时自动兼容转换 `idj-plugins`（`.idjplugin` / `subscription.json`）以及旧版 MoeJS 创作者插件。

- **标准能力函数**（`export default { ... }`）：
  - `home()` → 返回分类列表与推荐/首页媒体流
  - `category({ id, page })` / `search({ keyword, page })` → 分类与检索流
  - `detail({ id })` → 返回详情简介、标签、多图/视频混合列表（`media`）或分集列表（`lines` / `episodes` / `chapters`）
  - `play({ dramaId, episodeId })` → 按需懒解析真实播放流与自定义请求头（内置本地回环 Range + HLS `.m3u8` 重写代理）
  - `pages({ mangaId, chapterId })` → 返回漫画/套图全页图片列表（播放器底部自动渲染 N 条分段进度横线）
- **媒体类型边界**：AcayFlower 仅加载视频/短剧和图片/漫画源；市场条目可提供 `cover` 与 `screenshots` 预览字段，未提供时只显示通用封面占位。
- **自定义参数 (`manifest.inputs` / `host.settings`)**：
  - 每个插件均可声明可定制参数（如预置 `cum-st` 创作者插件支持 `creator_url` 默认 `https://cum.st/creators/patreon/6255090` 与 `keyword` 关键词筛选），支持在**首页**、**右侧栏「详情 / 首页」**实时修改参数、刷新与置顶。
- **内置转换工具**：
  - `AcayFlower --convert-idj <idj-plugins目录> <afp1输出目录>` 可一键批量转换 `subscription.json` 与 `.idjplugin` 为 `.afplugin`（上游 74 个插件中，当前 68 个视频/短剧或图片/漫画插件会进入 AcayFlower）。

加载与播放机制：
- 支持任意 `http://` / `https://` 站点、跨域名 CDN、自定义 `Referer`/Cookie 与重定向；竖屏/横屏/方图等任意比例均按原画面长宽比自动最大化（宽或高触顶不裁剪）。
- 文章/剧集按组懒加载（`source.GroupExpander`）：上下切换媒体组，左右切换组内图片与视频；右侧栏支持 **「列表 / 详情 / 首页」** 一键切换。

## 插件市场、自定义插件源与上传

在应用内打开「插件管理与市场」（或 iOS 原生页面）：
- **插件市场**：内置 `AcayFlower 通用媒体插件库 (afp1)`、`idj-plugins 上游订阅源` 与 `MoeJS 媒体插件库`，支持按 视频 / 短剧 / 漫画 分类筛选与一键安装。
- **自定义插件源**：支持添加任意 `afp1` `index.json`、`idj` `subscription.json`、GitHub 仓库（`https://github.com/owner/repo`）或自建开放网关（`GET /api/plugins/index`、`GET /api/plugins/{id}`、`POST /api/plugins/publish`）。
- **上传插件**：支持从已安装插件一键填充或直接粘贴 `.afplugin` / JS 源码，一键发布到自定义开放插件网关。

## 内置 MCP 接口（HTTP `/mcp` 与 `--mcp-stdio`）

- **HTTP 模式**：在「插件管理 → MCP 接口」开启内置 HTTP 服务器（默认 `http://127.0.0.1:19830/mcp`，可选局域网、只读模式与 Bearer 密钥），提供一键复制 Claude Code CLI、HTTP JSON、Stdio JSON 与完整 AI 提示词。
- **Stdio 模式**：使用 `AcayFlower --mcp-stdio` 启动标准 JSON-RPC 2.0 MCP 服务。
- **工具集**：`plugin_guide`、`plugin_list`、`plugin_get`、`plugin_check`、`plugin_save`、`plugin_install`、`plugin_convert_idj`、`plugin_delete`、`plugin_open`、`market_sources_list`、`market_source_add`、`market_source_remove`、`market_browse`、`market_install`、`market_publish`。

## 通过 JSON 接入短剧

平台可以在 HTTPS 地址返回 UTF-8 JSON，也可以让用户下载一个本地 JSON 文件。选择「短剧订阅」载入。平台无需发布可执行代码。

```json
{
  "version": 1,
  "name": "样片",
  "series": [
    {
      "title": "第一季",
      "episodes": [
        {
          "title": "第一集",
          "url": "https://interactive-examples.mdn.mozilla.net/media/cc0-videos/flower.mp4"
        }
      ]
    }
  ]
}
```

目录上限为 4 MiB。`version` 必须为 1，片库和每部剧必须有名称和内容。播放地址必须使用不带用户名和密码的 HTTPS URL。每部剧对应一个文件夹，集序按返回顺序编号。v1 的文件夹和集标识取自数组位置，更新目录时宜在末尾追加。重新导入或重新请求时才刷新目录。完整样例在 [catalog.json](../examples/catalog.json)。

## 编译进应用的 Go 适配器

在项目内新建 `providers/studio/studio.go`，按示例实现。再从根包空白导入 `github.com/mcxen/AGP/providers/studio`，重新编译，适配器会出现在短剧订阅页。内置 `短剧目录 v1` 也通过这套注册接口接入。

```go
package studio

import (
    "context"
    "github.com/mcxen/AGP/src/source"
)

func init() {
    source.Register(source.Provider{
        Name: "Studio",
        Prompt: "Studio 目录 URL",
        Open: func(ctx context.Context, input string) (source.Source, error) {
            return source.Subscribe(ctx, input)
        },
    })
}
```

自定义平台可把自己的接口返回值转换成 `source.Collection`，或实现 [source.Source](../src/source/source.go)。

| 方法 | 约定 |
| --- | --- |
| `Key() string` | 稳定的源标识，参与本地偏好存储。不要使用密码、签名播放地址或临时凭据。 |
| `Title() string` | 用户可读的媒体源名称。 |
| `List(context.Context, string) ([]source.Item, error)` | 根目录是 `.`。目录使用斜杠分隔的相对路径。响应取消，返回一层内容。 |
| `Close() error` | 释放连接、文件和后台服务，允许与正在退出的请求并行。 |

每项提供全源唯一、稳定的 `ID`、显示名 `Name` 和 `Kind`。目录使用 `source.Folder`，视频使用 `source.Video` 并设置 `URI`，图片使用 `source.Image` 并提供 `Read(ctx)`。可选 `Size`、`Modified`、`Taken` 参与排序。宿主负责分组、翻页、预载和播放。

Go 适配器与客户端具有相同的本地权限，集成前需要审核源码。远程目录只解析数据，不会下载执行 Go 插件。
