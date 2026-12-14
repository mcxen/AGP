package plugin

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/mcxen/AGP/src/source"
)

// MediaSource adapts a MoeJS plugin creator/feed page into an AcayFlower source.Source
// with lazy per-article media expansion (source.GroupExpander).
type MediaSource struct {
	id         string
	title      string
	creatorURL string
	manifest   Manifest
	runtime    *Runtime
	client     *Client
	proxy      *mediaProxy

	mu       sync.RWMutex
	groups   []CreatorGroup
	byID     map[string]int
	expanded map[string][]source.Item
}

var (
	_ source.Source        = (*MediaSource)(nil)
	_ source.GroupExpander = (*MediaSource)(nil)
)

// OpenOptions configures opening a MoeJS plugin against a creator URL.
type OpenOptions struct {
	AllowLoopback bool
	Interval      time.Duration
}

// OpenMediaSource loads a MoeJS plugin script against creatorURL, fetches the initial group list,
// and returns a ready-to-browse MediaSource.
func OpenMediaSource(ctx context.Context, manifest Manifest, script, creatorURL string, opts OpenOptions) (*MediaSource, error) {
	creatorURL = strings.TrimSpace(creatorURL)
	if creatorURL == "" {
		creatorURL = strings.TrimSpace(manifest.DefaultInput().Default)
	}
	if creatorURL == "" {
		return nil, errors.New("请输入创作者或列表页地址")
	}
	parsedURL, err := url.Parse(creatorURL)
	if err != nil || parsedURL.Hostname() == "" {
		return nil, errors.New("页面地址格式无效")
	}

	origins := append([]string(nil), manifest.Origins...)
	if len(origins) == 0 {
		// Standalone .mjs adapters without XML <permissions> allow their target host and subdomains.
		baseOrigin := parsedURL.Scheme + "://" + parsedURL.Hostname()
		origins = []string{baseOrigin, parsedURL.Scheme + "://*." + parsedURL.Hostname()}
	}
	if !OriginAllowed(creatorURL, origins, opts.AllowLoopback) {
		return nil, fmt.Errorf("地址 %s 不在插件允许的域名范围内 (%s)", parsedURL.Hostname(), strings.Join(origins, ", "))
	}

	rt, err := NewRuntime(script)
	if err != nil {
		return nil, err
	}

	interval := opts.Interval
	if interval == 0 && !opts.AllowLoopback {
		interval = 350 * time.Millisecond
	}
	referer := parsedURL.Scheme + "://" + parsedURL.Host + "/"
	client := NewClient(ClientOptions{
		Origins:       origins,
		Referer:       referer,
		AllowLoopback: opts.AllowLoopback,
		Interval:      interval,
	})

	html, err := client.GetHTML(ctx, creatorURL)
	if err != nil {
		return nil, fmt.Errorf("拉取页面失败: %w", err)
	}
	groups, err := rt.ParseCreatorPage(ctx, html, creatorURL)
	if err != nil {
		return nil, err
	}
	if len(groups) == 0 {
		return nil, errors.New("该页面未解析出任何媒体组")
	}

	proxy, err := newMediaProxy(origins, referer, opts.AllowLoopback)
	if err != nil {
		return nil, err
	}

	byID := make(map[string]int, len(groups))
	for i := range groups {
		if strings.TrimSpace(groups[i].ID) == "" {
			groups[i].ID = fmt.Sprintf("post-%d", i+1)
		}
		byID[groups[i].ID] = i
	}

	sum := sha256.Sum256([]byte(manifest.ID + "\x00" + creatorURL))
	name := manifest.Name
	if slug := strings.Trim(path.Base(parsedURL.Path), "/"); slug != "" && slug != "." {
		name = fmt.Sprintf("%s · %s", manifest.Name, slug)
	}

	return &MediaSource{
		id:         fmt.Sprintf("moejs:%s:%x", manifest.ID, sum[:8]),
		title:      name,
		creatorURL: creatorURL,
		manifest:   manifest,
		runtime:    rt,
		client:     client,
		proxy:      proxy,
		groups:     groups,
		byID:       byID,
		expanded:   map[string][]source.Item{},
	}, nil
}

func (s *MediaSource) Key() string   { return s.id }
func (s *MediaSource) Title() string { return s.title }
func (s *MediaSource) Close() error  { return s.proxy.Close() }

