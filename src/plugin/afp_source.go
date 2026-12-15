package plugin

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/mcxen/AGP/src/source"
)

// AFPMediaSource adapts any AcayFlower afp1 (or converted idj1) plugin into a live source.Source
// with category folder browsing, lazy group expansion, and on-demand HLS/MP4 stream proxying.
type AFPMediaSource struct {
	id      string
	title   string
	pkg     *AFPPackage
	params  map[string]string
	runtime *AFPRuntime
	proxy   *afpStreamProxy

	mu          sync.RWMutex
	categories  []AFPCategory
	rootItems   []AFPItem
	catItems    map[string][]AFPItem
	catPages    map[string]int
	catMore     map[string]bool
	searchItems map[string][]AFPItem
	searchPages map[string]int
	searchMore  map[string]bool
	itemsByID   map[string]AFPItem
	expanded    map[string][]source.Item
}

var (
	_ source.Source             = (*AFPMediaSource)(nil)
	_ source.GroupExpander      = (*AFPMediaSource)(nil)
	_ source.CategoryBrowser    = (*AFPMediaSource)(nil)
	_ source.Searcher           = (*AFPMediaSource)(nil)
	_ source.CapabilityProvider = (*AFPMediaSource)(nil)
)

// OpenAFPMediaSource compiles an afp1 package, loads its home feed (or search results when query is non-empty),
// and returns a ready-to-browse AFPMediaSource.
func OpenAFPMediaSource(ctx context.Context, pkg *AFPPackage, query string) (*AFPMediaSource, error) {
	return OpenAFPMediaSourceWithParams(ctx, pkg, query, nil)
}

