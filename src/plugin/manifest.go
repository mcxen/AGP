package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// InputSpec describes a user-configurable plugin input (from MoeJS <input .../>).
type InputSpec struct {
	Name     string `json:"name"`
	Type     string `json:"type,omitempty"`
	Label    string `json:"label"`
	Default  string `json:"default,omitempty"`
	Help     string `json:"help,omitempty"`
	Required bool   `json:"required,omitempty"`
}

// Manifest holds metadata, capabilities, and storage info for an installed media plugin (afp1 or legacy moejs).
type Manifest struct {
	Protocol     string      `json:"protocol,omitempty"` // "afp1" (universal) or "moejs" (legacy)
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	Version      string      `json:"version,omitempty"`
	Type         string      `json:"type,omitempty"`
	Author       string      `json:"author,omitempty"`
	Category     string      `json:"category,omitempty"`
	Icon         string      `json:"icon,omitempty"`
	Description  string      `json:"description,omitempty"`
	Adult        bool        `json:"adult,omitempty"`
	Capabilities []string    `json:"capabilities,omitempty"`
	Format       string      `json:"format"` // "afplugin", "bar", or "script"
	File         string      `json:"file"`   // stored filename inside plugins dir
	OriginURL    string      `json:"origin_url,omitempty"`
	SHA256       string      `json:"sha256,omitempty"`
	Origins      []string    `json:"origins,omitempty"`
	Inputs       []InputSpec `json:"inputs,omitempty"`
	Enabled      bool        `json:"enabled"`
}

// IsAFP1 reports whether this manifest uses AcayFlower's universal media plugin protocol.
func (m Manifest) IsAFP1() bool {
	return m.Protocol == ProtocolAFP1 || m.Format == "afplugin"
}

// DefaultInput returns the primary input field spec.
func (m Manifest) DefaultInput() InputSpec {
	if m.IsAFP1() {
		if len(m.Inputs) > 0 {
			return m.Inputs[0]
		}
		return InputSpec{
			Name:     "query",
			Type:     "text",
			Label:    "搜索关键词（留空直接打开首页）",
			Required: false,
		}
	}
	for _, in := range m.Inputs {
		if in.Name == "creator_url" {
			return in
		}
	}
	if len(m.Inputs) > 0 {
		return m.Inputs[0]
	}
	def := ""
	if len(m.Origins) > 0 {
		def = strings.ReplaceAll(m.Origins[0], "*.", "")
	}
	return InputSpec{
		Name:     "creator_url",
		Type:     "text",
		Label:    "页面地址",
		Default:  def,
		Required: true,
	}
}

// IndexEntry describes one plugin discovered from an afp1 index.json, idj subscription.json, or legacy index.
type IndexEntry struct {
	Protocol     string
	ID           string
	Name         string
	Version      string
	Type         string
	Author       string
	Description  string
	Adult        bool
	Capabilities []string
	FileURL      string // resolved relative to index location (local path or HTTP(S) URL)
	SHA256       string
	Host         string
	Format       string // "afplugin", "bar", or "script"
}

type barXML struct {
	XMLName     xml.Name `xml:"bar"`
	ID          string   `xml:"id,attr"`
	Version     string   `xml:"version,attr"`
	Title       string   `xml:"title,attr"`
	Category    string   `xml:"category,attr"`
	Icon        string   `xml:"icon,attr"`
	Description string   `xml:"description,attr"`
	Permissions struct {
		Network []struct {
			Origin string `xml:"origin,attr"`
		} `xml:"network"`
	} `xml:"permissions"`
	Inputs struct {
		Input []struct {
			Name     string `xml:"name,attr"`
			Type     string `xml:"type,attr"`
			Label    string `xml:"label,attr"`
			Default  string `xml:"default,attr"`
			Help     string `xml:"help,attr"`
			Required string `xml:"required,attr"`
		} `xml:"input"`
	} `xml:"inputs"`
	Script string `xml:"script"`
}

