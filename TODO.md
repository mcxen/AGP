# AcayFlower 开发清单与架构规划

每次验收分别记录代码完成、构建通过和真机验证。

---

## 一、已完成基线（v0.1.0 – v0.4.1）

### 首版核心
- [x] 在 OpenSpring 下独立建项，保留桌面和移动端布局、花形标识。
- [x] 公开媒体源接口（`src/source`），接通本地文件夹、系统选择器、SMB 和短剧目录。
- [x] 每个目录保存自己的排序、递归范围、分组和上次位置。
- [x] 先排序再合并连续图片，支持上下换项、左右翻图、键盘和触控板。
- [x] 视频双缓冲、图片预解码，目标未就绪时保留上一画面；损坏文件可跳过。
- [x] 桌面和移动端自适应布局，播放、静音、进度、倍速、收藏和历史。
- [x] 在 macOS 上检查快速跳转、过期结果和损坏文件恢复。

### 性能、插件与多端打磨
- [x] 读取本地照片 EXIF 拍摄时间和方向，采用原生虚拟化列表（`core.List`）替代手动分页。
- [x] 升级三槽环形预载、图片与缩略图 LRU 缓存、自然排序、亚毫秒环境色漫反射，及 macOS 26 液态玻璃与全原生系统组件（菜单栏、右键菜单、NSSwitch、KeepAwake、Toasts）。
- [x] 支持瀑布流平铺视频和图集，网格态支持键盘选择与打开，并记忆视图模式。
- [x] 精简瀑布流卡片的重复类型/大小说明，视频使用播放图标，图集保留张数角标。
- [x] 全端改为跟随系统浅色/深色外观与原生控件（Apple 原生分段器、滑块、指示器、开关；iOS/Android 原生 `TabShell` + `NavPage` + 沉浸模式；桌面端弹簧布局过渡与自适应液态玻璃）。
- [x] 通用媒体插件协议 `afp1`（`.afplugin` / 兼容 `idj-plugins` 与 MoeJS）、内置插件市场、自定义源与 MCP 接口（HTTP + `--mcp-stdio`）。
- [x] 本地短剧库书架、历史缓存（SQLite）、移动端相册追加、源切换原子提交与视觉媒体边界约束（v0.4.0）。
- [x] 全平台应用图标（`assets/Icon.png`、`AppIcon.icns`、Windows/Linux 图标、Android 自适应与单色层、浅/深双色 `Launch.png`）、完整 `Info.plist`/Android 清单配置（ATS、iPad 多任务、`file_types`、Android 回环明文）、`cx.OnOpenFiles`、`desktop.AddRecentFile`、`PermissionLocalNetwork` 及 UI 无障碍/零抖动打磨（v0.4.1）。

---

## 二、下一阶段架构规划：方案 C（固定全局骨架 + 源能力上下文区 + 分层设置）

> **核心目标**：解决当前“所有媒体源共用同一套静态侧栏和静态设置项”导致的功能错配（如在线短剧缺搜索/分类直达、本地目录缺文件树、设置页出现大量对当前源无效的开关），同时保持桌面端与移动端导航骨架高度稳定、零迷失。

### 2.1 硬性设计与工程约束（Guardrails）

1. **导航稳定性约束（Anti-Disorientation）**
   - **桌面端左侧栏**采用「固定顶层 + 动态中段 + 固定底部」三段式结构；固定锚点（`首页`、`媒体源`、`设置`、`快捷键`、`展开/收起`）的位置和顺序在任何源下**禁止改变**。
   - **移动端（iOS / Android）**严格遵循 Apple HIG / Material 3：底部 `ui.TabShell` **永久固定为 4 项**（`播放`、`探索`、`媒体源`、`设置`），严禁随切源动态增删或重排底部 Tab；按源定制的内容仅在 `探索` 页内部与 `设置` 页的「当前源」分区中呈现。
2. **能力驱动而非类型硬编码（Capability-Driven）**
   - UI 层不得在多处散落 `strings.HasPrefix(store.Key(), "local:")` 或类型断言来拼装导航和设置。
   - 统一由源能力画像（`SourceProfile` / `Capabilities`）声明当前源支持哪些上下文视图与设置项；新接入源（如未来 WebDAV / Emby / Jellyfin）只需声明能力即可自动获得对应 UI。
