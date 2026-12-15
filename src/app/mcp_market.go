package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mcxen/AGP/src/mcpsvc"
	"github.com/mcxen/AGP/src/plugin"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
)

// marketState holds live plugin marketplace browsing, custom source inputs, and publish/upload form state.
type marketState struct {
	cancel     context.CancelFunc
	request    uint64
	sourceURL  string
	fetched    time.Time
	showCustom bool
	limit      int
	loaded     bool
	loading    bool
	err        string
	repo       string
	items      []plugin.MarketWidget
	search     string
	typeFilter string

	// Custom market source form
	newName string
	newURL  string

	// Upload / publish form
	pubMarketID string
	pubID       string
	pubKind     string // "afplugin", "bar", or "js"
	pubName     string
	pubVersion  string
	pubAuthor   string
	pubDesc     string
	pubSource   string
	pubBusy     bool
	pubLastURL  string
}

// mcpRunner manages the embedded live HTTP MCP server (/mcp).
type mcpRunner struct {
	mu   sync.Mutex
	srv  *http.Server
	port string
	err  string
}

func (r *mcpRunner) status(m mcpSettings) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case r.srv != nil:
		return "正在监听端口 " + r.port
	case r.err != "":
		return "启动失败：" + r.err
	case !m.Enabled:
		return "已关闭"
	default:
		return "正在启动…"
	}
}

func (r *mcpRunner) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.srv != nil {
		_ = r.srv.Close()
		r.srv = nil
	}
}

func (client *app) bumpMarket() { client.marketRev.Update(func(v int) int { return v + 1 }) }
func (client *app) bumpMCP()    { client.mcpRev.Update(func(v int) int { return v + 1 }) }

// RunMCPStdio runs AcayFlower as a standalone stdio MCP server (--mcp-stdio).
func RunMCPStdio() {
	root, _ := os.UserConfigDir()
	configPath := filepath.Join(root, "AcayFlower", "library.json")
	prefs := readPreferences(configPath)
	mgr := plugin.NewManager(filepath.Join(filepath.Dir(configPath), "plugins"))

	listSources := func() []plugin.MarketSource {
		return mergeMarketSources(prefs.MarketSources)
	}
	srv := mcpsvc.Server{
		Plugins:       mgr,
		ReadOnly:      func() bool { return prefs.MCP.ReadOnly },
		MarketSources: listSources,
		AddMarket: func(name, rawURL string) (plugin.MarketSource, error) {
			added, list, err := appendCustomMarketSource(prefs.MarketSources, name, rawURL)
			if err != nil {
				return plugin.MarketSource{}, err
			}
			prefs.MarketSources = list
			_ = prefs.save(configPath)
			return added, nil
		},
		RemoveMarket: func(id string) error {
			prefs.MarketSources = slices.DeleteFunc(prefs.MarketSources, func(s plugin.MarketSource) bool { return s.ID == id })
			return prefs.save(configPath)
		},
	}
	if err := srv.Serve(os.Stdin, os.Stdout); err != nil {
		log.Printf("acayflower: mcp stdio: %v", err)
	}
}

func mergeMarketSources(custom []plugin.MarketSource) []plugin.MarketSource {
	out := plugin.DefaultMarketSources()
	seen := make(map[string]bool, len(out))
	for _, s := range out {
		seen[s.ID] = true
	}
	for _, s := range custom {
		if strings.TrimSpace(s.URL) == "" || seen[s.ID] {
			continue
		}
		seen[s.ID] = true
		out = append(out, s)
	}
	return out
}

func appendCustomMarketSource(existing []plugin.MarketSource, name, rawURL string) (plugin.MarketSource, []plugin.MarketSource, error) {
	name = strings.TrimSpace(name)
	rawURL = strings.TrimRight(strings.TrimSpace(rawURL), "/")
	if !plugin.IsWebURL(rawURL) {
		return plugin.MarketSource{}, existing, errors.New("请输入有效的 http:// 或 https:// 插件市场地址")
	}
	if name == "" {
		name = rawURL
	}
	id := fmt.Sprintf("custom-%d", time.Now().UnixNano()%1000000)
	entry := plugin.MarketSource{ID: id, Name: name, URL: rawURL}
	return entry, append(existing, entry), nil
}

func (client *app) marketSources() []plugin.MarketSource {
	return mergeMarketSources(client.prefs.MarketSources)
}

func (client *app) activeMarketSource() plugin.MarketSource {
	list := client.marketSources()
	for _, s := range list {
		if s.ID == client.prefs.ActiveMarket {
			return s
		}
	}
	return list[0]
}

func (client *app) addMarketSource(name, rawURL string) (plugin.MarketSource, error) {
	entry, updated, err := appendCustomMarketSource(client.prefs.MarketSources, name, rawURL)
	if err != nil {
		return plugin.MarketSource{}, err
	}
	client.prefs.MarketSources = updated
	client.prefs.ActiveMarket = entry.ID
	client.persist()
	client.market.newName = ""
	client.market.newURL = ""
	client.market.loaded = false
	client.bumpMarket()
	return entry, nil
}

func (client *app) removeMarketSource(id string) error {
	before := len(client.prefs.MarketSources)
	client.prefs.MarketSources = slices.DeleteFunc(client.prefs.MarketSources, func(s plugin.MarketSource) bool { return s.ID == id })
	if len(client.prefs.MarketSources) == before {
		return errors.New("内置默认市场源不可删除")
	}
	if client.prefs.ActiveMarket == id {
		client.prefs.ActiveMarket = ""
	}
	client.persist()
	client.market.loaded = false
	client.bumpMarket()
	return nil
}

