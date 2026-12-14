// Package mcpsvc implements AcayFlower's built-in Model Context Protocol (MCP) server.
// Modeled after ScriptBoard's mcpsvc, it speaks JSON-RPC 2.0 over both stdio (--mcp-stdio)
// and HTTP (/mcp) so AI assistants and external tools can manage plugins, custom market sources,
// uploads, and live playback.
package mcpsvc

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mcxen/AGP/src/plugin"
)

const protocolVersion = "2024-11-05"

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Tool describes one MCP tool entry.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// Server serves AcayFlower's MCP tools over a plugin manager and optional live app hooks.
type Server struct {
	Plugins        *plugin.Manager
	ReadOnly       func() bool
	MarketSources  func() []plugin.MarketSource
	AddMarket      func(name, url string) (plugin.MarketSource, error)
	RemoveMarket   func(id string) error
	OpenInPlayer   func(pluginID, creatorURL string) error
	OnPluginChange func()
}

func (s Server) readOnly() bool { return s.ReadOnly != nil && s.ReadOnly() }

func (s Server) notifyChange() {
	if s.OnPluginChange != nil {
		s.OnPluginChange()
	}
}

func (s Server) sources() []plugin.MarketSource {
	if s.MarketSources != nil {
		if list := s.MarketSources(); len(list) > 0 {
			return list
		}
	}
	return plugin.DefaultMarketSources()
}

func (s Server) resolveMarketURL(sourceOrURL string) string {
	raw := strings.TrimSpace(sourceOrURL)
	if raw == "" {
		list := s.sources()
		if len(list) > 0 {
			return list[0].URL
		}
		return plugin.DefaultMoeJSMarketURL
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return raw
	}
	for _, src := range s.sources() {
		if strings.EqualFold(src.ID, raw) || strings.EqualFold(src.Name, raw) {
			return src.URL
		}
	}
	return raw
}

// NewKey generates a bearer token for the embedded HTTP MCP server ("afk-" + 40 hex chars).
func NewKey() string {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Sprintf("afk-%040x", time.Now().UnixNano())
	}
	return "afk-" + hex.EncodeToString(raw)
}

