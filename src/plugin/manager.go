package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mcxen/AGP/src/source"
)

// Manager persists and manages installed MoeJS media plugins under <dir>/.
type Manager struct {
	mu      sync.RWMutex
	dir     string
	plugins []Manifest
}

// NewManager opens (or initializes) the persistent plugin directory.
func NewManager(dir string) *Manager {
	m := &Manager{dir: dir}
	m.load()
	return m
}

func (m *Manager) manifestFile() string {
	return filepath.Join(m.dir, "installed.json")
}

func (m *Manager) load() {
	if m.dir == "" {
		return
	}
	data, err := os.ReadFile(m.manifestFile())
	if err != nil {
		return
	}
	var list []Manifest
	if json.Unmarshal(data, &list) == nil {
		m.plugins = list
	}
}

func (m *Manager) saveLocked() error {
	if m.dir == "" {
		return nil
	}
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m.plugins, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(m.dir, "plugins-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), m.manifestFile())
}

// List returns a snapshot of installed plugins.
func (m *Manager) List() []Manifest {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.DeleteFunc(slices.Clone(m.plugins), func(entry Manifest) bool {
		return MediaType(entry.Type, entry.Category) == ""
	})
}

// Get returns a single installed plugin manifest by ID.
func (m *Manager) Get(id string) (Manifest, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, p := range m.plugins {
		if p.ID == id && MediaType(p.Type, p.Category) != "" {
			return p, true
		}
	}
	return Manifest{}, false
}

// ReadSource returns the manifest and full raw source file (.bar / .mjs / .ts) of an installed plugin.
func (m *Manager) ReadSource(id string) (Manifest, string, error) {
	manifest, ok := m.Get(id)
	if !ok {
		return Manifest{}, "", fmt.Errorf("插件 %q 未安装", id)
	}
	raw, err := os.ReadFile(filepath.Join(m.dir, manifest.File))
	if err != nil {
		return Manifest{}, "", err
	}
	return manifest, string(raw), nil
}

// SaveSource validates, compiles, and persists a raw plugin source string (.afplugin, .idjplugin, .bar, .mjs, .js, or .ts).
func (m *Manager) SaveSource(filename, rawSource, originURL, author string) (Manifest, error) {
	trimmed := strings.TrimSpace(rawSource)
	if trimmed == "" {
		return Manifest{}, errors.New("插件源码不能为空")
	}
	if strings.TrimSpace(filename) == "" {
		switch {
		case strings.HasPrefix(trimmed, "{"):
			filename = "plugin.afplugin"
		case strings.HasPrefix(trimmed, "<bar"):
			filename = "plugin.bar"
		default:
			filename = "plugin.mjs"
		}
	}
	return m.installSingle(filename, []byte(rawSource), originURL, author, "")
}

// Reload reloads installed.json from disk (used when external MCP tools update the plugin folder).
func (m *Manager) Reload() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.plugins = nil
	if m.dir == "" {
		return
	}
	data, err := os.ReadFile(m.manifestFile())
	if err != nil {
		return
	}
	var list []Manifest
	if json.Unmarshal(data, &list) == nil {
		m.plugins = list
	}
}

// Remove uninstalls a plugin and deletes its cached script file.
func (m *Manager) Remove(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, p := range m.plugins {
		if p.ID == id {
			if p.File != "" && m.dir != "" {
				_ = os.Remove(filepath.Join(m.dir, p.File))
			}
			m.plugins = slices.Delete(m.plugins, i, i+1)
			return m.saveLocked()
		}
	}
	return nil
}