func (client *app) loadMarket(force bool) {
	src := client.activeMarketSource()
	same := client.market.sourceURL == src.URL
	if same && !force && (client.market.loading || client.market.loaded && time.Since(client.market.fetched) < 5*time.Minute) {
		return
	}
	if client.market.cancel != nil {
		client.market.cancel()
	}
	client.market.request++
	request := client.market.request
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	client.market.cancel = cancel
	client.market.sourceURL = src.URL
	client.market.limit = 12
	if !same {
		client.market.items = nil
		client.market.repo = ""
	}
	client.market.loading = true
	client.market.loaded = false
	client.market.err = ""
	client.bumpMarket()

	go func() {
		defer cancel()
		if !same {
			if cached := client.cache.marketIndex(ctx, src.URL); len(cached.Widgets) > 0 {
				client.cx.Post(func() {
					if request == client.market.request && client.market.loading {
						client.market.items = cached.Widgets
						client.market.repo = cached.Repo
						client.bumpMarket()
					}
				})
			}
		}
		idx, err := plugin.NewMarketClient(src.URL).List(ctx)
		client.cx.Post(func() {
			if request != client.market.request {
				return
			}
			client.market.loading = false
			if err != nil {
				client.market.err = err.Error()
			} else {
				client.market.loaded = true
				client.market.fetched = time.Now()
				client.cache.async(func() { client.cache.saveMarketIndex(src.URL, idx) })
				client.market.err = ""
				client.market.repo = idx.Repo
				client.market.items = idx.Widgets
			}
			client.bumpMarket()
		})
	}()
}

func (client *app) installMarketWidget(w plugin.MarketWidget) {
	src := client.activeMarketSource()
	client.toast(ui.ToastInfo, "正在从市场安装…", w.Name)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		detail, err := plugin.NewMarketClient(src.URL).Get(ctx, w)
		if err != nil {
			client.cx.Post(func() {
				client.toast(ui.ToastError, "下载插件失败", err.Error())
			})
			return
		}
		fname := detail.Manifest.File
		if fname == "" {
			switch detail.Manifest.Kind {
			case "afplugin":
				fname = detail.Manifest.ID + ".afplugin"
			case "bar":
				fname = detail.Manifest.ID + ".bar"
			default:
				fname = detail.Manifest.ID + ".mjs"
			}
		}
		installed, err := client.plugins.SaveSource(fname, detail.Source, src.URL, detail.Manifest.Author)
		client.cx.Post(func() {
			if err != nil {
				client.toast(ui.ToastError, "安装插件失败", err.Error())
				return
			}
			client.bumpPlugins()
			client.bumpMarket()
			client.toast(ui.ToastSuccess, "插件已安装", installed.Name)
		})
	}()
}

func (client *app) preparePublishPlugin(pluginID string) {
	m, src, err := client.plugins.ReadSource(pluginID)
	if err != nil {
		client.toast(ui.ToastError, "读取插件源码失败", err.Error())
		return
	}
	client.market.pubID = m.ID
	client.market.pubName = m.Name
	client.market.pubVersion = m.Version
	if client.market.pubVersion == "" {
		client.market.pubVersion = "1.0.0"
	}
	client.market.pubAuthor = m.Author
	client.market.pubDesc = m.Description
	if m.IsAFP1() {
		client.market.pubKind = "afplugin"
	} else if m.Format == "bar" {
		client.market.pubKind = "bar"
	} else {
		client.market.pubKind = "js"
	}
	client.market.pubSource = src
	if client.market.pubMarketID == "" {
		for _, s := range client.marketSources() {
			if plugin.NewMarketClient(s.URL).CanPublish() {
				client.market.pubMarketID = s.ID
				break
			}
		}
	}
	client.bumpMarket()
	client.pluginTabSig.Set(2)
}

func (client *app) publishTargetSource() plugin.MarketSource {
	list := client.marketSources()
	for _, s := range list {
		if s.ID == client.market.pubMarketID {
			return s
		}
	}
	for _, s := range list {
		if plugin.NewMarketClient(s.URL).CanPublish() {
			return s
		}
	}
	return list[0]
}

func (client *app) publishPlugin() {
	if client.market.pubBusy {
		return
	}
	target := client.publishTargetSource()
	req := plugin.PublishRequest{
		ID:          strings.TrimSpace(client.market.pubID),
		Kind:        strings.TrimSpace(client.market.pubKind),
		Name:        strings.TrimSpace(client.market.pubName),
		Version:     strings.TrimSpace(client.market.pubVersion),
		Author:      strings.TrimSpace(client.market.pubAuthor),
		Category:    "media",
		Description: strings.TrimSpace(client.market.pubDesc),
		Source:      client.market.pubSource,
	}
	client.market.pubBusy = true
	client.bumpMarket()
	client.toast(ui.ToastInfo, "正在上传插件到市场…", target.Name)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := plugin.NewMarketClient(target.URL).Publish(ctx, req)
		client.cx.Post(func() {
			client.market.pubBusy = false
			if err != nil {
				client.bumpMarket()
				client.toast(ui.ToastError, "上传失败", err.Error())
				return
			}
			link := res.GitHubURL
			if link == "" {
				link = res.PRURL
			}
			if link == "" {
				link = res.CommitURL
			}
			client.market.pubLastURL = link
			client.market.loaded = false
			client.bumpMarket()
			msg := "已上传到 " + target.Name
			if link != "" {
				msg = link
			}
			client.toast(ui.ToastSuccess, "插件发布成功", msg)
		})
	}()
}

