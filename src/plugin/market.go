package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// Built-in open media plugin sources for AcayFlower's universal afp1 protocol.
const (
	DefaultAFPMarketURL   = "https://raw.githubusercontent.com/mcxen/AGP/main/plugins/idj-afp1/index.json"
	DefaultIDJUpstreamURL = "https://raw.githubusercontent.com/my-name-is-alan/idj-plugins/main/subscription.json"
	DefaultMoeJSMarketURL = "https://github.com/mcxen/moejs-media-plugins"
)

// MarketSource represents one configured plugin marketplace source (built-in or user-added).
type MarketSource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// DefaultMarketSources returns AcayFlower's built-in media plugin sources.
func DefaultMarketSources() []MarketSource {
	return []MarketSource{
		{
			ID:   "acayflower-afp1",
			Name: "AcayFlower 通用媒体插件库 (afp1)",
			URL:  DefaultAFPMarketURL,
		},
		{
			ID:   "idj-upstream",
			Name: "idj-plugins 上游订阅源（自动转 afp1）",
			URL:  DefaultIDJUpstreamURL,
		},
		{
			ID:   "moejs-media",
			Name: "MoeJS 媒体插件库",
			URL:  DefaultMoeJSMarketURL,
		},
	}
}

// MarketWidget describes one media plugin entry returned by a plugin marketplace or subscription index.
type MarketWidget struct {
	Cover        string   `json:"cover,omitempty"`
	Screenshots  []string `json:"screenshots,omitempty"`
	Protocol     string   `json:"protocol,omitempty"` // "afp1" or "moejs"
	ID           string   `json:"id"`
	Kind         string   `json:"kind"` // "afplugin", "bar", "js", "mjs", "ts"
	Type         string   `json:"type,omitempty"`
	Name         string   `json:"name"`
	Version      string   `json:"version,omitempty"`
	Author       string   `json:"author,omitempty"`
	Category     string   `json:"category,omitempty"`
	Icon         string   `json:"icon,omitempty"`
	Description  string   `json:"description,omitempty"`
	Adult        bool     `json:"adult,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Permissions  []string `json:"permissions,omitempty"`
	File         string   `json:"file,omitempty"`
	FileURL      string   `json:"file_url,omitempty"`
	SHA256       string   `json:"sha256,omitempty"`
	GitHubURL    string   `json:"github_url,omitempty"`
	UpdatedAt    int64    `json:"updated_at,omitempty"`
}

// MarketIndex is returned by an afp1 index.json, idj subscription.json, or open plugin gateway.
type MarketIndex struct {
	Protocol  string         `json:"protocol,omitempty"`
	Version   int            `json:"version,omitempty"`
	Name      string         `json:"name,omitempty"`
	Repo      string         `json:"repo,omitempty"`
	Branch    string         `json:"branch,omitempty"`
	UpdatedAt int64          `json:"updated_at,omitempty"`
	Widgets   []MarketWidget `json:"widgets"`
}

// MarketWidgetDetail holds full manifest and raw source/package payload for one marketplace plugin.
type MarketWidgetDetail struct {
	Manifest  MarketWidget `json:"manifest"`
	Source    string       `json:"source"`
	Readme    string       `json:"readme,omitempty"`
	Changelog string       `json:"changelog,omitempty"`
	GitHubURL string       `json:"github_url,omitempty"`
}

// PublishRequest is the upload payload sent to an AcayFlower-compatible open plugin gateway (POST /api/plugins/publish).
type PublishRequest struct {
	Protocol    string `json:"protocol,omitempty"` // "afp1"
	ID          string `json:"id,omitempty"`
	Kind        string `json:"kind"` // "afplugin" or "js"
	Type        string `json:"type,omitempty"`
	Name        string `json:"name"`
	Version     string `json:"version,omitempty"`
	Author      string `json:"author,omitempty"`
	Category    string `json:"category,omitempty"`
	Icon        string `json:"icon,omitempty"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source"`
	Readme      string `json:"readme,omitempty"`
	Changelog   string `json:"changelog,omitempty"`
}

// PublishResult is returned by POST /api/plugins/publish.
type PublishResult struct {
	OK        bool         `json:"ok"`
	ID        string       `json:"id"`
	Mode      string       `json:"mode,omitempty"`
	Widget    MarketWidget `json:"widget,omitempty"`
	GitHubURL string       `json:"github_url,omitempty"`
	CommitURL string       `json:"commit_url,omitempty"`
	PRURL     string       `json:"pr_url,omitempty"`
	Message   string       `json:"message,omitempty"`
}

// MarketClient talks to an afp1 index.json, idj subscription.json, GitHub repository, or open plugin gateway.
type MarketClient struct {
	BaseURL string
	HTTP    *http.Client
}

// NewMarketClient creates a MarketClient for baseURL.
func NewMarketClient(baseURL string) *MarketClient {
	return &MarketClient{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		HTTP:    &http.Client{Timeout: 25 * time.Second},
	}
}

func (c *MarketClient) Configured() bool { return c.BaseURL != "" }

