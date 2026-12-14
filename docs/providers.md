# 媒体源接口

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