// applyMCP starts or stops the embedded HTTP MCP server to match client.prefs.MCP.
func (client *app) applyMCP() {
	r := &client.mcp
	r.stop()
	m := client.prefs.MCP

	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = ""
	if !m.Enabled {
		return
	}
	port := strconv.Itoa(m.portOrDefault())
	host := "127.0.0.1"
	if m.LAN {
		host = ""
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		r.err = err.Error()
		return
	}
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcpsvc.Server{
		Plugins:       client.plugins,
		ReadOnly:      func() bool { return client.prefs.MCP.ReadOnly },
		MarketSources: client.marketSources,
		AddMarket: func(name, rawURL string) (plugin.MarketSource, error) {
			done := make(chan struct{})
			var added plugin.MarketSource
			var err error
			client.cx.Post(func() {
				added, err = client.addMarketSource(name, rawURL)
				close(done)
			})
			<-done
			return added, err
		},
		RemoveMarket: func(id string) error {
			done := make(chan error, 1)
			client.cx.Post(func() {
				done <- client.removeMarketSource(id)
			})
			return <-done
		},
		OpenInPlayer: func(pluginID, creatorURL string) error {
			client.cx.Post(func() {
				client.openPlugin(pluginID, creatorURL)
			})
			return nil
		},
		OnPluginChange: func() {
			client.cx.Post(func() {
				client.plugins.Reload()
				client.bumpPlugins()
				client.bumpMarket()
			})
		},
	}.HTTPHandler(m.Key))
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("acayflower: mcp http: %v", err)
		}
	}()
	r.srv, r.port = srv, port
}

func (client *app) saveMCP(m mcpSettings) {
	if m.Enabled && strings.TrimSpace(m.Key) == "" {
		m.Key = mcpsvc.NewKey()
	}
	client.prefs.MCP = m
	client.persist()
	client.applyMCP()
	client.bumpMCP()
}

func mcpConnectURL(m mcpSettings) string {
	if u := strings.TrimSpace(m.PublicURL); u != "" {
		if !strings.HasSuffix(u, "/mcp") {
			u = strings.TrimRight(u, "/") + "/mcp"
		}
		return u
	}
	host := "127.0.0.1"
	if m.LAN {
		if ip := lanIPv4(); ip != "" {
			host = ip
		}
	}
	return fmt.Sprintf("http://%s:%d/mcp", host, m.portOrDefault())
}

func lanIPv4() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil && !ipnet.IP.IsLoopback() && !ipnet.IP.IsLinkLocalUnicast() {
			return ipnet.IP.String()
		}
	}
	return ""
}

func mcpMaskedKey(key string) string {
	if key == "" {
		return "无密钥（本地免认证）"
	}
	if len(key) <= 10 {
		return key
	}
	return key[:4] + "…" + key[len(key)-6:]
}

func mcpClaudeCommand(m mcpSettings) string {
	if m.Key == "" {
		return fmt.Sprintf("claude mcp add --transport http acayflower %s", mcpConnectURL(m))
	}
	return fmt.Sprintf("claude mcp add --transport http acayflower %s --header \"Authorization: Bearer %s\"", mcpConnectURL(m), m.Key)
}

func mcpHTTPConfig(m mcpSettings) string {
	if m.Key == "" {
		return fmt.Sprintf("{\n  \"mcpServers\": {\n    \"acayflower\": {\n      \"type\": \"http\",\n      \"url\": %q\n    }\n  }\n}", mcpConnectURL(m))
	}
	return fmt.Sprintf("{\n  \"mcpServers\": {\n    \"acayflower\": {\n      \"type\": \"http\",\n      \"url\": %q,\n      \"headers\": { \"Authorization\": %q }\n    }\n  }\n}", mcpConnectURL(m), "Bearer "+m.Key)
}

func mcpStdioConfig() string {
	exe, err := os.Executable()
	if err != nil {
		exe = "AcayFlower"
	}
	return fmt.Sprintf("{\n  \"mcpServers\": {\n    \"acayflower\": {\n      \"command\": %q,\n      \"args\": [\"--mcp-stdio\"]\n    }\n  }\n}", exe)
}

func mcpAIPrompt(m mcpSettings) string {
	var b strings.Builder
	b.WriteString("你可以通过 AcayFlower 的 MCP 服务器帮我开发、管理、测试和发布通用媒体插件（afp1 / .afplugin 及兼容的 idj-plugins / MoeJS）与自定义插件源。\n\n")
	fmt.Fprintf(&b, "服务器地址：%s\n", mcpConnectURL(m))
	b.WriteString("传输方式：HTTP POST JSON-RPC 2.0\n")
	if m.Key != "" {
		fmt.Fprintf(&b, "认证请求头：Authorization: Bearer %s\n", m.Key)
	}
	b.WriteString("\n可用工具：\n")
	for _, t := range mcpsvc.Tools() {
		fmt.Fprintf(&b, "- %s：%s\n", t.Name, t.Description)
	}
	b.WriteString("\n开发插件请先调用 plugin_guide 了解 afp1 通用媒体协议，写完后用 plugin_check 验证、plugin_save 写入本地、plugin_open 实播。\n")
	return b.String()
}