3. **无关项不可见原则（Zero Irrelevant Controls）**
   - 对当前源无意义的导航项与设置项**直接隐藏**，不得以置灰或无效开关形式堆砌（例如：在线插件源隐藏「包含子文件夹 / 连续图片合并成组」，本地文件夹隐藏「站内搜索 / 分类频道」）。
4. **单真源与零重复（Single Source of Truth）**
   - 每个源专属配置（如插件 `manifest.inputs`、本地目录排序、短剧根目录管理）必须有明确主入口；右侧 `inspector` 只保留高频轻操作（如当前组附件/简介、快速刷新），避免与设置页重复堆叠长表单。
5. **无布局抖动与播放连续性（Zero Shift & Continuous Playback）**
   - 切换侧栏展开/收起、展开文件树节点、切换分类或输入搜索词时，**不得中断当前正在播放的视频槽位**，直到用户显式选定并打开新项。
   - 异步加载分类/搜索结果/子目录树时必须预留固定占位高度，数字计数统一使用 `core.FontTabularNums`。
6. **异步与虚拟化性能约束（Non-Blocking & Virtualized）**
   - 所有目录展开、远程搜索、分类拉取必须在后台 goroutine 执行并绑定可取消 `context.Context`，丢弃过期请求结果，仅通过 `cx.Post` 回写信号。
   - 文件树、分类列表、搜索结果列表超过轻量阈值时必须走 `core.List` 虚拟化渲染，禁止一次性挂载上千个节点。
7. **键盘可达性与无障碍约束（Keyboard & A11y）**
   - 新增的所有上下文导航项、文件树行、分类胶囊、搜索框必须具备明确 `core.Role*`（`RoleButton` / `RoleTab` / `RoleTreeItem`）、语义化 `Label`/`LabelFunc` 与 `FocusVisible: ui.FocusRing(...)`。
   - 支持全键盘操作：文件树 `↑/↓` 移动、`←/→` 折叠/展开、`Enter` 打开；插件源支持 `/` 或 `⌘K` 快速聚焦站内搜索。
8. **发布验收底线**
   - 多目标 vet 不作为发布门禁。
   - 本地必须通过 `go tool nsgo test ./...`、桌面多宽度（`1320x840`、`900x760`）与移动端模拟视口回归测试。
   - 本地重点验证 iOS 通用 IPA 与 macOS 打包；Windows、Linux、Android 仅在 Release Action 中构建发布。
   - 每次发布前检查上一版 Release Workflow 和资产是否成功，失败时先修复 CI，再提交新 tag。

---

### 2.2 媒体源能力与视图映射矩阵

| 媒体源类别 | 对应实现 | 桌面左侧中段（源上下文区） | 移动端「探索」页呈现 | 「当前源」专属设置项 |
| --- | --- | --- | --- | --- |
| **本地文件夹** | `source.Directory` (`local:`) | 刷播、瀑布流、**文件树（展开态内联目录树）**、收藏、历史 | 顶部目录面包屑 + 子目录抽屉 + 瀑布流 | 目录排序、升降序、连续图片合并成组、包含子文件夹（递归）、重新扫描 |
| **SMB 局域网共享** | `source.SMB` (`smb:`) | 刷播、瀑布流、**远程目录树（按需懒加载）**、收藏、历史 | 顶部路径面包屑 + 目录切换 + 瀑布流 | 目录排序、升降序、图片合并、递归开关、当前共享信息与重新连接 |
| **本地短剧库** | `seriesShelf` / `episodeSource` | **剧集书架（海报墙）**、正在追剧/选集、收藏、历史 | 剧集海报书架 + 续播入口 | 短剧根目录列表（添加/移除）、重新扫描剧库、自动连播下一集 |
| **短剧订阅 JSON / Provider** | `source.Collection` (`drama:`) | **剧集目录**、刷播/选集、收藏、历史 | 剧集分组列表 + 瀑布流 | 订阅地址/源文件信息、刷新目录、排序偏好 |
| **在线插件源（afp1 / idj / MoeJS）** | `plugin.AFPMediaSource` / `plugin.MediaSource` | **推荐首页**（`home`）、**分类频道**（`category`）、**站内搜索**（`search`）、收藏、历史（按插件 `capabilities` 动态裁剪） | 顶部搜索栏 + 横向分类胶囊 + 瀑布流 | 插件自定义参数（`manifest.inputs` 动态表单，修改即刷新）、刷新列表、清理该源预览缓存、置顶首页开关 |
| **系统相册 / 手选文件** | `source.Collection` (`photos` / `picked`) | 刷播、瀑布流、**追加照片/文件**、收藏、历史 | 顶部「追加相册」按钮 + 瀑布流 | 排序依据（含 EXIF 拍摄时间）、升降序、连续图片合并成组、清空本次列表 |