// InstallFile installs a local .afplugin, .idjplugin, .bar, .mjs/.js/.ts adapter, or index.json / subscription.json.
func (m *Manager) InstallFile(ctx context.Context, filePath string) ([]Manifest, error) {
	absPath, err := filepath.Abs(strings.TrimSpace(filePath))
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(filepath.Ext(absPath))
	if ext == ".json" {
		if isSingleAFPPackage(data) {
			item, err := m.installSingle(filepath.Base(absPath), data, absPath, "", "")
			if err != nil {
				return nil, err
			}
			return []Manifest{item}, nil
		}
		return m.installIndexData(ctx, data, absPath, false)
	}
	item, err := m.installSingle(filepath.Base(absPath), data, absPath, "", "")
	if err != nil {
		return nil, err
	}
	return []Manifest{item}, nil
}

// InstallLocation installs a plugin or plugin index from either an HTTP(S) URL or a local file path.
func (m *Manager) InstallLocation(ctx context.Context, raw string, allowLoopback bool) ([]Manifest, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("请输入插件地址或本地路径")
	}
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") {
		return m.installURL(ctx, raw, allowLoopback)
	}
	if strings.HasPrefix(raw, "file://") {
		if u, err := url.Parse(raw); err == nil {
			raw = u.Path
		}
	}
	return m.InstallFile(ctx, raw)
}

func (m *Manager) installURL(ctx context.Context, rawURL string, allowLoopback bool) ([]Manifest, error) {
	data, err := fetchPluginResource(ctx, rawURL, allowLoopback)
	if err != nil {
		return nil, err
	}
	u, _ := url.Parse(rawURL)
	baseName := filepath.Base(u.Path)
	ext := strings.ToLower(filepath.Ext(baseName))
	if ext == ".afplugin" || ext == ".idjplugin" || isSingleAFPPackage(data) {
		item, err := m.installSingle(baseName, data, rawURL, "", "")
		if err != nil {
			return nil, err
		}
		return []Manifest{item}, nil
	}
	if ext == ".json" || (len(data) > 0 && strings.HasPrefix(strings.TrimSpace(string(data)), "{")) {
		return m.installIndexData(ctx, data, rawURL, allowLoopback)
	}
	item, err := m.installSingle(baseName, data, rawURL, "", "")
	if err != nil {
		return nil, err
	}
	return []Manifest{item}, nil
}

func isSingleAFPPackage(data []byte) bool {
	trimmed := strings.TrimSpace(string(data))
	if !strings.HasPrefix(trimmed, "{") {
		return false
	}
	var probe struct {
		Manifest json.RawMessage `json:"manifest"`
		Code     string          `json:"code"`
		Files    map[string]any  `json:"files"`
	}
	if json.Unmarshal(data, &probe) != nil {
		return false
	}
	return len(probe.Manifest) > 2 && (strings.TrimSpace(probe.Code) != "" || len(probe.Files) > 0)
}

func (m *Manager) installIndexData(ctx context.Context, data []byte, baseLoc string, allowLoopback bool) ([]Manifest, error) {
	entries, err := ParseIndex(data, baseLoc)
	if err != nil {
		return nil, err
	}
	var installed []Manifest
	for _, entry := range entries {
		var raw []byte
		if strings.HasPrefix(entry.FileURL, "https://") || strings.HasPrefix(entry.FileURL, "http://") {
			raw, err = fetchPluginResource(ctx, entry.FileURL, allowLoopback)
		} else {
			raw, err = os.ReadFile(entry.FileURL)
		}
		if err != nil {
			return installed, fmt.Errorf("下载插件 %s 失败: %w", entry.Name, err)
		}
		item, err := m.installSingle(filepath.Base(entry.FileURL), raw, entry.FileURL, entry.Author, entry.Host)
		if err != nil {
			return installed, err
		}
		installed = append(installed, item)
	}
	return installed, nil
}