// List returns the root media group entries (initially lazy cover items until expanded).
func (s *MediaSource) List(ctx context.Context, dir string) ([]source.Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if dir != "." && dir != "" {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	var items []source.Item
	for i, g := range s.groups {
		if expanded, ok := s.expanded[g.ID]; ok && len(expanded) > 0 {
			items = append(items, expanded...)
			continue
		}
		coverURL := g.Cover
		name := fmt.Sprintf("#%02d  %s", i+1, g.ID)
		if len(g.Content) > 0 && strings.TrimSpace(g.Content[0]) != "" {
			name = g.Content[0]
		}
		item := source.Item{
			ID:    g.ID + "/cover",
			Name:  name,
			Kind:  source.Image,
			Group: g.ID,
			Lazy:  true,
		}
		if coverURL != "" {
			item.URI = coverURL
			item.Read = s.imageReader(coverURL)
		}
		items = append(items, item)
	}
	return items, nil
}

// ExpandGroup lazily fetches the article/post page HTML, runs parseArticlePage, and returns
// the full ordered media items (images and videos) for that post group.
func (s *MediaSource) ExpandGroup(ctx context.Context, groupID string) ([]source.Item, error) {
	s.mu.RLock()
	if cached, ok := s.expanded[groupID]; ok {
		s.mu.RUnlock()
		return cached, nil
	}
	idx, ok := s.byID[groupID]
	if !ok {
		s.mu.RUnlock()
		return nil, fmt.Errorf("未找到媒体组 %s", groupID)
	}
	g := s.groups[idx]
	s.mu.RUnlock()

	if g.URL == "" {
		return nil, errors.New("媒体组缺少详情页地址")
	}
	html, err := s.client.GetHTML(ctx, g.URL)
	if err != nil {
		return nil, err
	}
	page, err := s.runtime.ParseArticlePage(ctx, html, g.URL)
	if err != nil {
		return nil, err
	}
	norm, _ := s.runtime.NormalizeGroup(ctx, g, page)
	if len(norm.Media) == 0 && norm.Cover != "" {
		norm.Media = []MediaEntry{{Type: "image", URL: norm.Cover}}
	}

	titleBase := g.ID
	if len(norm.Content) > 0 && strings.TrimSpace(norm.Content[0]) != "" {
		titleBase = norm.Content[0]
	}

	var out []source.Item
	for i, m := range norm.Media {
		if strings.TrimSpace(m.URL) == "" {
			continue
		}
		// Skip redundant poster image entry if an actual video follows immediately in the same post,
		// keeping clean media items for smooth vertical/horizontal TikTok browsing.
		if m.Role == "poster" && hasVideo(norm.Media) {
			continue
		}
		kind := source.Image
		if strings.EqualFold(m.Type, "video") {
			kind = source.Video
		}
		item := source.Item{
			ID:    fmt.Sprintf("%s/%02d", g.ID, i+1),
			Name:  fmt.Sprintf("%s · %d", titleBase, len(out)+1),
			Kind:  kind,
			Group: g.ID,
			Lazy:  false,
		}
		if kind == source.Image {
			item.URI = m.URL
			item.Read = s.imageReader(m.URL)
		} else {
			item.URI = s.proxy.URLFor(m.URL)
		}
		out = append(out, item)
	}
	if len(out) == 0 && norm.Cover != "" {
		out = append(out, source.Item{
			ID:    g.ID + "/01",
			Name:  titleBase,
			Kind:  source.Image,
			Group: g.ID,
			URI:   norm.Cover,
			Read:  s.imageReader(norm.Cover),
		})
	}

	s.mu.Lock()
	s.groups[idx] = norm
	s.expanded[groupID] = out
	s.mu.Unlock()
	return out, nil
}

func (s *MediaSource) imageReader(rawURL string) func(context.Context) ([]byte, error) {
	return func(ctx context.Context) ([]byte, error) {
		return s.client.GetBytes(ctx, rawURL, "image/avif,image/webp,image/apng,image/*,*/*;q=0.8", maxImageBytes)
	}
}

func hasVideo(entries []MediaEntry) bool {
	for _, e := range entries {
		if strings.EqualFold(e.Type, "video") && strings.TrimSpace(e.URL) != "" {
			return true
		}
	}
	return false
}