// OpenAFPMediaSourceWithParams compiles an afp1 package with user-customized parameters injected into host.settings,
// then loads its home feed (or search results when query is non-empty).
func OpenAFPMediaSourceWithParams(ctx context.Context, pkg *AFPPackage, query string, params map[string]string) (*AFPMediaSource, error) {
	if pkg == nil {
		return nil, errors.New("插件包不能为空")
	}
	if MediaType(pkg.Manifest.Type, "") == "" {
		return nil, errMediaType
	}
	settings := make(map[string]any, len(pkg.Manifest.Inputs)+len(params))
	for _, in := range pkg.Manifest.Inputs {
		if in.Default != "" {
			settings[in.Name] = in.Default
		}
	}
	for k, v := range params {
		if strings.TrimSpace(k) != "" {
			settings[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	rt, err := NewAFPRuntimeWithSettings(pkg.Code, settings)
	if err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	if query == "" {
		query = strings.TrimSpace(params["query"])
		if query == "" {
			query = strings.TrimSpace(params["keyword"])
		}
	}

	var list AFPListResult
	if query != "" && rt.HasMethod("search") {
		list, err = rt.Search(ctx, query, 1)
		if err != nil {
			return nil, fmt.Errorf("插件搜索失败: %w", err)
		}
	} else if rt.HasMethod("home") {
		list, err = rt.Home(ctx)
		if err != nil {
			return nil, fmt.Errorf("拉取插件首页失败: %w", err)
		}
		if len(list.Items) == 0 && len(list.Categories) > 0 && rt.HasMethod("category") {
			if catList, cErr := rt.Category(ctx, list.Categories[0].ID, 1); cErr == nil && len(catList.Items) > 0 {
				list.Items = catList.Items
			}
		}
	} else if rt.HasMethod("search") {
		list, err = rt.Search(ctx, query, 1)
		if err != nil {
			return nil, fmt.Errorf("插件检索失败: %w", err)
		}
	} else {
		return nil, errors.New("该插件未实现 home() 或 search() 方法")
	}

	proxy, err := newAFPStreamProxy(rt)
	if err != nil {
		return nil, err
	}

	itemsByID := make(map[string]AFPItem, len(list.Items))
	for i := range list.Items {
		if strings.TrimSpace(list.Items[i].ID) == "" {
			list.Items[i].ID = fmt.Sprintf("item-%d", i+1)
		}
		itemsByID[list.Items[i].ID] = list.Items[i]
	}

	keyMaterial := pkg.Manifest.ID + "\x00" + query
	for _, in := range pkg.Manifest.Inputs {
		if v := strings.TrimSpace(params[in.Name]); v != "" {
			keyMaterial += "\x00" + in.Name + "=" + v
		}
	}
	sum := sha256.Sum256([]byte(keyMaterial))
	title := pkg.Manifest.Name
	if pkg.Manifest.ID == BuiltinCumPluginID {
		title = DefaultCumCreatorTitle(params["creator_url"])
	}
	if query != "" {
		title = fmt.Sprintf("%s · %s", title, query)
	}

	return &AFPMediaSource{
		id:          fmt.Sprintf("afp1:%s:%x", pkg.Manifest.ID, sum[:8]),
		title:       title,
		pkg:         pkg,
		params:      copyStringMap(settingsStringOnly(settings)),
		runtime:     rt,
		proxy:       proxy,
		categories:  list.Categories,
		rootItems:   list.Items,
		catItems:    map[string][]AFPItem{},
		catPages:    map[string]int{},
		catMore:     map[string]bool{},
		searchItems: map[string][]AFPItem{},
		searchPages: map[string]int{},
		searchMore:  map[string]bool{},
		itemsByID:   itemsByID,
		expanded:    map[string][]source.Item{},
	}, nil
}

func settingsStringOnly(in map[string]any) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

func copyStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (s *AFPMediaSource) Key() string   { return s.id }
func (s *AFPMediaSource) Title() string { return s.title }
func (s *AFPMediaSource) Close() error  { return s.proxy.Close() }

// Manifest returns the plugin's afp1 manifest.
func (s *AFPMediaSource) Manifest() AFPManifest { return s.pkg.Manifest }

// ActiveParams returns the parameter values active for this plugin session.
func (s *AFPMediaSource) ActiveParams() map[string]string { return copyStringMap(s.params) }

// SourceCapabilities exposes the afp1 methods this source can drive in UI.
func (s *AFPMediaSource) SourceCapabilities() source.Capabilities {
	return source.Capabilities{
		FeedHome:      s.runtime.HasMethod("home"),
		Categories:    s.runtime.HasMethod("category"),
		RemoteSearch:  s.runtime.HasMethod("search"),
		PlayFeed:      true,
		MasonryGrid:   true,
		PluginParams:  true,
		RefreshSource: true,
	}
}

// Categories returns the categories discovered by home(). The home entry is
// retained so callers can always provide a stable return-to-home action.
func (s *AFPMediaSource) Categories() []source.Category {
	if !s.runtime.HasMethod("category") {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]source.Category, 0, len(s.categories))
	for _, category := range s.categories {
		id := strings.TrimSpace(category.ID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(category.Name)
		if name == "" {
			name = id
		}
		out = append(out, source.Category{ID: id, Name: name, IsHome: category.IsHome})
	}
	return out
}

// LoadCategory loads and caches one category page. Page one replaces the
// cached feed, while later pages append de-duplicated items.
func (s *AFPMediaSource) LoadCategory(ctx context.Context, categoryID string, page int) (source.Page, error) {
	if err := ctx.Err(); err != nil {
		return source.Page{}, err
	}
	if !s.runtime.HasMethod("category") {
		return source.Page{}, errors.New("该插件未实现 category() 方法")
	}
	if page <= 0 {
		page = 1
	}
	result, err := s.runtime.Category(ctx, categoryID, page)
	if err != nil {
		return source.Page{}, err
	}
	normalized := s.normalizeFeedLocked(result.Items, categoryID, page)

	s.mu.Lock()
	if page == 1 {
		s.catItems[categoryID] = normalized
	} else {
		s.catItems[categoryID] = appendAFPItems(s.catItems[categoryID], normalized)
	}
	s.catPages[categoryID] = page
	s.catMore[categoryID] = result.HasMore
	for _, item := range s.catItems[categoryID] {
		s.itemsByID[item.ID] = item
	}
	items := s.buildFeedItemsLocked(s.catItems[categoryID])
	s.mu.Unlock()
	return source.Page{Items: items, Categories: s.Categories(), HasMore: result.HasMore}, nil
}

// Search runs a remote query and returns one stable lazy-feed page.
func (s *AFPMediaSource) Search(ctx context.Context, keyword string, page int) (source.Page, error) {
	if err := ctx.Err(); err != nil {
		return source.Page{}, err
	}
	if !s.runtime.HasMethod("search") {
		return source.Page{}, errors.New("该插件未实现 search() 方法")
	}
	keyword = strings.TrimSpace(keyword)
	if page <= 0 {
		page = 1
	}
	result, err := s.runtime.Search(ctx, keyword, page)
	if err != nil {
		return source.Page{}, err
	}
	normalized := s.normalizeFeedLocked(result.Items, "search:"+keyword, page)

	s.mu.Lock()
	if page == 1 {
		s.searchItems[keyword] = normalized
	} else {
		s.searchItems[keyword] = appendAFPItems(s.searchItems[keyword], normalized)
	}
	s.searchPages[keyword] = page
	s.searchMore[keyword] = result.HasMore
	for _, item := range s.searchItems[keyword] {
		s.itemsByID[item.ID] = item
	}
	items := s.buildFeedItemsLocked(s.searchItems[keyword])
	s.mu.Unlock()
	return source.Page{Items: items, Categories: s.Categories(), HasMore: result.HasMore}, nil
}

func (s *AFPMediaSource) normalizeFeedLocked(feed []AFPItem, scope string, page int) []AFPItem {
	out := make([]AFPItem, 0, len(feed))
	seen := make(map[string]bool, len(feed))
	for i := range feed {
		item := feed[i]
		if strings.TrimSpace(item.ID) == "" {
			item.ID = fmt.Sprintf("%s-%d-%d", scope, page, i+1)
		}
		if seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		out = append(out, item)
	}
	return out
}

func appendAFPItems(existing, next []AFPItem) []AFPItem {
	seen := make(map[string]bool, len(existing)+len(next))
	out := make([]AFPItem, 0, len(existing)+len(next))
	for _, item := range append(append([]AFPItem(nil), existing...), next...) {
		if seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		out = append(out, item)
	}
	return out
}

// List returns category folders + lazy media items for the root, or category items for "cat/<id>".
func (s *AFPMediaSource) List(ctx context.Context, dir string) ([]source.Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if dir == "." || dir == "" {
		s.mu.RLock()
		defer s.mu.RUnlock()
		var out []source.Item
		if s.runtime.HasMethod("category") {
			for _, c := range s.categories {
				if c.IsHome || strings.TrimSpace(c.ID) == "" {
					continue
				}
				name := strings.TrimSpace(c.Name)
				if name == "" {
					name = c.ID
				}
				out = append(out, source.Item{
					ID:   "cat/" + c.ID,
					Name: name,
					Kind: source.Folder,
				})
			}
		}
		out = append(out, s.buildFeedItemsLocked(s.rootItems)...)
		return out, nil
	}

	if strings.HasPrefix(dir, "cat/") {
		catID := strings.TrimPrefix(dir, "cat/")
		s.mu.RLock()
		cached, ok := s.catItems[catID]
		s.mu.RUnlock()
		if !ok {
			res, err := s.runtime.Category(ctx, catID, 1)
			if err != nil {
				return nil, err
			}
			s.mu.Lock()
			for i := range res.Items {
				if strings.TrimSpace(res.Items[i].ID) == "" {
					res.Items[i].ID = fmt.Sprintf("%s-%d", catID, i+1)
				}
				s.itemsByID[res.Items[i].ID] = res.Items[i]
			}
			s.catItems[catID] = res.Items
			cached = res.Items
			s.mu.Unlock()
		}
		s.mu.RLock()
		defer s.mu.RUnlock()
		return s.buildFeedItemsLocked(cached), nil
	}

	return nil, nil
}

func (s *AFPMediaSource) buildFeedItemsLocked(feed []AFPItem) []source.Item {
	out := make([]source.Item, 0, len(feed))
	for _, it := range feed {
		if expanded, ok := s.expanded[it.ID]; ok && len(expanded) > 0 {
			out = append(out, expanded...)
			continue
		}
		name := strings.TrimSpace(it.Title)
		if name == "" {
			name = it.ID
		}
		if r := strings.TrimSpace(it.Remarks); r != "" {
			name = name + " · " + r
		}
		item := source.Item{
			ID:     it.ID + "/cover",
			Name:   name,
			Kind:   source.Image,
			Group:  it.ID,
			Lazy:   true,
			Author: strings.TrimSpace(it.Author),
			Tags:   append([]string(nil), it.Tags...),
		}
		if strings.TrimSpace(it.Cover) != "" {
			item.URI = it.Cover
			item.Read = s.imageReader(it.Cover, it.CoverHeaders)
		}
		out = append(out, item)
	}
	return out
}

// ExpandGroup lazily fetches detail() for a drama/video/comic and returns all playable episodes or comic pages.
func (s *AFPMediaSource) ExpandGroup(ctx context.Context, groupID string) ([]source.Item, error) {
	s.mu.RLock()
	if cached, ok := s.expanded[groupID]; ok {
		s.mu.RUnlock()
		return cached, nil
	}
	meta := s.itemsByID[groupID]
	s.mu.RUnlock()

	var detail AFPDetailResult
	if s.runtime.HasMethod("detail") {
		d, err := s.runtime.Detail(ctx, groupID)
		if err != nil {
			return nil, fmt.Errorf("获取详情失败: %w", err)
		}
		detail = d
	}
	titleBase := strings.TrimSpace(detail.Title)
	if titleBase == "" {
		titleBase = strings.TrimSpace(meta.Title)
	}
	if titleBase == "" {
		titleBase = groupID
	}
	postDesc := strings.TrimSpace(detail.Desc)
	postAuthor := strings.TrimSpace(meta.Author)
	postTags := append([]string(nil), meta.Tags...)

	isComic := strings.EqualFold(s.pkg.Manifest.Type, "comic") || (s.runtime.HasMethod("pages") && !s.runtime.HasMethod("play"))
	var out []source.Item

	if len(detail.Media) > 0 {
		for i, m := range detail.Media {
			rawURL := strings.TrimSpace(m.URL)
			kind := mediaKind(m.Type, rawURL)
			if kind == "" {
				continue
			}
			hdrs := mergeHeaders(detail.CoverHeaders, m.Headers)
			label := strings.TrimSpace(m.Name)
			if label == "" {
				label = fmt.Sprintf("%s · %d/%d", titleBase, i+1, len(detail.Media))
			}
			if kind == source.Video {
				out = append(out, source.Item{
					ID:     fmt.Sprintf("%s/m%03d", groupID, i+1),
					Name:   label,
					Kind:   source.Video,
					Group:  groupID,
					Desc:   postDesc,
					Author: postAuthor,
					Tags:   postTags,
					URI:    s.proxy.DirectURL(rawURL, hdrs),
				})
			} else {
				out = append(out, source.Item{
					ID:     fmt.Sprintf("%s/m%03d", groupID, i+1),
					Name:   label,
					Kind:   source.Image,
					Group:  groupID,
					Desc:   postDesc,
					Author: postAuthor,
					Tags:   postTags,
					URI:    rawURL,
					Read:   s.imageReader(rawURL, hdrs),
				})
			}
		}
	} else if isComic && s.runtime.HasMethod("pages") {
		eps := detail.AllEpisodes()
		chapID := groupID
		if len(eps) > 0 && strings.TrimSpace(eps[0].ID) != "" {
			chapID = eps[0].ID
		}
		pagesRes, err := s.runtime.Pages(ctx, groupID, chapID)
		if err != nil {
			return nil, fmt.Errorf("获取图集页面失败: %w", err)
		}
		for i, img := range pagesRes.Images {
			if strings.TrimSpace(img.URL) == "" {
				continue
			}
			hdrs := mergeHeaders(pagesRes.Headers, img.Headers)
			out = append(out, source.Item{
				ID:     fmt.Sprintf("%s/p%03d", groupID, i+1),
				Name:   fmt.Sprintf("%s · %d/%d", titleBase, i+1, len(pagesRes.Images)),
				Kind:   source.Image,
				Group:  groupID,
				Desc:   postDesc,
				Author: postAuthor,
				Tags:   postTags,
				URI:    img.URL,
				Read:   s.imageReader(img.URL, hdrs),
			})
		}
	} else if s.runtime.HasMethod("play") {
		eps := detail.AllEpisodes()
		if len(eps) == 0 {
			eps = []AFPEpisode{{ID: groupID, Name: titleBase}}
		}
		for i, ep := range eps {
			epID := strings.TrimSpace(ep.ID)
			if epID == "" {
				epID = groupID
			}
			epName := strings.TrimSpace(ep.Name)
			if epName == "" {
				epName = fmt.Sprintf("第 %d 集", i+1)
			}
			label := titleBase
			if len(eps) > 1 {
				label = fmt.Sprintf("%s · %s", titleBase, epName)
			}
			out = append(out, source.Item{
				ID:     fmt.Sprintf("%s/ep%03d", groupID, i+1),
				Name:   label,
				Kind:   source.Video,
				Group:  groupID,
				Desc:   postDesc,
				Author: postAuthor,
				Tags:   postTags,
				URI:    s.proxy.EpisodeURL(groupID, epID),
			})
		}
	}

	if len(out) == 0 && len(detail.Media) == 0 {
		cover := strings.TrimSpace(detail.Cover)
		hdrs := detail.CoverHeaders
		if cover == "" {
			cover = strings.TrimSpace(meta.Cover)
			hdrs = meta.CoverHeaders
		}
		if cover != "" {
			out = append(out, source.Item{
				ID:     groupID + "/01",
				Name:   titleBase,
				Kind:   source.Image,
				Group:  groupID,
				Desc:   postDesc,
				Author: postAuthor,
				Tags:   postTags,
				URI:    cover,
				Read:   s.imageReader(cover, hdrs),
			})
		}
	}

	s.mu.Lock()
	s.expanded[groupID] = out
	s.mu.Unlock()
	return out, nil
}

func (s *AFPMediaSource) imageReader(rawURL string, headers map[string]string) func(context.Context) ([]byte, error) {
	return func(ctx context.Context) ([]byte, error) {
		if !IsWebURL(rawURL) {
			return nil, fmt.Errorf("无效的图片地址: %s", rawURL)
		}
		var lastErr error
		for attempt := 0; attempt < 3; attempt++ {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("User-Agent", defaultUA)
			req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8")
			for k, v := range headers {
				if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
					req.Header.Set(k, v)
				}
			}
			resp, err := s.runtime.host.client.Do(req)
			if err != nil {
				lastErr = err
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				continue
			}
			data, rErr := source.ReadLimit(resp.Body, maxImageBytes)
			_ = resp.Body.Close()
			if rErr == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return data, nil
			}
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
				if resp.StatusCode < 500 && resp.StatusCode != 429 {
					return nil, lastErr
				}
			} else {
				lastErr = rErr
			}
		}
		return nil, lastErr
	}
}