func (m *Manager) installSingle(filename string, raw []byte, originLoc, author, fallbackHost string) (Manifest, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	trimmed := strings.TrimSpace(string(raw))

	// Path 1: AcayFlower afp1 (.afplugin) or auto-converted idj-plugins (.idjplugin).
	if ext == ".afplugin" || ext == ".idjplugin" || isSingleAFPPackage(raw) {
		pkg, err := ParseAFP(raw)
		if err != nil {
			return Manifest{}, err
		}
		if MediaType(pkg.Manifest.Type, "") == "" {
			return Manifest{}, errMediaType
		}
		if author != "" && pkg.Manifest.Author == "" {
			pkg.Manifest.Author = author
		}
		rt, err := NewAFPRuntime(pkg.Code)
		if err != nil {
			return Manifest{}, err
		}
		if len(pkg.Manifest.Capabilities) == 0 {
			pkg.Manifest.Capabilities = rt.Capabilities()
		}
		// Always persist normalized afp1 .afplugin JSON.
		outBytes, err := json.Marshal(pkg)
		if err != nil {
			return Manifest{}, err
		}
		manifest := &Manifest{
			Protocol:     ProtocolAFP1,
			ID:           pkg.Manifest.ID,
			Name:         pkg.Manifest.Name,
			Version:      pkg.Manifest.Version,
			Type:         pkg.Manifest.Type,
			Author:       pkg.Manifest.Author,
			Category:     pkg.Manifest.Type,
			Description:  pkg.Manifest.Description,
			Adult:        pkg.Manifest.Adult,
			Capabilities: pkg.Manifest.Capabilities,
			Format:       "afplugin",
			OriginURL:    originLoc,
			SHA256:       SHA256Hex(outBytes),
			Inputs:       pkg.Manifest.Inputs,
			Enabled:      true,
		}
		storedName := manifest.ID + ".afplugin"
		manifest.File = storedName
		return m.persistPlugin(manifest, outBytes)
	}

	// Path 2: Legacy MoeJS (.bar / .mjs / .js / .ts) or raw JS exporting afp1 default object.
	var manifest *Manifest
	var script string
	var err error
	if ext == ".bar" || strings.HasPrefix(trimmed, "<bar") {
		manifest, script, err = ParseBar(raw)
	} else {
		manifest, script, err = ParseScriptMeta(filename, raw)
	}
	if err != nil {
		return Manifest{}, err
	}
	if MediaType(manifest.Type, manifest.Category) == "" {
		return Manifest{}, errMediaType
	}
	if author != "" && manifest.Author == "" {
		manifest.Author = author
	}
	if fallbackHost != "" && len(manifest.Origins) == 0 {
		h := fallbackHost
		if !strings.Contains(h, "://") {
			h = "https://" + h
		}
		manifest.Origins = appendUnique(manifest.Origins, h)
		if u, err := url.Parse(h); err == nil && u.Hostname() != "" {
			manifest.Origins = appendUnique(manifest.Origins, u.Scheme+"://*."+u.Hostname())
		}
	}
	manifest.OriginURL = originLoc

	// Try legacy MoeJS creator/article runtime first; if not MoeJS, check if it's a raw afp1 JS script!
	if _, legacyErr := NewRuntime(script); legacyErr != nil {
		if rt, afpErr := NewAFPRuntime(script); afpErr == nil {
			pkg := &AFPPackage{
				Protocol: ProtocolAFP1,
				Manifest: AFPManifest{
					Protocol:     ProtocolAFP1,
					ID:           manifest.ID,
					Name:         manifest.Name,
					Version:      manifest.Version,
					Type:         "video",
					Author:       manifest.Author,
					Description:  manifest.Description,
					Capabilities: rt.Capabilities(),
					OriginFormat: ProtocolAFP1,
				},
				Code: script,
			}
			outBytes, _ := json.Marshal(pkg)
			manifest.Protocol = ProtocolAFP1
			manifest.Format = "afplugin"
			manifest.Type = "video"
			manifest.Capabilities = pkg.Manifest.Capabilities
			manifest.SHA256 = SHA256Hex(outBytes)
			manifest.File = manifest.ID + ".afplugin"
			return m.persistPlugin(manifest, outBytes)
		}
		return Manifest{}, legacyErr
	}

	manifest.Protocol = "moejs"
	storeExt := ".mjs"
	if manifest.Format == "bar" {
		storeExt = ".bar"
	}
	manifest.File = manifest.ID + storeExt
	return m.persistPlugin(manifest, raw)
}