func (c *MarketClient) githubRepo() (string, bool) {
	u, err := url.Parse(c.BaseURL)
	if err != nil || !strings.EqualFold(u.Host, "github.com") {
		return "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", false
	}
	return parts[0] + "/" + strings.TrimSuffix(parts[1], ".git"), true
}

func (c *MarketClient) isRawJSON() bool {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return false
	}
	return strings.HasSuffix(strings.ToLower(u.Path), ".json")
}

// CanPublish reports whether this market source is an upload-capable open plugin gateway.
func (c *MarketClient) CanPublish() bool {
	if !c.Configured() {
		return false
	}
	if _, ok := c.githubRepo(); ok {
		return false
	}
	return !c.isRawJSON()
}

// List fetches the marketplace plugin index.
func (c *MarketClient) List(ctx context.Context) (MarketIndex, error) {
	var out MarketIndex
	if !c.Configured() {
		return out, errors.New("未配置插件市场地址")
	}

	if repo, ok := c.githubRepo(); ok {
		candidates := []string{
			"https://raw.githubusercontent.com/" + repo + "/main/index.json",
			"https://raw.githubusercontent.com/" + repo + "/main/subscription.json",
			"https://raw.githubusercontent.com/" + repo + "/main/sources.json",
		}
		var lastErr error
		for _, u := range candidates {
			data, err := c.fetchURL(ctx, http.MethodGet, u, nil, "application/json")
			if err == nil {
				return decodeMarketIndex(data, u, repo)
			}
			lastErr = err
		}
		return out, lastErr
	}

	if c.isRawJSON() {
		data, err := c.fetchURL(ctx, http.MethodGet, c.BaseURL, nil, "application/json")
		if err != nil {
			return out, err
		}
		return decodeMarketIndex(data, c.BaseURL, "")
	}

	// Open plugin gateway: try AcayFlower native /api/plugins/index, then generic fallbacks.
	endpoints := []string{
		c.BaseURL + "/api/plugins/index",
		c.BaseURL + "/api/market/index",
		c.BaseURL + "/index.json",
		c.BaseURL + "/subscription.json",
	}
	var lastErr error
	for _, ep := range endpoints {
		data, err := c.fetchURL(ctx, http.MethodGet, ep, nil, "application/json")
		if err == nil {
			return decodeMarketIndex(data, ep, "")
		}
		lastErr = err
	}
	return out, lastErr
}