---

### 2.3 分阶段实施任务拆解

#### Phase 1：源能力画像与插件运行时交互补齐（契约层）
> **涉及文件**：`src/source/source.go`、`src/plugin/afp_source.go`、`src/plugin/source.go`、`src/app/app.go`、新建 `src/app/source_profile.go`

- [x] **1.1 定义源能力模型 `SourceCapabilities` 与 `SourceKind`**
  - 在 `src/app/source_profile.go`（或在 `src/source` 中定义公开能力接口 `CapabilityProvider`）建立结构化能力字段：
    - 导航能力：`FileTree`、`SeriesShelf`、`FeedHome`、`Categories`、`RemoteSearch`、`AppendItems`、`PlayFeed`、`MasonryGrid`
    - 设置能力：`LocalSort`、`ImageGrouping`、`RecursiveScan`、`SeriesRoots`、`PluginParams`、`SMBConnection`、`RefreshSource`
  - 统一实现 `client.activeSourceProfile()`，根据当前 `client.store`、`client.shelf` 与插件 `Manifest` 计算能力画像，消除业务层对 `store.Key()` 前缀的零散判断。
- [x] **1.2 为 `AFPMediaSource` 补齐运行期分类切换与站内搜索接口**
  - 当前 `OpenAFPMediaSourceWithParams` 仅在打开源时读取一次 `query` 或首页；需为 `AFPMediaSource` 新增可选接口（如 `source.CategoryBrowser` / `source.Searcher`）：
    - `Categories() []Category`（返回 `home()` 解析的分类列表）
    - `LoadCategory(ctx, categoryID, page)`（调用插件 `category` 方法并支持分页追加）
    - `Search(ctx, keyword, page)`（调用插件 `search` 方法并返回结果集，支持上下文取消与并发保护）
  - 兼容仅实现 `home` 的插件（未声明 `search`/`category` 时能力位自动置 `false`）。
- [x] **1.3 Phase 1 测试**
  - 单元测试覆盖 6 类源的能力画像推导结果。
  - 为 `AFPMediaSource` 新增 `LoadCategory` 与 `Search` 的单元测试（含取消与错误隔离）。

#### Phase 2：桌面端双区左侧栏与源上下文视图（桌面导航层）
> **涉及文件**：`src/app/ui.go`、`src/app/app.go`、新建 `src/app/sidebar_context.go`、`src/app/navigation_test.go`

- [x] **2.1 重构左侧栏为三段式布局**
  - **顶部固定区**：`brandMark` + `首页` + `媒体源`（带当前源激活指示与快速切换菜单）+ 分隔线。
  - **中部源上下文区（`sidebarContextSection`）**：
    - 在首页（无激活源）时：显示快捷入口（`本地短剧`、`打开本地文件夹`、`已置顶源快捷列表`）。
    - 收起态（`64pt`）：仅渲染当前源支持的核心图标按钮 + Tooltip（如本地源显示「刷播 / 瀑布流 / 目录 / 收藏 / 历史」，插件源显示「推荐 / 分类 / 搜索 / 收藏 / 历史」）。
    - 展开态（`220pt–248pt`）：显示当前源标题标签 + 对应上下文功能列表。
  - **底部固定区**：`设置 (S)`、`快捷键指南 (H)`、`展开/收起侧栏`。
- [x] **2.2 实现展开态内联「文件树」（本地目录 & SMB）**
  - 新增轻量化目录树状态（展开路径集合、子目录缓存、按需异步 `store.List(ctx, dir)` 懒加载，切源时清理）。
  - 仅列出子文件夹节点（过滤普通文件，点击目录即切换 `client.scan(store, dir)`），高亮当前所在目录与祖先路径，支持折叠/展开与返回上级。
  - SMB 远程目录懒加载期间显示行内小菊花指示器（无布局抖动），失败时行内展示重试。
  - 目录数量较大时使用 `core.List` 虚拟化渲染。
