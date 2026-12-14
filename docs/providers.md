# 媒体源与 MoeJS 插件接口

## MoeJS 运行时媒体插件（推荐）

AcayFlower 内置纯 Go JS 沙箱（`src/plugin`，全平台零 C 依赖），直接兼容 `moejs-media-plugins` 生态。支持从「媒体源 → MoeJS 媒体插件」或直接拖入窗口安装：

- **MoeJS `.bar` 插件**：解析 `<bar>` 元数据、`<permissions><network origin="..."/>` 域名白名单、`<inputs><input name="creator_url" .../>` 参数表单及 `<script><![CDATA[...]]>`。
- **独立适配器脚本**（`.mjs` / `.js` / `.ts`）：导出 `parseCreatorPage(html, baseURL)`、`parseArticlePage(html, pageURL)` 与可选 `normalizeGroup(group, page)`。
- **插件市场索引 / 清单**（`index.json` / `sources.json`）：自动解析相对地址并在存在 `sha256` 字段时校验完整性。

加载与播放机制：
- 支持任意 `http://` / `https://` 站点、跨域名 CDN 媒体与重定向，自带并发控制与退避重试。
- 文章/帖子按媒体组懒加载（`source.GroupExpander`）：上下切换媒体组，左右切换组内图片与视频（底部自动显示 N 条分段进度横线），远程视频通过本机回环 Range 代理透传 `Referer`。

## 插件市场、自定义插件源与上传（兼容 ScriptBoard 协议）

在应用内打开「插件市场与 MCP」弹窗（或 iOS 原生页面）：
- **插件市场**：内置 `MoeJS 媒体插件库` 与 `ScriptBoard 开放市场`，支持搜索与一键安装/更新。
- **自定义插件源**：支持添加任意公开 GitHub 仓库（`https://github.com/owner/repo`）、静态 `index.json` / `sources.json` 地址，或自建开放市场网关（实现 `GET /api/market/index`、`GET /api/market/widgets/{id}`、`POST /api/market/publish`）。
- **上传插件**：支持从已安装插件一键填充或直接粘贴 `.bar` / `.mjs` 源码，通过 `POST /api/market/publish` 免登录发布到目标开放市场网关。

## 内置 MCP 接口（HTTP `/mcp` 与 `--mcp-stdio`）

- **HTTP 模式**：在「插件市场与 MCP → MCP 接口」开启内置 HTTP 服务器（默认 `http://127.0.0.1:19830/mcp`，可选局域网、只读模式与 Bearer 密钥），提供一键复制 Claude Code CLI、HTTP JSON、Stdio JSON 与完整 AI 提示词。
- **Stdio 模式**：使用 `AcayFlower --mcp-stdio` 启动标准 JSON-RPC 2.0 MCP 服务。
- **工具集**：`plugin_guide`、`plugin_list`、`plugin_get`、`plugin_check`、`plugin_save`、`plugin_install`、`plugin_delete`、`plugin_open`、`market_sources_list`、`market_source_add`、`market_source_remove`、`market_browse`、`market_install`、`market_publish`。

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