func mergeHeaders(base, extra map[string]string) map[string]string {
	if len(base) == 0 && len(extra) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// afpStreamProxy provides on-demand lazy episode resolution (calling rt.Play only when an episode is played)
// and transparent HLS (.m3u8 URI rewriting) + MP4 Range streaming with full custom header forwarding.
type afpStreamProxy struct {
	server  *http.Server
	base    string
	runtime *AFPRuntime
	client  *http.Client

	mu       sync.RWMutex
	episodes map[string]epTarget
	streams  map[string]AFPStream
	resolved map[string]string // epToken -> streamPath
}

type epTarget struct {
	dramaID   string
	episodeID string
}

func newAFPStreamProxy(rt *AFPRuntime) (*afpStreamProxy, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &afpStreamProxy{
		base:    "http://" + ln.Addr().String(),
		runtime: rt,
		client: &http.Client{
			Timeout: 0,
			Jar:     rt.host.jar,
		},
		episodes: map[string]epTarget{},
		streams:  map[string]AFPStream{},
		resolved: map[string]string{},
	}
	p.server = &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		Handler:           http.HandlerFunc(p.serveHTTP),
	}
	go func() { _ = p.server.Serve(ln) }()
	return p, nil
}

func (p *afpStreamProxy) EpisodeURL(dramaID, episodeID string) string {
	token := rand.Text()
	p.mu.Lock()
	p.episodes[token] = epTarget{dramaID: dramaID, episodeID: episodeID}
	p.mu.Unlock()
	return p.base + "/ep/" + token
}

