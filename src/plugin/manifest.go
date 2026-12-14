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

// Manifest holds metadata, permissions, and storage info for an installed MoeJS media plugin.
type Manifest struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Version     string      `json:"version,omitempty"`
	Author      string      `json:"author,omitempty"`
	Category    string      `json:"category,omitempty"`
	Icon        string      `json:"icon,omitempty"`
	Description string      `json:"description,omitempty"`
	Format      string      `json:"format"` // "bar" or "script"
	File        string      `json:"file"`   // stored filename inside plugins dir
	OriginURL   string      `json:"origin_url,omitempty"`
	SHA256      string      `json:"sha256,omitempty"`
	Origins     []string    `json:"origins,omitempty"`
	Inputs      []InputSpec `json:"inputs,omitempty"`
	Enabled     bool        `json:"enabled"`
}

// DefaultInput returns the primary input field spec (usually creator_url).
func (m Manifest) DefaultInput() InputSpec {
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

// IndexEntry describes one plugin discovered from a MoeJS index.json or sources.json manifest.
type IndexEntry struct {
	ID          string
	Name        string
	Version     string
	Author      string
	Description string
	FileURL     string // resolved relative to index location (local path or HTTPS URL)
	SHA256      string
	Host        string
	Format      string // "bar" or "script"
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

// ParseIndex parses either a MoeJS index.json (widgets array) or sources.json (sources array).
func ParseIndex(data []byte, baseLocation string) ([]IndexEntry, error) {
	var raw struct {
		Version int    `json:"version"`
		Schema  int    `json:"schema"`
		Runtime string `json:"runtime"`
		Widgets []struct {
			ID          string `json:"id"`
			Kind        string `json:"kind"`
			Name        string `json:"name"`
			Version     string `json:"version"`
			Author      string `json:"author"`
			Description string `json:"description"`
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
	for _, w := range raw.Widgets {
		if strings.TrimSpace(w.File) == "" {
			continue
		}
		format := "bar"
		if ext := strings.ToLower(path.Ext(w.File)); ext == ".mjs" || ext == ".js" || ext == ".ts" {
			format = "script"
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
		return nil, errors.New("索引文件中未发现可用 MoeJS 插件")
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

// OriginAllowed enforces MoeJS network origin allowlist rules (e.g. "https://cum.st", "https://*.cum.st").
// When allowLoopback is true, http://127.0.0.1 / http://localhost are allowed for local testing.
func OriginAllowed(rawURL string, origins []string, allowLoopback bool) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" || u.User != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if scheme != "https" {
		if !(allowLoopback && scheme == "http" && (host == "127.0.0.1" || host == "localhost" || host == "::1")) {
			return false
		}
	}
	if len(origins) == 0 {
		return false
	}
	for _, pat := range origins {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		// Normalize wildcard patterns like "https://*.cum.st".
		pScheme, rest, ok := strings.Cut(pat, "://")
		if !ok {
			pScheme = "https"
			rest = pat
		}
		pScheme = strings.ToLower(pScheme)
		pHost, _, _ := strings.Cut(rest, "/")
		pHost = strings.ToLower(strings.TrimSpace(pHost))
		// Strip optional port in pattern if target has matching host:port or host.
		if idx := strings.LastIndex(pHost, ":"); idx > 0 && !strings.Contains(pHost, "]") {
			pHost = pHost[:idx]
		}
		if scheme != pScheme {
			continue
		}
		if strings.HasPrefix(pHost, "*.") {
			suffix := pHost[1:] // ".cum.st"
			if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
				return true
			}
			continue
		}
		if host == pHost {
			return true
		}
	}
	return false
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