- [x] **2.3 实现在线插件源上下文区（推荐 / 分类 / 站内搜索）**
  - 展开态直接展示可折叠分类列表（点击分类调用 `LoadCategory` 并在主视图展示结果，支持返回「推荐首页」）。
  - 站内搜索入口：收起态点击聚焦搜索框或自动展开侧栏并聚焦输入框；支持回车触发远程 `Search`、清空回到首页流、记录最近搜索词。
  - 历史/收藏筛选：明确区分“当前源内收藏/历史”与“全局首页最近观看”，避免语义混淆。
- [x] **2.4 Phase 2 验收**
  - 新增 `nsgotest` 用例覆盖：切本地源出现文件树且无站内搜索、切带 `search+category` 插件源出现搜索与分类且无文件树、切无活跃源回到首页固定状态。
  - NSGo 界面回归核对 `1320x840` 与 `900x760` 下展开/收起态的对齐与无裁剪。

#### Phase 3：分层设置页重构（设置层）
> **涉及文件**：`src/app/ui.go`、`src/app/mcp_market.go`、`src/app/inspector.go`、`src/app/app_test.go`

- [x] **3.1 重构设置页顶层分页结构**
  - 分页调整为：`播放（全局）` / `当前源`（无活跃源时标题自动显示为 `媒体库`）/ `插件` / `MCP`。
  - 确保切源或回到首页时，已选分页状态合法且不产生空白页。
- [x] **3.2 实现按 `Capabilities` 动态拼装的「当前源」设置页**
  - `LocalSort` / `ImageGrouping` / `RecursiveScan`：仅本地文件夹、SMB、相册（按需裁剪递归开关）可见；修改立即持久化并刷新队列。
  - `SeriesRoots`：仅在本地短剧库或首页「媒体库」可见；包含添加/移除短剧根目录与重新扫描剧库。
  - `PluginParams`：在线插件源激活时，直接把该插件 `manifest.inputs` 渲染为标准 `ui.FormSection`（与右侧 `inspector` 共用同一份草稿与保存逻辑），附「应用并刷新」「置顶到首页」「清空预览缓存」操作。
  - `SMBConnection`：展示当前 SMB 主机与共享路径，提供「重新连接」与「断开并移除」操作。
  - `AppendItems`（相册/手选文件）：提供「继续添加照片/文件」快捷行。
- [x] **3.3 清理右侧栏与设置页冗余**
  - 精简 `inspectorHomeTab` 中与设置页重复的复杂表单，右侧栏聚焦“快速切换/置顶/参数微调”，完整管理留在「设置 → 当前源 / 插件」。
- [x] **3.4 Phase 3 验收**
  - 新增 `nsgotest` 用例：分别在本地目录、本地短剧、在线插件（含 `inputs`）、首页 4 种状态下打开设置页，断言对应专属分组准确出现且无关控件不渲染。

#### Phase 4：移动端（iOS / Android）原生一致化适配
> **涉及文件**：`src/app/ui.go`、`src/app/books_ui.go`、`src/app/series_ui.go`、`src/app/navigation_test.go`

- [x] **4.1 锁定底部 `ui.TabShell` 4 项固定骨架**
  - 校验 iOS（`UITabBar`）与 Android（Material 3 NavigationBar）在所有源切换场景下均保持 4 项稳定不变（`播放`、`探索`、`媒体源`、`设置`）。
- [x] **4.2 按源能力适配「探索」页（`NavPage`）**
  - **本地文件夹 / SMB**：顶部显示路径面包屑与「子目录」切换按钮（原生 Sheet 浏览目录树），主体展示瀑布流网格。
  - **本地短剧库**：主体直接展示剧集书架海报墙与续播入口，点击剧集进入选集/播放。
  - **在线插件源**：当支持 `RemoteSearch` 时展示原生搜索栏；当支持 `Categories` 时展示横向滚动分类胶囊栏；主体展示对应分类或搜索结果的瀑布流。
  - **系统相册**：顶栏操作按钮提供「追加相册照片」。
- [x] **4.3 适配移动端「设置」页**
  - 顶部动态插入「当前源」分组，遵循 NSGo `platforms.md` 规范（手机端首节不重复大标题，仅展示当前源生效的设置项）。
