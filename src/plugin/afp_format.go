package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ProtocolAFP1 is AcayFlower's universal media plugin protocol identifier.
const ProtocolAFP1 = "afp1"

// AFPManifest is the clean, media-focused manifest for AcayFlower's universal plugin protocol (afp1).
type AFPManifest struct {
	Protocol     string      `json:"protocol"`          // "afp1"
	ID           string      `json:"id"`                // stable reverse-DNS or slug id
	Name         string      `json:"name"`              // display name
	Version      string      `json:"version,omitempty"` // semver
	Type         string      `json:"type,omitempty"`
	Author       string      `json:"author,omitempty"`        // author name
	Contact      string      `json:"contact,omitempty"`       // author URL/contact
	Description  string      `json:"description,omitempty"`   // summary
	Adult        bool        `json:"adult,omitempty"`         // 18+ flag
	Language     []string    `json:"language,omitempty"`      // e.g. ["zh"]
	Capabilities []string    `json:"capabilities,omitempty"`  // home, category, search, detail, play, pages, feed
	Entry        string      `json:"entry,omitempty"`         // default "main.js"
	Inputs       []InputSpec `json:"inputs,omitempty"`        // optional user inputs (e.g. creator_url)
	OriginFormat string      `json:"origin_format,omitempty"` // "afp1", "idj1", "moejs"
	UpdateURL    string      `json:"update_url,omitempty"`
}

// AFPPackage is the single-file .afplugin JSON bundle format for AcayFlower universal media plugins.
type AFPPackage struct {
	Protocol string            `json:"protocol"` // "afp1"
	Manifest AFPManifest       `json:"manifest"`
	Code     string            `json:"code"`
	Files    map[string]string `json:"files,omitempty"` // optional extra assets/modules
}

// AFPIndexEntry describes one plugin inside an afp1 marketplace index.json.
type AFPIndexEntry struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version,omitempty"`
	Type         string   `json:"type,omitempty"`
	Author       string   `json:"author,omitempty"`
	Description  string   `json:"description,omitempty"`
	Adult        bool     `json:"adult,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	File         string   `json:"file"`
	SHA256       string   `json:"sha256,omitempty"`
}

// AFPIndex is the marketplace index.json format for AcayFlower afp1 plugin repositories.
type AFPIndex struct {
	Protocol  string          `json:"protocol"` // "afp1"
	Name      string          `json:"name"`
	Repo      string          `json:"repo,omitempty"`
	UpdatedAt int64           `json:"updated_at"`
	Plugins   []AFPIndexEntry `json:"plugins"`
}

// idjPackage matches the .idjplugin JSON structure from my-name-is-alan/idj-plugins.
type idjPackage struct {
	Manifest struct {
		Schema       int             `json:"schema"`
		ID           string          `json:"id"`
		Name         string          `json:"name"`
		Version      string          `json:"version"`
		Type         string          `json:"type"`
		Adult        bool            `json:"adult"`
		Entry        string          `json:"entry"`
		Description  string          `json:"description"`
		Language     []string        `json:"language"`
		Capabilities []string        `json:"capabilities"`
		Author       json.RawMessage `json:"author"`
		Update       struct {
			URL string `json:"url"`
		} `json:"update"`
	} `json:"manifest"`
	Files map[string]string `json:"files"`
	Code  string            `json:"code"`
}

func parseFlexibleAuthor(raw json.RawMessage) (name, contact string) {
	if len(raw) == 0 {
		return "", ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s), ""
	}
	var obj struct {
		Name    string `json:"name"`
		Contact string `json:"contact"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return strings.TrimSpace(obj.Name), strings.TrimSpace(obj.Contact)
	}
	return "", ""
}

// ConvertIDJBytes converts a single .idjplugin JSON payload into an AcayFlower afp1 AFPPackage.
func ConvertIDJBytes(data []byte) (*AFPPackage, error) {
	var raw idjPackage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("解析 .idjplugin 失败: %w", err)
	}
	entry := strings.TrimSpace(raw.Manifest.Entry)
	if entry == "" {
		entry = "main.js"
	}
	code := raw.Code
	if code == "" && len(raw.Files) > 0 {
		code = raw.Files[entry]
		if code == "" {
			code = raw.Files["main.js"]
		}
	}
	if strings.TrimSpace(code) == "" {
		return nil, errors.New(".idjplugin 缺少入口脚本代码")
	}
	author, contact := parseFlexibleAuthor(raw.Manifest.Author)
	id := sanitizeID(raw.Manifest.ID)
	if id == "" {
		return nil, errors.New(".idjplugin 缺少 manifest.id")
	}
	name := strings.TrimSpace(raw.Manifest.Name)
	if name == "" {
		name = id
	}
	pType := strings.TrimSpace(raw.Manifest.Type)
	if MediaType(pType, "") == "" {
		return nil, errMediaType
	}
	if pType == "" {
		pType = "video"
	}
	pkg := &AFPPackage{
		Protocol: ProtocolAFP1,
		Manifest: AFPManifest{
			Protocol:     ProtocolAFP1,
			ID:           id,
			Name:         name,
			Version:      strings.TrimSpace(raw.Manifest.Version),
			Type:         pType,
			Author:       author,
			Contact:      contact,
			Description:  strings.TrimSpace(raw.Manifest.Description),
			Adult:        raw.Manifest.Adult,
			Language:     raw.Manifest.Language,
			Capabilities: raw.Manifest.Capabilities,
			Entry:        entry,
			OriginFormat: "idj1",
			UpdateURL:    strings.TrimSpace(raw.Manifest.Update.URL),
		},
		Code: code,
	}
	return pkg, nil
}