// ParseBar parses a MoeJS .bar widget XML file, extracting metadata, network permissions, inputs, and JS code.
func ParseBar(data []byte) (*Manifest, string, error) {
	var doc barXML
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, "", fmt.Errorf("解析 .bar 插件 XML 失败: %w", err)
	}
	script := strings.TrimSpace(doc.Script)
	if script == "" {
		return nil, "", errors.New(".bar 插件缺少 <script> 代码段")
	}
	id := sanitizeID(doc.ID)
	if id == "" {
		return nil, "", errors.New(".bar 插件缺少 id 属性")
	}
	title := strings.TrimSpace(doc.Title)
	if title == "" {
		title = id
	}
	var origins []string
	seen := map[string]bool{}
	for _, netPerm := range doc.Permissions.Network {
		o := strings.TrimSpace(netPerm.Origin)
		if o != "" && !seen[o] {
			seen[o] = true
			origins = append(origins, o)
		}
	}
	var inputs []InputSpec
	for _, in := range doc.Inputs.Input {
		name := strings.TrimSpace(in.Name)
		if name == "" {
			continue
		}
		label := strings.TrimSpace(in.Label)
		if label == "" {
			label = name
		}
		inputs = append(inputs, InputSpec{
			Name:     name,
			Type:     strings.TrimSpace(in.Type),
			Label:    label,
			Default:  strings.TrimSpace(in.Default),
			Help:     strings.TrimSpace(in.Help),
			Required: strings.EqualFold(strings.TrimSpace(in.Required), "true"),
		})
	}
	m := &Manifest{
		ID:          id,
		Name:        title,
		Version:     strings.TrimSpace(doc.Version),
		Category:    strings.TrimSpace(doc.Category),
		Icon:        strings.TrimSpace(doc.Icon),
		Description: strings.TrimSpace(doc.Description),
		Format:      "bar",
		SHA256:      SHA256Hex(data),
		Origins:     origins,
		Inputs:      inputs,
		Enabled:     true,
	}
	return m, script, nil
}

var (
	metaCommentRe = regexp.MustCompile(`(?m)^\s*//\s*@([a-zA-Z0-9_-]+)\s+(.+?)\s*$`)
	baseConstRe   = regexp.MustCompile(`(?m)\b(?:const|let|var)\s+BASE\s*=\s*["'](https?://[^"']+)["']`)
)

// ParseScriptMeta parses metadata for a standalone MoeJS .mjs / .js / .ts adapter script.
func ParseScriptMeta(filename string, data []byte) (*Manifest, string, error) {
	script := strings.TrimSpace(string(data))
	if script == "" {
		return nil, "", errors.New("插件脚本内容为空")
	}
	baseName := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	id := sanitizeID(baseName)
	if id == "" {
		id = "moejs-adapter"
	}
	m := &Manifest{
		ID:      id,
		Name:    baseName,
		Version: "1.0.0",
		Format:  "script",
		SHA256:  SHA256Hex(data),
		Enabled: true,
	}
	var defURL string
	for _, match := range metaCommentRe.FindAllStringSubmatch(script, -1) {
		key := strings.ToLower(strings.TrimSpace(match[1]))
		val := strings.TrimSpace(match[2])
		switch key {
		case "id":
			if s := sanitizeID(val); s != "" {
				m.ID = s
			}
		case "name", "title":
			m.Name = val
		case "version":
			m.Version = val
		case "author":
			m.Author = val
		case "description":
			m.Description = val
		case "origin", "host":
			if !strings.Contains(val, "://") {
				val = "https://" + val
			}
			m.Origins = appendUnique(m.Origins, val)
		case "default", "creator_url":
			defURL = val
		}
	}
	if len(m.Origins) == 0 {
		if match := baseConstRe.FindStringSubmatch(script); len(match) > 1 {
			m.Origins = appendUnique(m.Origins, match[1])
		}
	}
	if defURL != "" || len(m.Origins) > 0 {
		if defURL == "" {
			defURL = strings.ReplaceAll(m.Origins[0], "*.", "")
		}
		m.Inputs = []InputSpec{{
			Name:     "creator_url",
			Type:     "text",
			Label:    "创作者页面",
			Default:  defURL,
			Required: true,
		}}
	}
	return m, script, nil
}

