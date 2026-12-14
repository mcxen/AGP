// Package mcpsvc implements AcayFlower's built-in Model Context Protocol (MCP) server.
// It speaks JSON-RPC 2.0 over both stdio (--mcp-stdio) and HTTP (/mcp) so AI assistants
// and external tools can manage universal afp1 media plugins, custom market sources,
// idj-plugins conversions, uploads, and live playback.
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
		return plugin.DefaultAFPMarketURL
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
			Description: "Read this first. Reference for authoring AcayFlower universal media plugins (afp1 .afplugin), converting idj-plugins, and marketplace publishing.",
			InputSchema: obj(map[string]any{}),
		},
		{
			Name:        "plugin_list",
			Description: "List all installed media plugins (afp1 and legacy moejs) in AcayFlower.",
			InputSchema: obj(map[string]any{}),
		},
		{
			Name:        "plugin_get",
			Description: "Read one installed plugin's manifest and full source/package payload.",
			InputSchema: obj(map[string]any{"id": str("installed plugin id")}, "id"),
		},
		{
			Name:        "plugin_check",
			Description: "Validate and compile an afp1 (.afplugin / .idjplugin / JS) or legacy MoeJS plugin without saving.",
			InputSchema: obj(map[string]any{
				"filename":     str("optional filename such as demo.afplugin, demo.idjplugin, or demo.mjs"),
				"source":       str("plugin JSON package or JS source code"),
				"creator_html": str("optional sample HTML for legacy MoeJS parseCreatorPage test"),
				"article_html": str("optional sample HTML for legacy MoeJS parseArticlePage test"),
				"base_url":     str("optional base URL for sample HTML tests"),
			}, "source"),
		},
		{
			Name:        "plugin_save",
			Description: "Create or update a local media plugin from raw .afplugin / .idjplugin / .mjs / .js / .ts source.",
			InputSchema: obj(map[string]any{
				"filename": str("filename with extension (.afplugin, .idjplugin, .mjs, .js, or .ts)"),
				"source":   str("full plugin package JSON or JS source code"),
				"author":   str("optional author name"),
			}, "source"),
		},
		{
			Name:        "plugin_install",
			Description: "Install a plugin (.afplugin / .idjplugin / .mjs / .ts) or index (index.json / subscription.json) from a URL or local file path.",
			InputSchema: obj(map[string]any{"location": str("HTTP(S) URL or local file path")}, "location"),
		},
		{
			Name:        "plugin_convert_idj",
			Description: "Convert a single .idjplugin JSON payload into AcayFlower's universal afp1 (.afplugin) format.",
			InputSchema: obj(map[string]any{
				"source": str("raw .idjplugin JSON content"),
			}, "source"),
		},
		{
			Name:        "plugin_delete",
			Description: "Uninstall a local plugin by ID.",
			InputSchema: obj(map[string]any{"id": str("installed plugin id")}, "id"),
		},
		{
			Name:        "plugin_open",
			Description: "Open an installed plugin directly in the running AcayFlower player (pass optional search keyword or creator URL).",
			InputSchema: obj(map[string]any{
				"id":          str("installed plugin id"),
				"query":       str("optional search keyword or creator URL (leave empty to open home feed)"),
				"creator_url": str("alias for query"),
			}, "id"),
		},
		{
			Name:        "market_sources_list",
			Description: "List configured plugin marketplace sources (built-in afp1/idj sources and user custom sources).",
			InputSchema: obj(map[string]any{}),
		},
		{
			Name:        "market_source_add",
			Description: "Add a custom plugin marketplace source (afp1 index.json, idj subscription.json, GitHub repo URL, or open plugin gateway URL).",
			InputSchema: obj(map[string]any{
				"name": str("display name for the custom source"),
				"url":  str("source URL (e.g. https://example.com/index.json, https://github.com/owner/repo, or https://gateway.example.com)"),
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
				"type":   str("optional type filter: video, shortdrama, comic, feed"),
			}),
		},
		{
			Name:        "market_install",
			Description: "Download and install a plugin by ID from a marketplace source (auto-converts .idjplugin to afp1).",
			InputSchema: obj(map[string]any{
				"source": str("market source ID, name, or direct URL (optional)"),
				"id":     str("plugin id in the marketplace"),
			}, "id"),
		},
		{
			Name:        "market_publish",
			Description: "Upload/publish an installed plugin (or custom afp1 source) to a custom open plugin gateway via POST /api/plugins/publish.",
			InputSchema: obj(map[string]any{
				"source":      str("target upload-capable plugin gateway ID, name, or URL"),
				"plugin_id":   str("optional installed plugin ID to upload directly"),
				"id":          str("plugin id (when uploading custom source)"),
				"kind":        str("afplugin or js"),
				"type":        str("video, shortdrama, comic, or feed"),
				"name":        str("display name"),
				"version":     str("version string such as 1.0.0"),
				"author":      str("author handle"),
				"description": str("short description"),
				"code":        str("raw .afplugin JSON or JS source code (optional when plugin_id is given)"),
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
		lower := strings.ToLower(fname)
		if strings.HasSuffix(lower, ".afplugin") || strings.HasSuffix(lower, ".idjplugin") || strings.HasPrefix(src, "{") {
			pkg, err := plugin.ParseAFP([]byte(src))
			if err != nil {
				return "", err
			}
			rt, err := plugin.NewAFPRuntime(pkg.Code)
			if err != nil {
				return "", err
			}
			report := map[string]any{
				"ok":           true,
				"protocol":     plugin.ProtocolAFP1,
				"manifest":     pkg.Manifest,
				"capabilities": rt.Capabilities(),
			}
			b, _ := json.MarshalIndent(report, "", "  ")
			return string(b), nil
		}
		// Check raw afp1 JS first if it exports default media hooks.
		if rt, afpErr := plugin.NewAFPRuntime(src); afpErr == nil {
			report := map[string]any{
				"ok":           true,
				"protocol":     plugin.ProtocolAFP1,
				"capabilities": rt.Capabilities(),
			}
			b, _ := json.MarshalIndent(report, "", "  ")
			return string(b), nil
		}
		var m *plugin.Manifest
		var script string
		var err error
		if strings.HasSuffix(lower, ".bar") || strings.HasPrefix(src, "<bar") {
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
		report := map[string]any{"ok": true, "protocol": "moejs", "manifest": m}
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

	case "plugin_convert_idj":
		pkg, err := plugin.ConvertIDJBytes([]byte(str("source")))
		if err != nil {
			return "", err
		}
		b, _ := json.MarshalIndent(pkg, "", "  ")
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
		q := str("query")
		if q == "" {
			q = str("creator_url")
		}
		if err := s.OpenInPlayer(str("id"), q); err != nil {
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
		wantType := strings.ToLower(str("type"))
		if q != "" || wantType != "" {
			var filtered []plugin.MarketWidget
			for _, w := range idx.Widgets {
				if wantType != "" && !strings.EqualFold(w.Type, wantType) && !strings.EqualFold(w.Category, wantType) {
					continue
				}
				if q != "" {
					hay := strings.ToLower(w.ID + " " + w.Name + " " + w.Author + " " + w.Description + " " + w.Type)
					if !strings.Contains(hay, q) {
						continue
					}
				}
				filtered = append(filtered, w)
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
			switch detail.Manifest.Kind {
			case "afplugin":
				fname = detail.Manifest.ID + ".afplugin"
			case "bar":
				fname = detail.Manifest.ID + ".bar"
			default:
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
			for _, src := range s.sources() {
				if plugin.NewMarketClient(src.URL).CanPublish() {
					targetURL = src.URL
					break
				}
			}
		} else {
			targetURL = s.resolveMarketURL(targetURL)
		}
		if targetURL == "" {
			return "", errors.New("请先通过 market_source_add 添加支持上传的自建插件市场网关地址，并在 source 参数中指定")
		}
		req := plugin.PublishRequest{
			Protocol:    plugin.ProtocolAFP1,
			ID:          str("id"),
			Kind:        str("kind"),
			Type:        str("type"),
			Name:        str("name"),
			Version:     str("version"),
			Author:      str("author"),
			Category:    str("type"),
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
			if req.Type == "" {
				req.Type = m.Type
			}
			if req.Kind == "" {
				if m.IsAFP1() {
					req.Kind = "afplugin"
				} else if m.Format == "bar" {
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

const pluginGuideText = `# AcayFlower 通用媒体插件协议 (afp1) 开发指南

AcayFlower 采用高效、纯媒体导向的通用协议 afp1（单文件 .afplugin JSON 包），内置纯 Go JS 引擎与原生网络/HTML/加密宿主能力，并原生自动兼容转换 idj-plugins (.idjplugin / subscription.json) 与 MoeJS 创作者插件。

## .afplugin 标准包结构
{
  "protocol": "afp1",
  "manifest": {
    "protocol": "afp1",
    "id": "my-media-source",
    "name": "我的媒体源",
    "version": "1.0.0",
    "type": "video", // "video" | "shortdrama" | "comic" | "feed"
    "description": "一句话说明",
    "capabilities": ["home", "category", "search", "detail", "play"]
  },
  "code": "export default { async home() { ... }, async detail({ id }) { ... }, async play({ dramaId, episodeId }) { ... } }"
}

## 导出的标准异步方法（按需实现）
- home() -> { categories: [{ id, name, isHome }], items: [{ id, title, cover, coverHeaders, remarks }], hasMore }
- category({ id, page }) -> { items, page, hasMore }
- search({ keyword, page }) -> { items, page, hasMore }
- detail({ id }) -> { title, cover, desc, media?: [{ type: "image"|"video", url, headers }], lines?: [{ name, episodes: [{ id, name }] }], chapters?: [{ id, name }] }
- play({ dramaId, episodeId }) -> { streams: [{ name, url, format, headers }] }   // 视频/短剧按需解析，HLS 自动代理
- pages({ mangaId, chapterId }) -> { headers, images: [{ url, headers }] }         // 漫画/套图，底部 N 条横线切换

## 宿主内置原生 API (host.*)
- host.http.request({ url, method, headers, body, responseType: "text"|"json"|"base64" }) / host.http.get(url, opts)
- host.html.parse(html) -> select / selectFirst / text / attr / html / outerHtml (goquery 原生 CSS 选择器)
- host.url.resolve(base, rel)
- host.crypto: md5 / sha1 / sha256 / sha512 / hmac / randomHex / aes (CBC/ECB/GCM)
- host.codec: base64Decode / base64Encode / hexEncode / hexDecode / gunzip / convert
- host.storage: get / set / remove；host.cookie: get / set

## 推荐工作流
1. 写好 .afplugin（或用 plugin_convert_idj 转换 .idjplugin）后先调 plugin_check 校验。
2. 调 plugin_save 保存到本地插件目录（AcayFlower 实时生效）。
3. 调 plugin_open 直接在播放器里打开验证。
4. 如需分享，调 market_publish 发布到自定义插件网关。`