func decodeMarketIndex(data []byte, baseURL, fallbackRepo string) (MarketIndex, error) {
	var raw struct {
		Protocol  string         `json:"protocol"`
		Version   int            `json:"version"`
		Name      string         `json:"name"`
		Repo      string         `json:"repo"`
		Branch    string         `json:"branch"`
		UpdatedAt int64          `json:"updated_at"`
		Plugins   []MarketWidget `json:"plugins"`
		Widgets   []MarketWidget `json:"widgets"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return MarketIndex{}, fmt.Errorf("解析插件市场索引失败: %w", err)
	}
	out := MarketIndex{
		Protocol:  raw.Protocol,
		Version:   raw.Version,
		Name:      raw.Name,
		Repo:      raw.Repo,
		Branch:    raw.Branch,
		UpdatedAt: raw.UpdatedAt,
	}
	if out.Repo == "" {
		out.Repo = fallbackRepo
	}

	// 1) Native afp1 index.json or idj-plugins subscription.json ("plugins" array).
	if entries, err := ParseIndex(data, baseURL); err == nil && len(entries) > 0 && (len(raw.Plugins) > 0 || len(raw.Widgets) == 0) {
		previews := make(map[string]MarketWidget, len(raw.Plugins))
		for _, entry := range raw.Plugins {
			entry.resolveArt(baseURL)
			previews[sanitizeID(entry.ID)] = entry
		}
		for _, e := range entries {
			kind := "afplugin"
			if e.Format == "bar" {
				kind = "bar"
			} else if e.Format == "script" {
				kind = "js"
			}
			pType := e.Type
			if pType == "" {
				pType = "feed"
			}
			out.Widgets = append(out.Widgets, MarketWidget{
				Cover:        previews[e.ID].Cover,
				Screenshots:  previews[e.ID].Screenshots,
				Protocol:     e.Protocol,
				ID:           e.ID,
				Kind:         kind,
				Type:         pType,
				Name:         e.Name,
				Version:      e.Version,
				Author:       e.Author,
				Category:     pType,
				Description:  e.Description,
				Adult:        e.Adult,
				Capabilities: e.Capabilities,
				File:         path.Base(e.FileURL),
				FileURL:      e.FileURL,
				SHA256:       e.SHA256,
			})
		}
		return out, nil
	}

	// 2) Legacy widgets array.
	if len(raw.Widgets) > 0 {
		out.Widgets = raw.Widgets
		for i := range out.Widgets {
			w := &out.Widgets[i]
			w.resolveArt(baseURL)
			if w.File != "" && w.FileURL == "" {
				w.FileURL = resolveRelative(baseURL, w.File)
			}
			if w.Kind == "" {
				lower := strings.ToLower(w.File)
				switch {
				case strings.HasSuffix(lower, ".afplugin"), strings.HasSuffix(lower, ".idjplugin"):
					w.Kind = "afplugin"
				case strings.HasSuffix(lower, ".bar"):
					w.Kind = "bar"
				default:
					w.Kind = "js"
				}
			}
			if w.Type == "" {
				w.Type = w.Category
			}
		}
		out.FilterMedia()
	}
	return out, nil
}

func (widget *MarketWidget) resolveArt(baseURL string) {
	widget.Cover = resolveRelative(baseURL, widget.Cover)
	for index, raw := range widget.Screenshots {
		widget.Screenshots[index] = resolveRelative(baseURL, raw)
	}
}

// Get fetches one plugin's manifest and package/source code from the market.
func (c *MarketClient) Get(ctx context.Context, widget MarketWidget) (MarketWidgetDetail, error) {
	var out MarketWidgetDetail
	if MediaType(widget.Type, widget.Category) == "" {
		return out, errMediaType
	}
	id := strings.TrimSpace(widget.ID)

	if widget.FileURL != "" {
		data, err := c.fetchURL(ctx, http.MethodGet, widget.FileURL, nil, "application/json, text/plain, */*")
		if err == nil {
			out.Manifest = widget
			out.Source = string(data)
			out.GitHubURL = widget.GitHubURL
			return out, nil
		}
	}

	if id == "" {
		return out, errors.New("插件 ID 不能为空")
	}

	if repo, ok := c.githubRepo(); ok {
		base := "https://raw.githubusercontent.com/" + repo + "/main/widgets/" + url.PathEscape(id)
		if mData, err := c.fetchURL(ctx, http.MethodGet, base+"/manifest.json", nil, "application/json"); err == nil {
			_ = json.Unmarshal(mData, &out.Manifest)
		} else {
			out.Manifest = widget
		}
		file := out.Manifest.File
		if file == "" {
			switch out.Manifest.Kind {
			case "afplugin":
				file = id + ".afplugin"
			case "bar":
				file = "widget.bar"
			default:
				file = "widget.js"
			}
		}
		sData, err := c.fetchURL(ctx, http.MethodGet, base+"/"+url.PathEscape(file), nil, "text/plain, */*")
		if err != nil {
			return out, err
		}
		out.Source = string(sData)
		out.GitHubURL = "https://github.com/" + repo + "/tree/main/widgets/" + id
		return out, nil
	}

	for _, ep := range []string{
		c.BaseURL + "/api/plugins/" + url.PathEscape(id),
		c.BaseURL + "/api/market/widgets/" + url.PathEscape(id),
	} {
		data, err := c.fetchURL(ctx, http.MethodGet, ep, nil, "application/json")
		if err == nil {
			if err := json.Unmarshal(data, &out); err != nil {
				return out, err
			}
			return out, nil
		}
	}
	return out, fmt.Errorf("无法从市场获取插件 %q", id)
}

// Publish uploads an afp1 (or script) plugin to a custom open plugin gateway.
func (c *MarketClient) Publish(ctx context.Context, req PublishRequest) (PublishResult, error) {
	var out PublishResult
	if MediaType(req.Type, req.Category) == "" {
		return out, errMediaType
	}
	if !c.CanPublish() {
		return out, errors.New("当前市场源为静态索引/只读仓库，请先在「插件市场」添加支持上传的自建插件网关地址（如 https://your-gateway.example.com）")
	}
	if strings.TrimSpace(req.Name) == "" {
		return out, errors.New("请填写插件名称")
	}
	if strings.TrimSpace(req.Source) == "" {
		return out, errors.New("插件源码不能为空")
	}
	if req.Protocol == "" {
		req.Protocol = ProtocolAFP1
	}
	if req.Kind == "" {
		trimmed := strings.TrimSpace(req.Source)
		switch {
		case strings.HasPrefix(trimmed, "{"):
			req.Kind = "afplugin"
		case strings.HasPrefix(trimmed, "<bar"):
			req.Kind = "bar"
		default:
			req.Kind = "js"
		}
	}
	if req.Type == "" {
		req.Type = "video"
	}
	if req.Category == "" {
		req.Category = req.Type
	}
	body, err := json.Marshal(req)
	if err != nil {
		return out, err
	}
	raw, err := c.fetchURL(ctx, http.MethodPost, c.BaseURL+"/api/plugins/publish", body, "application/json")
	if err != nil {
		raw, err = c.fetchURL(ctx, http.MethodPost, c.BaseURL+"/api/market/publish", body, "application/json")
		if err != nil {
			return out, err
		}
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, err
	}
	return out, nil
}

func (c *MarketClient) fetchURL(ctx context.Context, method, targetURL string, body []byte, accept string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 25 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接插件市场失败: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &e) == nil {
			if e.Error != "" {
				return nil, errors.New(e.Error)
			}
			if e.Message != "" {
				return nil, errors.New(e.Message)
			}
		}
		return nil, fmt.Errorf("插件市场返回 HTTP %d", resp.StatusCode)
	}
	return data, nil
}
