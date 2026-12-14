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
	return slices.Clone(m.plugins)
}

// Get returns a single installed plugin manifest by ID.
func (m *Manager) Get(id string) (Manifest, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, p := range m.plugins {
		if p.ID == id {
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

// SaveSource validates, compiles, and persists a raw plugin source string (.bar, .mjs, .js, or .ts).
func (m *Manager) SaveSource(filename, rawSource, originURL, author string) (Manifest, error) {
	if strings.TrimSpace(rawSource) == "" {
		return Manifest{}, errors.New("插件源码不能为空")
	}
	if strings.TrimSpace(filename) == "" {
		if strings.HasPrefix(strings.TrimSpace(rawSource), "<bar") {
			filename = "plugin.bar"
		} else {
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

// InstallFile installs a local .bar, .mjs/.js/.ts adapter, or MoeJS index.json / sources.json.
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
	if ext == ".json" || (len(data) > 0 && strings.HasPrefix(strings.TrimSpace(string(data)), "{")) {
		return m.installIndexData(ctx, data, rawURL, allowLoopback)
	}
	item, err := m.installSingle(baseName, data, rawURL, "", "")
	if err != nil {
		return nil, err
	}
	return []Manifest{item}, nil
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

	// Validate script compiles and exports required MoeJS media functions before saving!
	if _, err := NewRuntime(script); err != nil {
		return Manifest{}, err
	}

	storeExt := ".mjs"
	if manifest.Format == "bar" {
		storeExt = ".bar"
	}
	storedName := manifest.ID + storeExt
	manifest.File = storedName

	if m.dir != "" {
		if err := os.MkdirAll(m.dir, 0o700); err != nil {
			return Manifest{}, err
		}
		if err := os.WriteFile(filepath.Join(m.dir, storedName), raw, 0o600); err != nil {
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
	err = m.saveLocked()
	m.mu.Unlock()
	if err != nil {
		return Manifest{}, err
	}
	return *manifest, nil
}

// Open launches an installed MoeJS plugin against creatorURL and returns a live MediaSource.
func (m *Manager) Open(ctx context.Context, id, creatorURL string, opts OpenOptions) (*MediaSource, error) {
	manifest, ok := m.Get(id)
	if !ok {
		return nil, fmt.Errorf("插件 %s 未安装", id)
	}
	raw, err := os.ReadFile(filepath.Join(m.dir, manifest.File))
	if err != nil {
		return nil, fmt.Errorf("读取插件文件失败: %w", err)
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
	return OpenMediaSource(ctx, manifest, script, creatorURL, opts)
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