func (client *app) pluginsDialogBody() core.Node {
	tabs := ui.Tabs[int]{
		Label: "插件功能切换", Equal: true, Variant: ui.TabsSegmented, Size: ui.SizeSmall,
		Options: []ui.Option[int]{
			{Value: 0, Label: "已安装"},
			{Value: 1, Label: "插件市场"},
			{Value: 2, Label: "上传插件"},
		},
		Value: client.pluginTabSig.Get,
		OnChange: func(tab int) {
			client.pluginTabSig.Set(tab)
			if tab == 1 {
				client.loadMarket(false)
			}
		},
	}

	body := core.Dynamic(func(*core.Scope) core.Node {
		switch client.pluginTabSig.Get() {
		case 1:
			return client.pluginMarketTab()
		case 2:
			return client.pluginUploadTab()
		default:
			return client.pluginInstalledTab()
		}
	})

	return core.View{
		Style:    core.Style{Gap: 14},
		Children: []core.Node{tabs, body},
	}
}

func (client *app) pluginInstalledTab() core.Node {
	colors := ui.ColorsOf(client.cx)

	installBox := box(
		core.Style{Gap: 8},
		ui.Input{
			Placeholder:  "粘贴 .afplugin / .idjplugin / index.json / subscription.json / .mjs 的网址或本地路径",
			DefaultValue: client.pluginInstallInput,
			OnChange:     func(v string) { client.pluginInstallInput = v },
			Style:        core.Style{Height: core.Pt(36)},
		},
		box(
			core.Style{Direction: core.Row, Gap: 8},
			ui.Button{
				Text:    "安装插件",
				Icon:    lucide.Sparkles,
				Variant: ui.ButtonPrimary,
				Flex:    1,
				OnPress: func() { client.installPluginLocation(client.pluginInstallInput) },
			},
			ui.Button{
				Text:    "导入本地文件",
				Icon:    lucide.FolderOpen,
				Variant: ui.ButtonSecondary,
				OnPress: client.pickPluginFile,
			},
		),
	)

	listNode := core.Dynamic(func(*core.Scope) core.Node {
		_ = client.pluginRev.Get()
		installed := client.plugins.List()
		if len(installed) == 0 {
			return core.View{
				Style: core.Style{
					Padding:      core.Symmetric(18, 14),
					CornerRadius: 12,
					BorderWidth:  1,
					AlignItems:   core.AlignCenter,
					Gap:          8,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
				},
				Children: []core.Node{
					ui.Text("还没有安装插件", 13.5, ui.Semibold, colors.Text),
					core.Text{
						Content:   "从插件市场安装，或导入本地插件文件",
						Style:     core.Style{FontSize: 12, TextAlign: core.TextAlignCenter, LineHeight: 18},
						StyleFunc: ui.Colored(colors.Muted),
					},
					ui.Button{
						Text:    "去插件市场逛逛",
						Icon:    lucide.Sparkles,
						Variant: ui.ButtonSecondary,
						OnPress: func() {
							client.pluginTabSig.Set(1)
							client.loadMarket(false)
						},
					},
				},
			}
		}

		var cards []core.Node
		for _, item := range installed {
			p := item
			params := client.paramsForPlugin(p.ID)

			var cardRows []core.Node
			cardRows = append(cardRows, box(
				core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				ui.Icon(lucide.Sparkles, 15, colors.Accent),
				title(client.cx, p.Name, 14, colors.Text),
				box(fill),
				pillIcon(client.cx, "上传到插件市场", lucide.Plus, nil, colors.Accent, func() { client.preparePublishPlugin(p.ID) }),
				pillIcon(client.cx, "卸载插件", lucide.X, nil, colors.Muted, func() { client.removePlugin(p.ID) }),
			))
			if p.Description != "" {
				cardRows = append(cardRows, core.Text{
					Content:   p.Description,
					MaxLines:  2,
					Style:     core.Style{FontSize: 12, LineHeight: 17},
					StyleFunc: ui.Colored(colors.Muted),
				})
			}
			// Render customizable parameters defined by the plugin (or fallback search/URL input).
			specs := p.Inputs
			if len(specs) == 0 {
				specs = []plugin.InputSpec{p.DefaultInput()}
			}
			for _, sp := range specs {
				field := sp
				cardRows = append(cardRows, ui.Input{
					Placeholder:  field.Label,
					DefaultValue: params[field.Name],
					OnChange:     func(v string) { client.setPluginParamDraft(p.ID, field.Name, v) },
					Style:        core.Style{Height: core.Pt(34)},
				})
			}
			cardRows = append(cardRows,
				box(
					core.Style{Direction: core.Row, Gap: 8},
					ui.Button{
						Text:    "打开浏览",
						Icon:    lucide.Play,
						Variant: ui.ButtonPrimary,
						Flex:    1,
						OnPress: func() { client.openPluginWithParams(p.ID, client.paramsForPlugin(p.ID)) },
					},
					ui.Button{
						Text:    "置顶首页",
						Variant: ui.ButtonSecondary,
						OnPress: func() { client.pinHomePlugin(p.ID, client.paramsForPlugin(p.ID)) },
					},
				),
			)
			cards = append(cards, core.View{
				TestID: "plugin-card-" + p.ID,
				Style: core.Style{
					Padding:      core.All(12),
					CornerRadius: 12,
					BorderCurve:  core.BorderCurveContinuous,
					BorderWidth:  1,
					Gap:          8,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Raised(), BorderColor: colors.Border()}
				},
				Children: cardRows,
			})
		}
		return core.View{Style: core.Style{Gap: 10}, Children: cards}
	})

	return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{installBox, listNode}}
}