// DirectURL registers an already-resolved remote video/HLS stream URL with custom headers on the local proxy.
func (p *afpStreamProxy) DirectURL(rawURL string, headers map[string]string) string {
	stream := AFPStream{URL: rawURL, Headers: headers}
	ext := detectStreamExt(stream)
	key := rand.Text()
	p.mu.Lock()
	p.streams[key] = stream
	p.mu.Unlock()
	return p.base + "/stream/" + key + ext
}

func (p *afpStreamProxy) Close() error {
	if p == nil || p.server == nil {
		return nil
	}
	return p.server.Close()
}

func (p *afpStreamProxy) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/ep/"):
		p.handleEpisode(w, r, strings.TrimPrefix(r.URL.Path, "/ep/"))
	case strings.HasPrefix(r.URL.Path, "/stream/"):
		p.handleStream(w, r, strings.TrimPrefix(r.URL.Path, "/stream/"))
	case r.URL.Path == "/seg":
		p.handleSegment(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (p *afpStreamProxy) handleEpisode(w http.ResponseWriter, r *http.Request, token string) {
	p.mu.RLock()
	target, ok := p.episodes[token]
	cachedPath := p.resolved[token]
	p.mu.RUnlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	if cachedPath != "" {
		http.Redirect(w, r, cachedPath, http.StatusFound)
		return
	}

	playRes, err := p.runtime.Play(r.Context(), target.dramaID, target.episodeID)
	if err != nil {
		http.Error(w, "play() 解析失败: "+err.Error(), http.StatusBadGateway)
		return
	}
	stream, ok := playRes.PrimaryStream()
	if !ok || !IsWebURL(stream.URL) {
		http.Error(w, "未获取到有效播放地址", http.StatusBadGateway)
		return
	}

	ext := detectStreamExt(stream)
	streamKey := rand.Text()
	streamPath := "/stream/" + streamKey + ext
	p.mu.Lock()
	p.streams[streamKey] = stream
	p.resolved[token] = streamPath
	p.mu.Unlock()

	http.Redirect(w, r, streamPath, http.StatusFound)
}

func detectStreamExt(stream AFPStream) string {
	f := strings.ToLower(strings.TrimSpace(stream.Format))
	if f == "hls" || f == "m3u8" {
		return ".m3u8"
	}
	if f == "mp4" || f == "webm" || f == "flv" || f == "mkv" {
		return "." + f
	}
	if u, err := url.Parse(stream.URL); err == nil {
		ext := strings.ToLower(path.Ext(u.Path))
		if ext == ".m3u8" || ext == ".mp4" || ext == ".webm" || ext == ".flv" || ext == ".mkv" || ext == ".mov" || ext == ".ts" {
			return ext
		}
	}
	if strings.Contains(strings.ToLower(stream.URL), ".m3u8") {
		return ".m3u8"
	}
	return ".mp4"
}

func (p *afpStreamProxy) handleStream(w http.ResponseWriter, r *http.Request, rest string) {
	key := strings.TrimSuffix(rest, path.Ext(rest))
	p.mu.RLock()
	stream, ok := p.streams[key]
	p.mu.RUnlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	p.proxyUpstream(w, r, stream.URL, stream.Headers, key)
}

func (p *afpStreamProxy) handleSegment(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("k")
	rawU := r.URL.Query().Get("u")
	uBytes, err := base64.RawURLEncoding.DecodeString(rawU)
	if err != nil {
		http.Error(w, "invalid url encoding", http.StatusBadRequest)
		return
	}
	targetURL := string(uBytes)
	if !IsWebURL(targetURL) {
		http.Error(w, "invalid target url", http.StatusBadRequest)
		return
	}
	p.mu.RLock()
	stream := p.streams[key]
	p.mu.RUnlock()
	p.proxyUpstream(w, r, targetURL, stream.Headers, key)
}

func (p *afpStreamProxy) proxyUpstream(w http.ResponseWriter, r *http.Request, targetURL string, headers map[string]string, streamKey string) {
	upReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	upReq.Header.Set("User-Agent", defaultUA)
	for k, v := range headers {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			upReq.Header.Set(k, v)
		}
	}
	if rng := r.Header.Get("Range"); rng != "" {
		upReq.Header.Set("Range", rng)
	}
	resp, err := p.client.Do(upReq)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	isM3U8 := strings.Contains(ct, "mpegurl") || strings.Contains(strings.ToLower(targetURL), ".m3u8")
	if isM3U8 && r.Method != http.MethodHead && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		rewritten := rewriteM3U8(string(raw), resp.Request.URL, streamKey)
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(rewritten)))
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, rewritten)
		return
	}

	for _, hdr := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
		if v := resp.Header.Get(hdr); v != "" {
			w.Header().Set(hdr, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, resp.Body)
	}
}

var m3u8URIAttrRe = regexp.MustCompile(`URI="([^"]+)"`)

func rewriteM3U8(playlist string, baseURL *url.URL, streamKey string) string {
	proxify := func(raw string) string {
		ref, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			return raw
		}
		abs := baseURL.ResolveReference(ref).String()
		return "/seg?k=" + url.QueryEscape(streamKey) + "&u=" + base64.RawURLEncoding.EncodeToString([]byte(abs))
	}

	var out strings.Builder
	sc := bufio.NewScanner(strings.NewReader(playlist))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			out.WriteString("\n")
		case strings.HasPrefix(trimmed, "#"):
			if strings.Contains(trimmed, `URI="`) {
				line = m3u8URIAttrRe.ReplaceAllStringFunc(line, func(m string) string {
					sub := m3u8URIAttrRe.FindStringSubmatch(m)
					if len(sub) < 2 {
						return m
					}
					return `URI="` + proxify(sub[1]) + `"`
				})
			}
			out.WriteString(line)
			out.WriteString("\n")
		default:
			out.WriteString(proxify(trimmed))
			out.WriteString("\n")
		}
	}
	return out.String()
}
