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

// Default market sources compatible with ScriptBoard / MoeJS Media Plugins.
const (
	DefaultMoeJSMarketURL      = "https://github.com/mcxen/moejs-media-plugins"
	DefaultScriptBoardMarketURL = "https://scriptboard.pages.dev"
)

// MarketSource represents one configured plugin marketplace source (official or user-added).
type MarketSource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// DefaultMarketSources returns the built-in open plugin marketplaces.
func DefaultMarketSources() []MarketSource {
	return []MarketSource{
		{
			ID:   "moejs-media",
			Name: "MoeJS 媒体插件库",
			URL:  DefaultMoeJSMarketURL,
		},
		{
			ID:   "scriptboard-open",
			Name: "ScriptBoard 开放市场（支持上传）",
			URL:  DefaultScriptBoardMarketURL,
		},
	}
}

// MarketWidget describes one plugin entry returned by a plugin marketplace.
type MarketWidget struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"` // "bar", "js", "mjs", "ts"
	Name        string   `json:"name"`
	Version     string   `json:"version,omitempty"`
	Author      string   `json:"author,omitempty"`
	Category    string   `json:"category,omitempty"`
	Icon        string   `json:"icon,omitempty"`
	Description string   `json:"description,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	File        string   `json:"file,omitempty"`
	FileURL     string   `json:"file_url,omitempty"`
	SHA256      string   `json:"sha256,omitempty"`
	GitHubURL   string   `json:"github_url,omitempty"`
	UpdatedAt   int64    `json:"updated_at,omitempty"`
}

// MarketIndex is returned by GET /api/market/index or a repository's index.json / sources.json.
type MarketIndex struct {
	Version   int            `json:"version"`
	Repo      string         `json:"repo,omitempty"`
	Branch    string         `json:"branch,omitempty"`
	UpdatedAt int64          `json:"updated_at,omitempty"`
	Widgets   []MarketWidget `json:"widgets"`
}

// MarketWidgetDetail holds full manifest and source code for one marketplace plugin.
type MarketWidgetDetail struct {
	Manifest  MarketWidget `json:"manifest"`
	Source    string       `json:"source"`
	Readme    string       `json:"readme,omitempty"`
	Changelog string       `json:"changelog,omitempty"`
	GitHubURL string       `json:"github_url,omitempty"`
}

// PublishRequest is the zero-login upload payload compatible with ScriptBoard's POST /api/market/publish.
type PublishRequest struct {
	ID          string `json:"id,omitempty"`
	Kind        string `json:"kind"` // "bar" or "js"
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

// PublishResult is returned by POST /api/market/publish.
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

// MarketClient talks to a ScriptBoard-compatible market gateway, a GitHub repo URL,
// or a direct raw index.json / sources.json URL.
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

// CanPublish reports whether this market source supports uploading via POST /api/market/publish.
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
		rawIndex := "https://raw.githubusercontent.com/" + repo + "/main/index.json"
		data, err := c.fetchURL(ctx, http.MethodGet, rawIndex, nil, "application/json")
		if err != nil {
			// Fallback to sources.json if index.json doesn't exist.
			rawSources := "https://raw.githubusercontent.com/" + repo + "/main/sources.json"
			data, err = c.fetchURL(ctx, http.MethodGet, rawSources, nil, "application/json")
			if err != nil {
				return out, err
			}
			return decodeMarketIndex(data, rawSources, repo)
		}
		return decodeMarketIndex(data, rawIndex, repo)
	}

	if c.isRawJSON() {
		data, err := c.fetchURL(ctx, http.MethodGet, c.BaseURL, nil, "application/json")
		if err != nil {
			return out, err
		}
		return decodeMarketIndex(data, c.BaseURL, "")
	}

	// Open market gateway: try /api/market/index first, then fallback to /index.json.
	data, err := c.fetchURL(ctx, http.MethodGet, c.BaseURL+"/api/market/index", nil, "application/json")
	if err != nil {
		fallback, fErr := c.fetchURL(ctx, http.MethodGet, c.BaseURL+"/index.json", nil, "application/json")
		if fErr != nil {
			return out, err
		}
		return decodeMarketIndex(fallback, c.BaseURL+"/index.json", "")
	}
	return decodeMarketIndex(data, c.BaseURL+"/api/market/index", "")
}

func decodeMarketIndex(data []byte, baseURL, fallbackRepo string) (MarketIndex, error) {
	var out MarketIndex
	if err := json.Unmarshal(data, &out); err != nil {
		return out, fmt.Errorf("解析市场索引失败: %w", err)
	}
	if out.Repo == "" {
		out.Repo = fallbackRepo
	}
	if len(out.Widgets) > 0 {
		for i := range out.Widgets {
			w := &out.Widgets[i]
			if w.File != "" && w.FileURL == "" {
				w.FileURL = resolveRelative(baseURL, w.File)
			}
			if w.Kind == "" {
				if strings.HasSuffix(strings.ToLower(w.File), ".bar") {
					w.Kind = "bar"
				} else {
					w.Kind = "js"
				}
			}
			if w.GitHubURL == "" && out.Repo != "" && w.ID != "" {
				w.GitHubURL = "https://github.com/" + out.Repo + "/tree/main/widgets/" + w.ID
			}
		}
		return out, nil
	}
	// Fallback to MoeJS sources.json schema.
	entries, err := ParseIndex(data, baseURL)
	if err != nil {
		return out, nil
	}
	for _, e := range entries {
		kind := "bar"
		if e.Format == "script" {
			kind = "js"
		}
		out.Widgets = append(out.Widgets, MarketWidget{
			ID:          e.ID,
			Kind:        kind,
			Name:        e.Name,
			Version:     e.Version,
			Author:      e.Author,
			Description: e.Description,
			File:        path.Base(e.FileURL),
			FileURL:     e.FileURL,
			SHA256:      e.SHA256,
		})
	}
	return out, nil
}

// Get fetches one plugin's manifest and source code from the market.
func (c *MarketClient) Get(ctx context.Context, widget MarketWidget) (MarketWidgetDetail, error) {
	var out MarketWidgetDetail
	id := strings.TrimSpace(widget.ID)

	// Direct file URL resolved from index.json / sources.json (works for GitHub raw & static hosts).
	if widget.FileURL != "" {
		data, err := c.fetchURL(ctx, http.MethodGet, widget.FileURL, nil, "text/plain, */*")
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
			if out.Manifest.Kind == "bar" {
				file = "widget.bar"
			} else {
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

	data, err := c.fetchURL(ctx, http.MethodGet, c.BaseURL+"/api/market/widgets/"+url.PathEscape(id), nil, "application/json")
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return out, err
	}
	return out, nil
}

// Publish uploads a plugin to a ScriptBoard-compatible open market gateway via POST /api/market/publish.
func (c *MarketClient) Publish(ctx context.Context, req PublishRequest) (PublishResult, error) {
	var out PublishResult
	if !c.CanPublish() {
		return out, errors.New("当前插件市场源是只读仓库/静态索引，请切换到支持上传的开放市场网关（如 ScriptBoard 开放市场或自建网关）")
	}
	if strings.TrimSpace(req.Name) == "" {
		return out, errors.New("请填写插件名称")
	}
	if strings.TrimSpace(req.Source) == "" {
		return out, errors.New("插件源码不能为空")
	}
	if req.Kind == "" {
		if strings.HasPrefix(strings.TrimSpace(req.Source), "<bar") {
			req.Kind = "bar"
		} else {
			req.Kind = "js"
		}
	}
	if req.Category == "" {
		req.Category = "media"
	}
	body, err := json.Marshal(req)
	if err != nil {
		return out, err
	}
	raw, err := c.fetchURL(ctx, http.MethodPost, c.BaseURL+"/api/market/publish", body, "application/json")
	if err != nil {
		return out, err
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