func (client *app) pluginMarketTab() core.Node {
	colors := ui.ColorsOf(client.cx)
	return core.Dynamic(func(*core.Scope) core.Node {
		_ = client.marketRev.Get()
		_ = client.pluginRev.Get()

		sources := client.marketSources()
		active := client.activeMarketSource()
		var srcOpts []ui.Option[string]
		for _, s := range sources {
			srcOpts = append(srcOpts, ui.Option[string]{Value: s.ID, Label: s.Name})
		}

		isCustom := false
		for _, cs := range client.prefs.MarketSources {
			if cs.ID == active.ID {
				isCustom = true
				break
			}
		}

		onMobile := mobile.IsAvailable(client.cx)
		sourceRow := box(
			core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			ui.Select[string]{
				Options: srcOpts,
				Value:   func() string { return active.ID },
				OnChange: func(id string) {
					client.prefs.ActiveMarket = id
					client.persist()
					client.market.loaded = false
					client.loadMarket(true)
				},
				Style: fill.Merge(core.Style{MinWidth: core.Pt(0)}),
			},
			pillIcon(client.cx, "刷新市场列表", lucide.RefreshCw, nil, colors.Text, func() { client.loadMarket(true) }),
			pillIcon(client.cx, "添加自定义插件源", lucide.Plus, nil, colors.Text, func() { client.market.showCustom = !client.market.showCustom; client.bumpMarket() }),
			core.Show{
				When: func() bool { return isCustom },
				Then: func(*core.Scope) core.Node {
					return pillIcon(client.cx, "删除当前自定义源", lucide.X, nil, colors.Muted, func() {
						if err := client.removeMarketSource(active.ID); err != nil {
							client.toast(ui.ToastWarning, "无法删除", err.Error())
						} else {
							client.loadMarket(true)
						}
					})
				},
			},
		)

		addMarketBtn := ui.Button{
			Text:    "添加",
			Variant: ui.ButtonSecondary,
			Style:   core.Style{FlexShrink: core.NoShrink},
			OnPress: func() {
				added, err := client.addMarketSource(client.market.newName, client.market.newURL)
				if err != nil {
					client.toast(ui.ToastError, "添加市场源失败", err.Error())
					return
				}
				client.toast(ui.ToastSuccess, "已添加自定义插件源", added.Name)
				client.loadMarket(true)
			},
		}
		var customAddFields []core.Node
		if onMobile {
			customAddFields = []core.Node{
				ui.Input{
					Placeholder:  "源名称",
					DefaultValue: client.market.newName,
					OnChange:     func(v string) { client.market.newName = v },
					Style:        core.Style{Height: core.Pt(36)},
				},
				box(
					core.Style{Direction: core.Row, Gap: 8},
					ui.Input{
						Placeholder:  "https://github.com/owner/repo 或 市场地址",
						DefaultValue: client.market.newURL,
						OnChange:     func(v string) { client.market.newURL = v },
						Style:        fill.Merge(core.Style{MinWidth: core.Pt(0), Height: core.Pt(36)}),
					},
					addMarketBtn,
				),
			}
		} else {
			customAddFields = []core.Node{
				box(
					core.Style{Direction: core.Row, Gap: 8},
					ui.Input{
						Placeholder:  "源名称",
						DefaultValue: client.market.newName,
						OnChange:     func(v string) { client.market.newName = v },
						Style:        core.Style{Width: core.Pt(130), Height: core.Pt(34)},
					},
					ui.Input{
						Placeholder:  "https://github.com/owner/repo 或 市场地址",
						DefaultValue: client.market.newURL,
						OnChange:     func(v string) { client.market.newURL = v },
						Style:        fill.Merge(core.Style{MinWidth: core.Pt(0), Height: core.Pt(34)}),
					},
					addMarketBtn,
				),
			}
		}
		customAddCard := core.View{
			Style: core.Style{
				Padding:      core.All(10),
				CornerRadius: 12,
				BorderWidth:  1,
				Gap:          8,
			},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
			},
			Children: append([]core.Node{
				ui.Text("添加自定义插件源（GitHub 仓库 / index.json / 开放市场网关）", 11.5, ui.Semibold, colors.Muted),
			}, customAddFields...),
		}

		searchBar := ui.Input{
			Placeholder:  "搜索市场插件名称、作者或简介…",
			DefaultValue: client.market.search,
			OnChange: func(v string) {
				client.market.search = v
				client.market.limit = 12
				client.bumpMarket()
			},
			Style: core.Style{Height: core.Pt(36)},
		}

		typeTabs := appSegmented(client.cx, "插件分类筛选", []ui.Option[string]{
			{Value: "", Label: "全部"},
			{Value: "video", Label: "视频"},
			{Value: "shortdrama", Label: "短剧"},
			{Value: "image", Label: "图片/漫画"},
		}, func() string { return client.market.typeFilter }, func(v string) {
			client.market.typeFilter = v
			client.market.limit = 12
			client.bumpMarket()
		}, true, true)

		var bodyNodes []core.Node
		bodyNodes = append(bodyNodes, sourceRow)
		if client.market.showCustom {
			bodyNodes = append(bodyNodes, customAddCard)
		}
		if len(client.market.items) > 0 && client.market.search == "" && client.market.typeFilter == "" {
			bodyNodes = append(bodyNodes, client.marketHighlights(active))
		}
		bodyNodes = append(bodyNodes, typeTabs, searchBar)
		if len(client.market.items) > 0 {
			if client.market.err != "" {
				bodyNodes = append(bodyNodes, ui.Text("更新失败，当前显示缓存列表", 11.5, ui.Medium, colors.Muted))
			} else if client.market.loading {
				bodyNodes = append(bodyNodes, ui.Text("正在后台刷新列表…", 11.5, ui.Medium, colors.Muted))
			}
		}

		switch {
		case client.market.loading && len(client.market.items) == 0:
			bodyNodes = append(bodyNodes, core.View{
				Style:    core.Style{Padding: core.All(24), AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{appSpinner(client.cx, "正在拉取插件市场", false), ui.Text("正在拉取 "+active.Name+"…", 12, ui.Regular, colors.Muted)},
			})
		case client.market.err != "" && len(client.market.items) == 0:
			bodyNodes = append(bodyNodes, core.View{
				Style: core.Style{Padding: core.All(14), CornerRadius: 12, BorderWidth: 1, Gap: 6},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
				},
				Children: []core.Node{
					ui.Text("拉取市场失败", 13, ui.Semibold, colors.Text),
					core.Text{Content: client.market.err, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(colors.Muted)},
				},
			})
		default:
			installedSet := map[string]bool{}
			for _, p := range client.plugins.List() {
				installedSet[p.ID] = true
			}
			q := strings.ToLower(strings.TrimSpace(client.market.search))
			tf := strings.ToLower(strings.TrimSpace(client.market.typeFilter))
			shown := 0
			for _, w := range client.market.items {
				item := w
				if tf != "" {
					wt := plugin.MediaType(item.Type, item.Category)
					if wt != tf {
						continue
					}
				}
				if q != "" {
					hay := strings.ToLower(item.ID + " " + item.Name + " " + item.Author + " " + item.Description + " " + item.Type)
					if !strings.Contains(hay, q) {
						continue
					}
				}
				shown++
				if shown > max(12, client.market.limit) {
					bodyNodes = append(bodyNodes, ui.Button{Text: "加载更多", Variant: ui.ButtonSecondary, OnPress: func() { client.market.limit = max(12, client.market.limit) + 12; client.bumpMarket() }})
					break
				}
				btnLabel := "安装"
				btnVar := ui.ButtonPrimary
				if installedSet[item.ID] {
					btnLabel = "更新"
					btnVar = ui.ButtonSecondary
				}
				var metaParts []string
				if item.Type != "" {
					metaParts = append(metaParts, item.Type)
				} else if item.Kind != "" {
					metaParts = append(metaParts, item.Kind)
				}
				if item.Adult {
					metaParts = append(metaParts, "18+")
				}
				if item.Version != "" {
					metaParts = append(metaParts, "v"+item.Version)
				}
				if item.Author != "" {
					metaParts = append(metaParts, item.Author)
				}
				meta := strings.Join(metaParts, " · ")
				bodyNodes = append(bodyNodes, core.View{
					TestID: "market-item-" + item.ID,
					Style: core.Style{
						Padding:      core.All(12),
						CornerRadius: 12,
						BorderCurve:  core.BorderCurveContinuous,
						BorderWidth:  1,
						Gap:          6,
					},
					StyleFunc: func() core.Style {
						return core.Style{Background: colors.Raised(), BorderColor: colors.Border()}
					},
					Children: []core.Node{
						box(
							core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
							client.marketIcon(active, item),
							title(client.cx, item.Name, 14, colors.Text),
							box(fill),
							ui.Button{
								Text:    btnLabel,
								Variant: btnVar,
								Style:   core.Style{FlexShrink: core.NoShrink},
								OnPress: func() { client.installMarketWidget(item) },
							},
						),
						core.Text{Content: meta, MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: ui.Colored(colors.Muted)},
						core.Show{
							When: func() bool { return item.Description != "" },
							Then: func(*core.Scope) core.Node {
								return core.Text{Content: item.Description, MaxLines: 2, Style: core.Style{FontSize: 12, LineHeight: 17}, StyleFunc: ui.Colored(colors.Muted)}
							},
						},
					},
				})
			}
			if shown == 0 {
				bodyNodes = append(bodyNodes, core.View{
					Style:    core.Style{Padding: core.All(18), AlignItems: core.AlignCenter},
					Children: []core.Node{ui.Text("当前市场源下没有匹配的插件", 12.5, ui.Regular, colors.Muted)},
				})
			}
		}

		return core.View{Style: core.Style{Gap: 10}, Children: bodyNodes}
	})
}