// Serve runs line-delimited JSON-RPC over stdio (--mcp-stdio).
func (s Server) Serve(in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if reply := s.Handle([]byte(line)); reply != nil {
			if _, err := out.Write(append(reply, '\n')); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

// Handle answers a single JSON-RPC message.
func (s Server) Handle(msg []byte) []byte {
	return s.HandleContext(context.Background(), msg)
}

// HandleContext answers a single JSON-RPC message with cancellation support.
func (s Server) HandleContext(ctx context.Context, msg []byte) []byte {
	if ctx == nil {
		ctx = context.Background()
	}
	var req request
	if err := json.Unmarshal(msg, &req); err != nil {
		return mustJSON(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "bad JSON"}})
	}
	result, rerr := s.handleCtx(ctx, req)
	if len(req.ID) == 0 {
		return nil
	}
	resp := response{JSONRPC: "2.0", ID: req.ID}
	if rerr != nil {
		resp.Error = rerr
	} else {
		resp.Result = result
	}
	return mustJSON(resp)
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// HTTPHandler serves MCP JSON-RPC over HTTP POST at /mcp.
// If key is non-empty, requires "Authorization: Bearer <key>".
func (s Server) HTTPHandler(key string) http.Handler {
	want := []byte("Bearer " + key)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if key != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="acayflower"`)
			http.Error(w, "unauthorized: send Authorization: Bearer <key>", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "POST a JSON-RPC message", http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reply := s.HandleContext(r.Context(), body)
		if reply == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(reply)
	})
}

func (s Server) handleCtx(ctx context.Context, req request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "acayflower", "version": "0.1.0"},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": Tools()}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{-32602, "bad params"}
		}
		text, err := s.callCtx(ctx, p.Name, p.Arguments)
		if err != nil {
			return map[string]any{
				"content": []map[string]any{{"type": "text", "text": err.Error()}},
				"isError": true,
			}, nil
		}
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		}, nil
	}
	if strings.HasPrefix(req.Method, "notifications/") {
		return nil, nil
	}
	return nil, &rpcError{-32601, fmt.Sprintf("method %q is not supported", req.Method)}
}

// Tools returns the full list of AcayFlower MCP tools.
func Tools() []Tool {
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	obj := func(props map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "properties": props, "required": required}
	}
	return []Tool{
		{
			Name:        "plugin_guide",
			Description: "Read this first. Reference for authoring AcayFlower / MoeJS media plugins (.bar, .mjs, .js, .ts) and marketplace publishing.",
			InputSchema: obj(map[string]any{}),
		},
		{
			Name:        "plugin_list",
			Description: "List all installed MoeJS media plugins in AcayFlower.",
			InputSchema: obj(map[string]any{}),
		},
		{
			Name:        "plugin_get",
			Description: "Read one installed plugin's manifest and full source code.",
			InputSchema: obj(map[string]any{"id": str("installed plugin id")}, "id"),
		},
		{
			Name:        "plugin_check",
			Description: "Validate and compile a .bar / .mjs / .ts plugin without saving; optionally test-run parseCreatorPage or parseArticlePage on sample HTML.",
			InputSchema: obj(map[string]any{
				"filename":     str("optional filename such as demo.bar or demo.mjs"),
				"source":       str("plugin source code"),
				"creator_html": str("optional sample creator HTML to test parseCreatorPage"),
				"article_html": str("optional sample article HTML to test parseArticlePage"),
				"base_url":     str("optional base URL for sample HTML tests"),
			}, "source"),
		},
		{
			Name:        "plugin_save",
			Description: "Create or update a local MoeJS media plugin from raw .bar / .mjs / .ts source code.",
			InputSchema: obj(map[string]any{
				"filename": str("filename with extension (.bar, .mjs, .js, or .ts)"),
				"source":   str("full plugin source code"),
				"author":   str("optional author name"),
			}, "source"),
		},
		{
			Name:        "plugin_install",
			Description: "Install a plugin (.bar / .mjs / .ts) or index (index.json / sources.json) from a URL or local file path.",
			InputSchema: obj(map[string]any{"location": str("HTTP(S) URL or local file path")}, "location"),
		},
		{
			Name:        "plugin_delete",
			Description: "Uninstall a local plugin by ID.",
			InputSchema: obj(map[string]any{"id": str("installed plugin id")}, "id"),
		},
		{
			Name:        "plugin_open",
			Description: "Open an installed plugin directly in the running AcayFlower player against a creator/feed URL.",
			InputSchema: obj(map[string]any{
				"id":          str("installed plugin id"),
				"creator_url": str("optional creator/feed URL (defaults to the plugin's default input)"),
			}, "id"),
		},
		{
			Name:        "market_sources_list",
			Description: "List configured plugin marketplace sources (built-in and user custom sources).",
			InputSchema: obj(map[string]any{}),
		},
		{
			Name:        "market_source_add",
			Description: "Add a custom plugin marketplace source (GitHub repo URL, raw index.json URL, or ScriptBoard-compatible market gateway URL).",
			InputSchema: obj(map[string]any{
				"name": str("display name for the custom source"),
				"url":  str("source URL (e.g. https://github.com/owner/repo, https://example.com/index.json, or https://market.example.com)"),
			}, "name", "url"),
		},
		{
			Name:        "market_source_remove",
			Description: "Remove a custom plugin marketplace source by ID.",
			InputSchema: obj(map[string]any{"id": str("market source id")}, "id"),
		},
		{
			Name:        "market_browse",
			Description: "Browse or search plugins from a marketplace source.",
			InputSchema: obj(map[string]any{
				"source": str("market source ID, name, or direct URL (optional, defaults to first configured source)"),
				"query":  str("optional search keyword"),
			}),
		},
		{
			Name:        "market_install",
			Description: "Download and install a plugin by ID from a marketplace source.",
			InputSchema: obj(map[string]any{
				"source": str("market source ID, name, or direct URL (optional)"),
				"id":     str("plugin widget id in the marketplace"),
			}, "id"),
		},
		{
			Name:        "market_publish",
			Description: "Upload/publish an installed plugin (or custom source) to a ScriptBoard-compatible open market gateway via POST /api/market/publish.",
			InputSchema: obj(map[string]any{
				"source":      str("target market gateway ID, name, or URL (defaults to ScriptBoard open market)"),
				"plugin_id":   str("optional installed plugin ID to upload directly"),
				"id":          str("plugin id (when uploading custom source)"),
				"kind":        str("bar or js"),
				"name":        str("display name"),
				"version":     str("version string such as 1.0.0"),
				"author":      str("author handle"),
				"category":    str("category such as media"),
				"description": str("short description"),
				"code":        str("raw source code (optional when plugin_id is given)"),
			}),
		},
	}
}

func (s Server) callCtx(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	switch name {
	case "plugin_save", "plugin_install", "plugin_delete", "plugin_open",
		"market_source_add", "market_source_remove", "market_install", "market_publish":
		if s.readOnly() {
			return "", fmt.Errorf("MCP 服务器当前为只读模式，不允许执行 %s", name)
		}
	}

	var args map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("参数格式不是合法 JSON 对象: %w", err)
		}
	}
	str := func(k string) string {
		v, _ := args[k].(string)
		return strings.TrimSpace(v)
	}

	switch name {
	case "plugin_guide":
		return pluginGuideText, nil

	case "plugin_list":
		if s.Plugins == nil {
			return "[]", nil
		}
		b, _ := json.MarshalIndent(s.Plugins.List(), "", "  ")
		return string(b), nil

	case "plugin_get":
		if s.Plugins == nil {
			return "", errors.New("插件管理器未初始化")
		}
		m, src, err := s.Plugins.ReadSource(str("id"))
		if err != nil {
			return "", err
		}
		mb, _ := json.MarshalIndent(m, "", "  ")
		return string(mb) + "\n\n---\n" + src, nil

	case "plugin_check":
		src := str("source")
		if src == "" {
			return "", errors.New("缺少 source 参数")
		}
		fname := str("filename")
		var m *plugin.Manifest
		var script string
		var err error
		if strings.HasSuffix(strings.ToLower(fname), ".bar") || strings.HasPrefix(src, "<bar") {
			m, script, err = plugin.ParseBar([]byte(src))
		} else {
			if fname == "" {
				fname = "check.mjs"
			}
			m, script, err = plugin.ParseScriptMeta(fname, []byte(src))
		}
		if err != nil {
			return "", err
		}
		rt, err := plugin.NewRuntime(script)
		if err != nil {
			return "", err
		}
		report := map[string]any{"ok": true, "manifest": m}
		baseURL := str("base_url")
		if baseURL == "" {
			baseURL = m.DefaultInput().Default
		}
		if baseURL == "" {
			baseURL = "https://example.com/"
		}
		if ch := str("creator_html"); ch != "" {
			groups, err := rt.ParseCreatorPage(ctx, ch, baseURL)
			if err != nil {
				return "", err
			}
			report["creator_groups"] = groups
		}
		if ah := str("article_html"); ah != "" {
			page, err := rt.ParseArticlePage(ctx, ah, baseURL)
			if err != nil {
				return "", err
			}
			report["article_page"] = page
		}
		b, _ := json.MarshalIndent(report, "", "  ")
		return string(b), nil

	case "plugin_save":
		if s.Plugins == nil {
			return "", errors.New("插件管理器未初始化")
		}
		m, err := s.Plugins.SaveSource(str("filename"), str("source"), "mcp://local", str("author"))
		if err != nil {
			return "", err
		}
		s.notifyChange()
		b, _ := json.MarshalIndent(m, "", "  ")
		return string(b), nil

	case "plugin_install":
		if s.Plugins == nil {
			return "", errors.New("插件管理器未初始化")
		}
		installed, err := s.Plugins.InstallLocation(ctx, str("location"), true)
		if err != nil {
			return "", err
		}
		s.notifyChange()
		b, _ := json.MarshalIndent(installed, "", "  ")
		return string(b), nil

	case "plugin_delete":
		if s.Plugins == nil {
			return "", errors.New("插件管理器未初始化")
		}
		if err := s.Plugins.Remove(str("id")); err != nil {
			return "", err
		}
		s.notifyChange()
		return fmt.Sprintf("已卸载插件 %s", str("id")), nil

	case "plugin_open":
		if s.OpenInPlayer == nil {
			return "", errors.New("当前为独立 stdio 模式，未连接到运行中的播放器窗口")
		}
		if err := s.OpenInPlayer(str("id"), str("creator_url")); err != nil {
			return "", err
		}
		return fmt.Sprintf("已在 AcayFlower 中打开插件 %s", str("id")), nil

	case "market_sources_list":
		b, _ := json.MarshalIndent(s.sources(), "", "  ")
		return string(b), nil

	case "market_source_add":
		if s.AddMarket == nil {
			return "", errors.New("当前模式不支持持久化自定义市场源")
		}
		added, err := s.AddMarket(str("name"), str("url"))
		if err != nil {
			return "", err
		}
		s.notifyChange()
		b, _ := json.MarshalIndent(added, "", "  ")
		return string(b), nil

	case "market_source_remove":
		if s.RemoveMarket == nil {
			return "", errors.New("当前模式不支持删除自定义市场源")
		}
		if err := s.RemoveMarket(str("id")); err != nil {
			return "", err
		}
		s.notifyChange()
		return fmt.Sprintf("已移除市场源 %s", str("id")), nil

	case "market_browse":
		baseURL := s.resolveMarketURL(str("source"))
		client := plugin.NewMarketClient(baseURL)
		idx, err := client.List(ctx)
		if err != nil {
			return "", err
		}
		q := strings.ToLower(str("query"))
		if q != "" {
			var filtered []plugin.MarketWidget
			for _, w := range idx.Widgets {
				hay := strings.ToLower(w.ID + " " + w.Name + " " + w.Author + " " + w.Description + " " + w.Category)
				if strings.Contains(hay, q) {
					filtered = append(filtered, w)
				}
			}
			idx.Widgets = filtered
		}
		b, _ := json.MarshalIndent(idx, "", "  ")
		return string(b), nil

	case "market_install":
		if s.Plugins == nil {
			return "", errors.New("插件管理器未初始化")
		}
		baseURL := s.resolveMarketURL(str("source"))
		client := plugin.NewMarketClient(baseURL)
		idx, err := client.List(ctx)
		if err != nil {
			return "", err
		}
		wantID := str("id")
		var target *plugin.MarketWidget
		for i := range idx.Widgets {
			if idx.Widgets[i].ID == wantID {
				target = &idx.Widgets[i]
				break
			}
		}
		if target == nil {
			return "", fmt.Errorf("市场 %s 中未找到插件 %q", baseURL, wantID)
		}
		detail, err := client.Get(ctx, *target)
		if err != nil {
			return "", err
		}
		fname := detail.Manifest.File
		if fname == "" {
			if detail.Manifest.Kind == "bar" {
				fname = detail.Manifest.ID + ".bar"
			} else {
				fname = detail.Manifest.ID + ".mjs"
			}
		}
		m, err := s.Plugins.SaveSource(fname, detail.Source, baseURL, detail.Manifest.Author)
		if err != nil {
			return "", err
		}
		s.notifyChange()
		b, _ := json.MarshalIndent(m, "", "  ")
		return string(b), nil

	case "market_publish":
		targetURL := str("source")
		if targetURL == "" {
			targetURL = plugin.DefaultScriptBoardMarketURL
		} else {
			targetURL = s.resolveMarketURL(targetURL)
		}
		req := plugin.PublishRequest{
			ID:          str("id"),
			Kind:        str("kind"),
			Name:        str("name"),
			Version:     str("version"),
			Author:      str("author"),
			Category:    str("category"),
			Description: str("description"),
			Source:      str("code"),
		}
		if pid := str("plugin_id"); pid != "" && s.Plugins != nil {
			m, src, err := s.Plugins.ReadSource(pid)
			if err != nil {
				return "", err
			}
			if req.ID == "" {
				req.ID = m.ID
			}
			if req.Name == "" {
				req.Name = m.Name
			}
			if req.Version == "" {
				req.Version = m.Version
			}
			if req.Author == "" {
				req.Author = m.Author
			}
			if req.Description == "" {
				req.Description = m.Description
			}
			if req.Kind == "" {
				if m.Format == "bar" {
					req.Kind = "bar"
				} else {
					req.Kind = "js"
				}
			}
			if req.Source == "" {
				req.Source = src
			}
		}
		res, err := plugin.NewMarketClient(targetURL).Publish(ctx, req)
		if err != nil {
			return "", err
		}
		b, _ := json.MarshalIndent(res, "", "  ")
		return string(b), nil

	default:
		return "", fmt.Errorf("未知工具: %s", name)
	}
}

const pluginGuideText = `# AcayFlower MoeJS 媒体插件开发指南

AcayFlower 支持标准 MoeJS 媒体组插件（.bar XML 或 .mjs / .js / .ts 脚本），运行在内置纯 Go JS 引擎中。

## 必须导出的两个纯函数
1. parseCreatorPage(html, baseURL) -> [{ id, url, cover, content }]
   将创作者/列表页 HTML 解析为多个媒体组（上下切换）。
2. parseArticlePage(html, pageURL) -> { media: [{ type: "image"|"video", url, poster, role }], content: [] }
   将单篇帖子/详情页 HTML 解析为组内有序媒体列表（左右切换，底部显示 N 条横线进度）。

## .bar 插件模板示例
<bar protocol-version="0" version="1.0.0" id="my-media-source" title="我的媒体源" category="media" description="自定义媒体组插件">
  <permissions>
    <network origin="https://example.com" />
  </permissions>
  <inputs>
    <input name="creator_url" type="text" label="页面地址" default="https://example.com/u/1" required="true" />
  </inputs>
  <script><![CDATA[
    function parseCreatorPage(html, baseURL) { return []; }
    function parseArticlePage(html, pageURL) { return { media: [], content: [] }; }
  ]]></script>
</bar>

## 推荐工作流
1. 写好脚本后先调 plugin_check（可传 sample creator_html / article_html 实测）。
2. 调 plugin_save 保存到本地插件目录（AcayFlower 实时生效）。
3. 调 plugin_open 直接在播放器里打开验证。
4. 需要分享给他人时，调 market_publish 一键上传到开放插件市场。`