func (m *Manager) persistPlugin(manifest *Manifest, payload []byte) (Manifest, error) {
	if m.dir != "" {
		if err := os.MkdirAll(m.dir, 0o700); err != nil {
			return Manifest{}, err
		}
		if err := os.WriteFile(filepath.Join(m.dir, manifest.File), payload, 0o600); err != nil {
			return Manifest{}, err
		}
	}

	m.mu.Lock()
	replaced := false
	for i := range m.plugins {
		if m.plugins[i].ID == manifest.ID {
			m.plugins[i] = *manifest
			replaced = true
			break
		}
	}
	if !replaced {
		m.plugins = append(m.plugins, *manifest)
	}
	err := m.saveLocked()
	m.mu.Unlock()
	if err != nil {
		return Manifest{}, err
	}
	return *manifest, nil
}

// Open launches an installed plugin (afp1 or legacy moejs) and returns a live source.Source.
// For afp1 plugins, input is an optional search keyword, URL, or creator parameter;
// for legacy moejs plugins, input is the creator/list page URL.
func (m *Manager) Open(ctx context.Context, id, input string, opts OpenOptions) (source.Source, error) {
	return m.OpenWithParams(ctx, id, map[string]string{"input": input}, opts)
}

// OpenWithParams launches an installed plugin with structured per-input parameter overrides.
func (m *Manager) OpenWithParams(ctx context.Context, id string, params map[string]string, opts OpenOptions) (source.Source, error) {
	manifest, ok := m.Get(id)
	if !ok {
		return nil, fmt.Errorf("插件 %s 未安装", id)
	}
	raw, err := os.ReadFile(filepath.Join(m.dir, manifest.File))
	if err != nil {
		return nil, fmt.Errorf("读取插件文件失败: %w", err)
	}
	if manifest.IsAFP1() {
		pkg, err := ParseAFP(raw)
		if err != nil {
			return nil, err
		}
		// Copy primary input into default parameter field if supplied cleanly.
		merged := make(map[string]string, len(params)+2)
		for k, v := range params {
			merged[k] = v
		}
		if single := strings.TrimSpace(merged["input"]); single != "" && len(pkg.Manifest.Inputs) > 0 {
			defKey := pkg.Manifest.Inputs[0].Name
			if merged[defKey] == "" {
				merged[defKey] = single
			}
		}
		query := strings.TrimSpace(merged["query"])
		if query == "" {
			query = strings.TrimSpace(merged["keyword"])
		}
		if query == "" && len(pkg.Manifest.Inputs) == 0 {
			query = strings.TrimSpace(merged["input"])
		}
		feed, err := OpenAFPMediaSourceWithParams(ctx, pkg, query, merged)
		if err != nil {
			return nil, err
		}
		return feed, nil
	}
	input := strings.TrimSpace(params["input"])
	if input == "" {
		input = strings.TrimSpace(params[manifest.DefaultInput().Name])
	}
	var script string
	if manifest.Format == "bar" {
		_, script, err = ParseBar(raw)
	} else {
		_, script, err = ParseScriptMeta(manifest.File, raw)
	}
	if err != nil {
		return nil, err
	}
	feed, err := OpenMediaSource(ctx, manifest, script, input, opts)
	if err != nil {
		return nil, err
	}
	return feed, nil
}

func fetchPluginResource(ctx context.Context, rawURL string, _ bool) ([]byte, error) {
	if !IsWebURL(rawURL) {
		return nil, errors.New("插件地址无效，请使用 http:// 或 https://")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("下载插件失败: HTTP %d", resp.StatusCode)
	}
	return source.ReadLimit(resp.Body, 16<<20)
}