func (client *app) pluginUploadTab() core.Node {
	colors := ui.ColorsOf(client.cx)
	return core.Dynamic(func(*core.Scope) core.Node {
		_ = client.marketRev.Get()
		_ = client.pluginRev.Get()

		sources := client.marketSources()
		target := client.publishTargetSource()
		var srcOpts []ui.Option[string]
		for _, s := range sources {
			label := s.Name
			if !plugin.NewMarketClient(s.URL).CanPublish() {
				label += "（只读）"
			}
			srcOpts = append(srcOpts, ui.Option[string]{Value: s.ID, Label: label})
		}

		installed := client.plugins.List()
		var quickFill core.Node
		if len(installed) > 0 {
			var pOpts []ui.Option[string]
			pOpts = append(pOpts, ui.Option[string]{Value: "", Label: "从已安装插件一键填充…"})
			for _, p := range installed {
				pOpts = append(pOpts, ui.Option[string]{Value: p.ID, Label: p.Name})
			}
			quickFill = ui.Select[string]{
				Options: pOpts,
				Value:   func() string { return "" },
				OnChange: func(id string) {
					if id != "" {
						client.preparePublishPlugin(id)
					}
				},
				Style: core.Style{Width: core.Pct(100)},
			}
		}

		canPub := plugin.NewMarketClient(target.URL).CanPublish()
		kindVal := client.market.pubKind
		if kindVal == "" {
			kindVal = "afplugin"
		}

		onMobile := mobile.IsAvailable(client.cx)
		nodes := []core.Node{
			box(
				core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				ui.Text("目标市场", 12.5, ui.Medium, colors.Text),
				ui.Select[string]{
					Options: srcOpts,
					Value:   func() string { return target.ID },
					OnChange: func(id string) {
						client.market.pubMarketID = id
						client.bumpMarket()
					},
					Style: fill.Merge(core.Style{MinWidth: core.Pt(0)}),
				},
			),
		}
		if quickFill != nil {
			nodes = append(nodes, quickFill)
		}

		kindOpts := []ui.Option[string]{
			{Value: "afplugin", Label: "afp1 .afplugin"},
			{Value: "js", Label: "JS / MJS 脚本"},
			{Value: "bar", Label: "旧版 .bar"},
		}
		if onMobile {
			kindOpts = []ui.Option[string]{
				{Value: "afplugin", Label: "afplugin"},
				{Value: "js", Label: "JS / MJS"},
				{Value: "bar", Label: ".bar"},
			}
		}

		nodes = append(nodes,
			box(
				core.Style{Direction: core.Row, Gap: 8},
				ui.Input{
					Placeholder:  "插件 ID（如 cum-st）",
					DefaultValue: client.market.pubID,
					OnChange:     func(v string) { client.market.pubID = v },
					Style:        fill.Merge(core.Style{MinWidth: core.Pt(0), Height: core.Pt(36)}),
				},
				ui.Input{
					Placeholder:  "版本（如 1.0.0）",
					DefaultValue: client.market.pubVersion,
					OnChange:     func(v string) { client.market.pubVersion = v },
					Style:        core.Style{Width: core.Pt(104), Height: core.Pt(36)},
				},
			),
			box(
				core.Style{Direction: core.Row, Gap: 8},
				ui.Input{
					Placeholder:  "显示名称",
					DefaultValue: client.market.pubName,
					OnChange:     func(v string) { client.market.pubName = v },
					Style:        fill.Merge(core.Style{MinWidth: core.Pt(0), Height: core.Pt(36)}),
				},
				ui.Input{
					Placeholder:  "作者（可选）",
					DefaultValue: client.market.pubAuthor,
					OnChange:     func(v string) { client.market.pubAuthor = v },
					Style:        core.Style{Width: core.Pt(118), Height: core.Pt(36)},
				},
			),
			appSegmented(client.cx, "插件格式", kindOpts, func() string { return kindVal }, func(v string) {
				client.market.pubKind = v
				client.bumpMarket()
			}, true, onMobile),
			ui.Input{
				Placeholder:  "一句话简介",
				DefaultValue: client.market.pubDesc,
				OnChange:     func(v string) { client.market.pubDesc = v },
				Style:        core.Style{Height: core.Pt(36)},
			},
			ui.Input{
				Placeholder:  "粘贴 .afplugin JSON 或 JS 源码（或上方选择已安装插件自动填充）",
				DefaultValue: client.market.pubSource,
				OnChange:     func(v string) { client.market.pubSource = v },
				Style:        core.Style{Height: core.Pt(96)},
			},
			ui.Button{
				Text:     "上传发布到 " + target.Name,
				Icon:     lucide.Sparkles,
				Variant:  ui.ButtonPrimary,
				Disabled: func() bool { return !canPub || client.market.pubBusy },
				Style:    core.Style{Width: core.Pct(100)},
				OnPress:  client.publishPlugin,
			},
		)

		if client.market.pubLastURL != "" {
			nodes = append(nodes, box(
				core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				title(client.cx, "最新发布地址："+client.market.pubLastURL, 11.5, colors.Accent),
				box(fill),
				pillIcon(client.cx, "复制发布链接", lucide.Copy, nil, colors.Accent, func() {
					client.cx.SetClipboard(client.market.pubLastURL)
					client.toast(ui.ToastSuccess, "已复制发布链接", client.market.pubLastURL)
				}),
			))
		}
		return core.View{Style: core.Style{Gap: 10}, Children: nodes}
	})
}