// ParseAFP parses either a native .afplugin (afp1) JSON bundle or auto-converts an .idjplugin bundle.
func ParseAFP(data []byte) (*AFPPackage, error) {
	var probe struct {
		Protocol string `json:"protocol"`
		Manifest struct {
			Protocol string `json:"protocol"`
			Schema   int    `json:"schema"`
		} `json:"manifest"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("解析插件包 JSON 失败: %w", err)
	}
	if probe.Protocol == ProtocolAFP1 || probe.Manifest.Protocol == ProtocolAFP1 {
		var pkg AFPPackage
		if err := json.Unmarshal(data, &pkg); err != nil {
			return nil, err
		}
		if pkg.Code == "" && len(pkg.Files) > 0 {
			entry := pkg.Manifest.Entry
			if entry == "" {
				entry = "main.js"
			}
			pkg.Code = pkg.Files[entry]
		}
		if strings.TrimSpace(pkg.Code) == "" {
			return nil, errors.New(".afplugin 缺少 code 脚本")
		}
		pkg.Protocol = ProtocolAFP1
		pkg.Manifest.Protocol = ProtocolAFP1
		if MediaType(pkg.Manifest.Type, "") == "" {
			return nil, errMediaType
		}
		if pkg.Manifest.ID == "" {
			return nil, errors.New(".afplugin 缺少 manifest.id")
		}
		if pkg.Manifest.Name == "" {
			pkg.Manifest.Name = pkg.Manifest.ID
		}
		return &pkg, nil
	}
	// Auto-convert idj1 (.idjplugin) seamlessly into afp1!
	return ConvertIDJBytes(data)
}

// ConvertIDJRepo batch-converts an entire idj-plugins repository (subscription.json + packages/*.idjplugin)
// into an AcayFlower afp1 repository (outDir/index.json + outDir/packages/*.afplugin).
func ConvertIDJRepo(srcDir, outDir string) (AFPIndex, error) {
	subPath := filepath.Join(srcDir, "subscription.json")
	subData, err := os.ReadFile(subPath)
	if err != nil {
		return AFPIndex{}, fmt.Errorf("读取 subscription.json 失败: %w", err)
	}
	var sub struct {
		Name    string `json:"name"`
		Plugins []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Version     string `json:"version"`
			Type        string `json:"type"`
			Adult       bool   `json:"adult"`
			Description string `json:"description"`
			Manifest    string `json:"manifest"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(subData, &sub); err != nil {
		return AFPIndex{}, fmt.Errorf("解析 subscription.json 失败: %w", err)
	}

	pkgOutDir := filepath.Join(outDir, "packages")
	if err := os.MkdirAll(pkgOutDir, 0o755); err != nil {
		return AFPIndex{}, err
	}

	idx := AFPIndex{
		Protocol:  ProtocolAFP1,
		Name:      "AcayFlower 通用媒体插件库（转换自 idj-plugins）",
		Repo:      "mcxen/AGP",
		UpdatedAt: time.Now().Unix(),
		Plugins:   make([]AFPIndexEntry, 0, len(sub.Plugins)),
	}

	for _, entry := range sub.Plugins {
		srcFile := filepath.Join(srcDir, filepath.FromSlash(entry.Manifest))
		raw, err := os.ReadFile(srcFile)
		if err != nil {
			continue
		}
		pkg, err := ConvertIDJBytes(raw)
		if err != nil {
			continue
		}
		if entry.Name != "" && pkg.Manifest.Name == "" {
			pkg.Manifest.Name = entry.Name
		}
		if entry.Description != "" && pkg.Manifest.Description == "" {
			pkg.Manifest.Description = entry.Description
		}
		slug := strings.TrimSuffix(filepath.Base(entry.Manifest), filepath.Ext(entry.Manifest))
		slug = sanitizeID(slug)
		if slug == "" {
			slug = sanitizeID(pkg.Manifest.ID)
		}
		relFile := "packages/" + slug + ".afplugin"
		outBytes, err := json.Marshal(pkg)
		if err != nil {
			return AFPIndex{}, err
		}
		if err := os.WriteFile(filepath.Join(outDir, filepath.FromSlash(relFile)), outBytes, 0o644); err != nil {
			return AFPIndex{}, err
		}
		idx.Plugins = append(idx.Plugins, AFPIndexEntry{
			ID:           pkg.Manifest.ID,
			Name:         pkg.Manifest.Name,
			Version:      pkg.Manifest.Version,
			Type:         pkg.Manifest.Type,
			Author:       pkg.Manifest.Author,
			Description:  pkg.Manifest.Description,
			Adult:        pkg.Manifest.Adult,
			Capabilities: pkg.Manifest.Capabilities,
			File:         relFile,
			SHA256:       SHA256Hex(outBytes),
		})
	}

	idxBytes, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return AFPIndex{}, err
	}
	if err := os.WriteFile(filepath.Join(outDir, "index.json"), idxBytes, 0o644); err != nil {
		return AFPIndex{}, err
	}
	return idx, nil
}