- [x] **4.4 Phase 4 验收**
  - 新增移动端（`IdiomPhone` / `OSIOS` & `OSAndroid`）`nsgotest` 回归用例，验证 4 项 Tab 恒定、不同源下「探索」页结构正确且点击内容可顺利切回「播放」Tab。

#### Phase 5：细节收尾与交互打磨
- [x] **5.1 快捷方式与键盘流闭环**
  - 桌面端为文件树补齐键盘导航（`↑/↓/←/→/Enter`）与 `⌘K` / `/` 快捷聚焦当前源搜索。
  - 更新「快捷键与手势指南」（`help` 面板）与 [README.md](file:///Users/mcx/Documents/OpenSpring/AcayFlower/README.md) 说明。
- [x] **5.2 状态记忆与边界场景回归**
  - 验证切源时旧源的搜索/分类/目录树状态能按源 key 轻量记忆（返回同一源恢复上次分类或目录，切新源不串状态）。
  - 验证断网、插件 `search` 超时、SMB 子目录无权限、空目录等异常态提示清晰且不崩溃。
- [ ] **5.3 iOS / macOS 打包与发布链检查**
  - `go tool nsgo test ./...` 全绿。
  - 本地验证 `ios` 通用 IPA 与 `macos_arm64` / `macos_x64` 打包。
  - 发布前确认上一版 Release Workflow 成功且资产完整，其他平台由 tag 触发的 Release Action 构建。

---

## 三、非发布门禁的实机与硬件专项验收

以下条目依赖真实设备、真实局域网 NAS 或特定音视频素材，不阻塞日常 tag 发布，按实际测试结果逐项勾选：

- [ ] 使用带可识别音轨的素材验证连续快速跳转无串音。
- [ ] Windows（x64）、Linux（x64）、Android（arm64）与 iOS / iPadOS 真机实机验收（含 v0.4.1 新应用图标、启动画面、iPad 分屏与横竖屏旋转）。
- [ ] iOS 真机签名构建（个人/企业证书或侧载安装后校验「文件」App 打开方式、本地网络权限弹窗与 ATS 播放）。
- [ ] 真机相册权限、撤销授权、云端原件下载和大相册增量枚举。
- [ ] 真实 NAS（SMB）的拖动跳转、断网重连、本地网络权限拒权恢复和多账户切换。
- [ ] 低内存设备与高码率 4K 素材长时间滚动，逐帧排查黑屏与内存压力回调（`cx.OnMemoryPressure`）。

---

## 四、历史开发验收记录

### 2026-12-14 首版窗口压测验收
在独立验证目录中使用 4 段合成竖屏视频、6 张图片和 1 个损坏文件。macOS 窗口测试覆盖空格、上下切换和左右翻图。持续播放时原生测试工具等待窗口静止超时，改用应用帧回调驱动方向操作并采集实际窗口。

第二轮共运行 1,850 次帧回调，其中 1,000 次连续调用上下键的处理逻辑。记录到 144 次实际展示项变化，241 个窗口样本中未发现中心区域黑屏。损坏视频保留之前画面，返回后成功播放。抽样仅覆盖本机和这些素材，未采集每个显示帧。分组、设置读写、目录导入、回环服务 Range 请求另行验证通过，Range 测试使用内存文件系统。

> Emby / Jellyfin 协议暂缓实现，仅通过 `src/source` 公开媒体源接口与方案 C 能力画像预留接入位置。

### 2026-12-15 方案 C 能力化界面与移动端性能验收

完成源能力画像、AFP 分类/站内搜索、桌面三段式侧栏、内联文件树、分层设置、固定四项移动导航、按源动态探索页、状态恢复与键盘流。cum.st 已对齐分类分页、关键词搜索、参数刷新和首页置顶。界面使用系统浅/深色外观与原生控件，应用表面和强调色仍为自定义调色板。

`go vet ./...`、`go test -count=1 ./...` 与 `go tool nsgo test ./...` 通过；NSGo 共 49 项通过、1 项 live network smoke 按环境跳过。移动顶部栏改为常驻轻量节点，播放/探索布局信号分离，并移除移动视频上的实时模糊。`macos_arm64` 与 `macos_x64` 的 0.5.0 DMG 已生成并通过镜像校验。本机 iOS 打包仅受 Xcode 缺少 iPhone Simulator runtime 阻塞，通用 IPA 由 v0.5.0 Release Action 作为发布门禁验证。