func (client *app) pluginMCPTab() core.Node {
	colors := ui.ColorsOf(client.cx)
	return core.Dynamic(func(*core.Scope) core.Node {
		_ = client.mcpRev.Get()
		m := client.prefs.MCP
		if client.mcpPortInput == "" {
			client.mcpPortInput = strconv.Itoa(m.portOrDefault())
			client.mcpPublicInput = m.PublicURL
		}

		copyAction := func(label, text string) core.Node {
			return ui.Button{
				Text:    label,
				Icon:    lucide.Copy,
				Variant: ui.ButtonSecondary,
				Flex:    1,
				OnPress: func() {
					client.cx.SetClipboard(text)
					client.toast(ui.ToastSuccess, "已复制到剪贴板", label)
				},
			}
		}

		statusSection := ui.FormSection{
			Title: "MCP 服务器（" + client.mcp.status(m) + "）",
			Children: []core.Node{
				ui.FormRow{
					Title: "开启 HTTP MCP 服务器",
					Control: ui.Switch{
						Label:   "开启 HTTP MCP 服务器",
						Checked: func() bool { return client.prefs.MCP.Enabled },
						OnChange: func(v bool) {
							next := client.prefs.MCP
							next.Enabled = v
							client.saveMCP(next)
						},
					},
				},
				ui.FormRow{
					Title: "允许局域网设备连接",
					Control: ui.Switch{
						Label:   "允许局域网设备连接",
						Checked: func() bool { return client.prefs.MCP.LAN },
						OnChange: func(v bool) {
							next := client.prefs.MCP
							next.LAN = v
							client.saveMCP(next)
						},
					},
				},
				ui.FormRow{
					Title: "只读模式（禁止写入与上传）",
					Control: ui.Switch{
						Label:   "只读模式",
						Checked: func() bool { return client.prefs.MCP.ReadOnly },
						OnChange: func(v bool) {
							next := client.prefs.MCP
							next.ReadOnly = v
							client.saveMCP(next)
						},
					},
				},
			},
		}

		onMobile := mobile.IsAvailable(client.cx)
		applyMCPBtn := ui.Button{
			Text:    "应用",
			Variant: ui.ButtonSecondary,
			Style:   core.Style{FlexShrink: core.NoShrink},
			OnPress: func() {
				next := client.prefs.MCP
				if p, err := strconv.Atoi(strings.TrimSpace(client.mcpPortInput)); err == nil && p >= 1024 && p <= 65535 {
					next.Port = p
				}
				next.PublicURL = strings.TrimSpace(client.mcpPublicInput)
				client.saveMCP(next)
				client.toast(ui.ToastSuccess, "MCP 配置已更新", mcpConnectURL(next))
			},
		}
		var mcpConfigFields []core.Node
		if onMobile {
			applyMCPBtn.Text = "应用配置"
			applyMCPBtn.Style = core.Style{Width: core.Pct(100)}
			mcpConfigFields = []core.Node{
				box(
					core.Style{Direction: core.Row, Gap: 8},
					ui.Input{
						Placeholder:  "端口（19830）",
						DefaultValue: client.mcpPortInput,
						OnChange:     func(v string) { client.mcpPortInput = v },
						Style:        core.Style{Width: core.Pt(104), Height: core.Pt(36)},
					},
					ui.Input{
						Placeholder:  "公网反代地址（可选）",
						DefaultValue: client.mcpPublicInput,
						OnChange:     func(v string) { client.mcpPublicInput = v },
						Style:        fill.Merge(core.Style{MinWidth: core.Pt(0), Height: core.Pt(36)}),
					},
				),
				applyMCPBtn,
			}
		} else {
			mcpConfigFields = []core.Node{
				box(
					core.Style{Direction: core.Row, Gap: 8},
					ui.Input{
						Placeholder:  "端口（默认 19830）",
						DefaultValue: client.mcpPortInput,
						OnChange:     func(v string) { client.mcpPortInput = v },
						Style:        core.Style{Width: core.Pt(130), Height: core.Pt(34)},
					},
					ui.Input{
						Placeholder:  "公网反代地址（可选）",
						DefaultValue: client.mcpPublicInput,
						OnChange:     func(v string) { client.mcpPublicInput = v },
						Style:        fill.Merge(core.Style{MinWidth: core.Pt(0), Height: core.Pt(34)}),
					},
					applyMCPBtn,
				),
			}
		}

		endpointBox := core.View{
			Style: core.Style{
				Padding:      core.All(12),
				CornerRadius: 12,
				BorderWidth:  1,
				Gap:          8,
			},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
			},
			Children: append([]core.Node{
				core.Text{
					Content:       "端点地址：" + mcpConnectURL(m),
					MaxLines:      1,
					EllipsizeMode: core.EllipsizeMiddle,
					Style:         core.Style{FontSize: 12, FontWeight: ui.Semibold, MinWidth: core.Pt(0)},
					StyleFunc:     ui.Colored(colors.Text),
				},
				box(
					core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					core.Text{
						Content:       "Bearer 密钥：" + mcpMaskedKey(m.Key),
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeMiddle,
						Style:         core.Style{FontSize: 11.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						StyleFunc:     ui.Colored(colors.Muted),
					},
					ui.Button{
						Text:    "重置密钥",
						Variant: ui.ButtonSecondary,
						Style:   core.Style{FlexShrink: core.NoShrink},
						OnPress: func() {
							next := client.prefs.MCP
							next.Key = mcpsvc.NewKey()
							client.saveMCP(next)
							client.toast(ui.ToastSuccess, "已重置 MCP 密钥", mcpMaskedKey(next.Key))
						},
					},
				),
			}, mcpConfigFields...),
		}

		promptLabel, claudeLabel, httpLabel, stdioLabel := "复制 AI 完整提示词", "复制 Claude 命令", "复制 HTTP JSON", "复制 Stdio JSON"
		if onMobile {
			promptLabel, claudeLabel, httpLabel, stdioLabel = "AI 提示词", "Claude 命令", "HTTP JSON", "Stdio JSON"
		}
		copyGrid := box(
			core.Style{Gap: 8},
			ui.Text("复制配置到 AI 助手", 12, ui.Medium, colors.Muted),
			box(
				core.Style{Direction: core.Row, Gap: 8},
				copyAction(promptLabel, mcpAIPrompt(m)),
				copyAction(claudeLabel, mcpClaudeCommand(m)),
			),
			box(
				core.Style{Direction: core.Row, Gap: 8},
				copyAction(httpLabel, mcpHTTPConfig(m)),
				copyAction(stdioLabel, mcpStdioConfig()),
			),
		)

		return core.View{
			Style:    core.Style{Gap: 12},
			Children: []core.Node{statusSection, endpointBox, copyGrid},
		}
	})
}