// ParseIndex parses an afp1 index.json, an idj-plugins subscription.json, or a legacy MoeJS index.json / sources.json.
func ParseIndex(data []byte, baseLocation string) ([]IndexEntry, error) {
	var raw struct {
		Protocol string `json:"protocol"`
		Version  int    `json:"version"`
		Schema   int    `json:"schema"`
		Runtime  string `json:"runtime"`
		Plugins  []struct {
			ID           string   `json:"id"`
			Name         string   `json:"name"`
			Version      string   `json:"version"`
			Type         string   `json:"type"`
			Author       string   `json:"author"`
			Description  string   `json:"description"`
			Adult        bool     `json:"adult"`
			Capabilities []string `json:"capabilities"`
			File         string   `json:"file"`
			Manifest     string   `json:"manifest"` // idj-plugins subscription.json field
			SHA256       string   `json:"sha256"`
		} `json:"plugins"`
		Widgets []struct {
			ID          string `json:"id"`
			Kind        string `json:"kind"`
			Name        string `json:"name"`
			Version     string `json:"version"`
			Author      string `json:"author"`
			Description string `json:"description"`
			Type        string `json:"type"`
			Category    string `json:"category"`
			File        string `json:"file"`
			SHA256      string `json:"sha256"`
		} `json:"widgets"`
		Sources []struct {
			ID      string `json:"id"`
			Host    string `json:"host"`
			Adapter string `json:"adapter"`
			Widget  string `json:"widget"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("解析插件索引 JSON 失败: %w", err)
	}

	var out []IndexEntry
	for _, p := range raw.Plugins {
		if MediaType(p.Type, "") == "" {
			continue
		}
		ref := strings.TrimSpace(p.File)
		if ref == "" {
			ref = strings.TrimSpace(p.Manifest)
		}
		if ref == "" {
			continue
		}
		out = append(out, IndexEntry{
			Protocol:     ProtocolAFP1,
			ID:           sanitizeID(p.ID),
			Name:         strings.TrimSpace(p.Name),
			Version:      strings.TrimSpace(p.Version),
			Type:         strings.TrimSpace(p.Type),
			Author:       strings.TrimSpace(p.Author),
			Description:  strings.TrimSpace(p.Description),
			Adult:        p.Adult,
			Capabilities: p.Capabilities,
			FileURL:      resolveRelative(baseLocation, ref),
			SHA256:       strings.ToLower(strings.TrimSpace(p.SHA256)),
			Format:       "afplugin",
		})
	}
	if len(out) > 0 {
		return out, nil
	}
	for _, w := range raw.Widgets {
		if MediaType(w.Type, w.Category) == "" {
			continue
		}
		if strings.TrimSpace(w.File) == "" {
			continue
		}
		format := "bar"
		if ext := strings.ToLower(path.Ext(w.File)); ext == ".mjs" || ext == ".js" || ext == ".ts" {
			format = "script"
		} else if ext == ".afplugin" || ext == ".idjplugin" {
			format = "afplugin"
		}
		out = append(out, IndexEntry{
			ID:          sanitizeID(w.ID),
			Name:        strings.TrimSpace(w.Name),
			Version:     strings.TrimSpace(w.Version),
			Author:      strings.TrimSpace(w.Author),
			Description: strings.TrimSpace(w.Description),
			FileURL:     resolveRelative(baseLocation, w.File),
			SHA256:      strings.ToLower(strings.TrimSpace(w.SHA256)),
			Format:      format,
		})
	}
	if len(out) > 0 {
		return out, nil
	}
	for _, s := range raw.Sources {
		target := strings.TrimSpace(s.Widget)
		format := "bar"
		if target == "" {
			target = strings.TrimSpace(s.Adapter)
			format = "script"
		}
		if target == "" {
			continue
		}
		name := strings.TrimSpace(s.Host)
		if name == "" {
			name = strings.TrimSpace(s.ID)
		}
		out = append(out, IndexEntry{
			ID:      sanitizeID(s.ID),
			Name:    name,
			FileURL: resolveRelative(baseLocation, target),
			Host:    strings.TrimSpace(s.Host),
			Format:  format,
		})
	}
	if len(out) == 0 {
		return nil, errors.New("索引文件中未发现可用媒体插件")
	}
	return out, nil
}

func resolveRelative(baseLoc, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	if strings.HasPrefix(ref, "https://") || strings.HasPrefix(ref, "http://") {
		return ref
	}
	if strings.HasPrefix(baseLoc, "https://") || strings.HasPrefix(baseLoc, "http://") {
		base, err := url.Parse(baseLoc)
		if err != nil {
			return ref
		}
		rel, err := url.Parse(ref)
		if err != nil {
			return ref
		}
		return base.ResolveReference(rel).String()
	}
	if filepath.IsAbs(ref) {
		return ref
	}
	return filepath.Join(filepath.Dir(baseLoc), filepath.FromSlash(ref))
}

// IsWebURL returns true for valid http:// or https:// URLs with a non-empty hostname.
func IsWebURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "https" || scheme == "http"
}

// OriginAllowed checks whether rawURL is a valid HTTP(S) network URL.
// Cross-domain CDNs, redirects, and local LAN HTTP hosts are allowed so real-world media sources work seamlessly.
func OriginAllowed(rawURL string, _ []string, _ bool) bool {
	return IsWebURL(rawURL)
}

// SHA256Hex computes lowercase hex SHA-256 of data.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sanitizeID(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		case r == ' ' || r == '/':
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-._")
}

func appendUnique(items []string, value string) []string {
	for _, existing := range items {
		if strings.EqualFold(existing, value) {
			return items
		}
	}
	return append(items, value)
}
