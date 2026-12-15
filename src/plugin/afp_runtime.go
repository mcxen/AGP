package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
)

// AFPCategory describes one browseable category / tab returned by home().
type AFPCategory struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	IsHome bool   `json:"isHome,omitempty"`
}

// AFPItem describes one media entry (video, short drama, comic, album) in home/category/search feeds.
type AFPItem struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	Cover        string            `json:"cover,omitempty"`
	CoverHeaders map[string]string `json:"coverHeaders,omitempty"`
	Remarks      string            `json:"remarks,omitempty"`
	Author       string            `json:"author,omitempty"`
	Tags         []string          `json:"tags,omitempty"`
}

// AFPListResult is returned by home(), category(), and search().
type AFPListResult struct {
	Categories []AFPCategory `json:"categories,omitempty"`
	Items      []AFPItem     `json:"items"`
	Page       int           `json:"page,omitempty"`
	HasMore    bool          `json:"hasMore,omitempty"`
}

// AFPEpisode describes one episode (for video/shortdrama) or chapter (for comic).
type AFPEpisode struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Index int    `json:"index,omitempty"`
}

// AFPLine describes one playback source line containing episodes.
type AFPLine struct {
	Name     string       `json:"name"`
	Episodes []AFPEpisode `json:"episodes"`
}

// AFPMediaItem describes one direct image or video item inside a mixed-media post/group.
type AFPMediaItem struct {
	Type    string            `json:"type"` // "image" or "video"
	URL     string            `json:"url"`
	Name    string            `json:"name,omitempty"`
	Cover   string            `json:"cover,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

// AFPDetailResult is returned by detail({ id }).
type AFPDetailResult struct {
	ID           string            `json:"id,omitempty"`
	Title        string            `json:"title,omitempty"`
	Cover        string            `json:"cover,omitempty"`
	CoverHeaders map[string]string `json:"coverHeaders,omitempty"`
	Desc         string            `json:"desc,omitempty"`
	Media        []AFPMediaItem    `json:"media,omitempty"`
	Lines        []AFPLine         `json:"lines,omitempty"`
	Episodes     []AFPEpisode      `json:"episodes,omitempty"`
	Chapters     []AFPEpisode      `json:"chapters,omitempty"`
}

// AllEpisodes returns the primary ordered list of episodes/chapters from a detail result.
func (d AFPDetailResult) AllEpisodes() []AFPEpisode {
	for _, line := range d.Lines {
		if len(line.Episodes) > 0 {
			return line.Episodes
		}
	}
	if len(d.Episodes) > 0 {
		return d.Episodes
	}
	return d.Chapters
}

// AFPStream describes one playable video/HLS stream returned by play().
type AFPStream struct {
	Name    string            `json:"name,omitempty"`
	URL     string            `json:"url"`
	Format  string            `json:"format,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

// AFPPlayResult is returned by play({ dramaId, episodeId }).
type AFPPlayResult struct {
	Streams []AFPStream       `json:"streams,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

// PrimaryStream picks the best playable stream URL and its HTTP headers.
func (p AFPPlayResult) PrimaryStream() (AFPStream, bool) {
	for _, s := range p.Streams {
		if strings.TrimSpace(s.URL) != "" && !audioOnly(s.URL, s.Format) {
			if len(s.Headers) == 0 && len(p.Headers) > 0 {
				s.Headers = p.Headers
			}
			return s, true
		}
	}
	if strings.TrimSpace(p.URL) != "" && !audioOnly(p.URL, "") {
		return AFPStream{URL: strings.TrimSpace(p.URL), Headers: p.Headers}, true
	}
	return AFPStream{}, false
}

// AFPPageImage describes one comic/photo-set image returned by pages().
type AFPPageImage struct {
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
}

// UnmarshalJSON accepts either a plain URL string or an object { url, headers }.
func (img *AFPPageImage) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) == nil {
		img.URL = strings.TrimSpace(s)
		return nil
	}
	var obj struct {
		URL     string            `json:"url"`
		Src     string            `json:"src"`
		Headers map[string]string `json:"headers"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	img.URL = strings.TrimSpace(obj.URL)
	if img.URL == "" {
		img.URL = strings.TrimSpace(obj.Src)
	}
	img.Headers = obj.Headers
	return nil
}

// AFPPagesResult is returned by pages({ mangaId, chapterId }).
type AFPPagesResult struct {
	Headers map[string]string `json:"headers,omitempty"`
	Images  []AFPPageImage    `json:"images"`
}

// AFPRuntime executes an AcayFlower afp1 (or converted idj1) plugin inside pure-Go goja.
type AFPRuntime struct {
	mu       sync.Mutex
	vm       *goja.Runtime
	host     *afpHost
	exported *goja.Object
	timeout  time.Duration

	methods map[string]goja.Callable
}

const afpCallTimeout = 30 * time.Second

// NewAFPRuntime compiles and loads an afp1 / idj1 plugin script with optional host settings.
func NewAFPRuntime(code string) (*AFPRuntime, error) {
	return NewAFPRuntimeWithSettings(code, nil)
}

// NewAFPRuntimeWithSettings compiles an afp1 plugin script with pre-populated host.settings values.
func NewAFPRuntimeWithSettings(code string, settings map[string]any) (*AFPRuntime, error) {
	cleaned := preprocessScript(code)
	vm := goja.New()
	host := newAFPHost()
	for k, v := range settings {
		host.settings[k] = v
	}
	host.install(vm)

	r := &AFPRuntime{
		vm:      vm,
		host:    host,
		timeout: afpCallTimeout,
		methods: map[string]goja.Callable{},
	}

	if _, err := r.runWithTimeout(context.Background(), func() (goja.Value, error) {
		return vm.RunString(cleaned)
	}); err != nil {
		return nil, fmt.Errorf("编译 afp1 插件脚本失败: %w", err)
	}

	def := vm.Get("__defaultExport")
	if def != nil && !goja.IsUndefined(def) && !goja.IsNull(def) {
		r.exported = def.ToObject(vm)
	}

	for _, name := range []string{"home", "category", "search", "detail", "play", "pages"} {
		if r.exported != nil {
			if fn, ok := goja.AssertFunction(r.exported.Get(name)); ok {
				r.methods[name] = fn
				continue
			}
		}
		if fn, ok := goja.AssertFunction(vm.Get(name)); ok {
			r.methods[name] = fn
		}
	}

	if len(r.methods) == 0 {
		return nil, errors.New("afp1 插件必须导出至少一个媒体方法（home / category / search / detail / play / pages）")
	}
	return r, nil
}

// HasMethod reports whether the plugin exports the named afp1 capability.
func (r *AFPRuntime) HasMethod(name string) bool {
	_, ok := r.methods[name]
	return ok
}

// Capabilities lists the exported afp1 methods in canonical order.
func (r *AFPRuntime) Capabilities() []string {
	var caps []string
	for _, name := range []string{"home", "category", "search", "detail", "play", "pages"} {
		if _, ok := r.methods[name]; ok {
			caps = append(caps, name)
		}
	}
	return caps
}

func (r *AFPRuntime) Home(ctx context.Context) (AFPListResult, error) {
	var out AFPListResult
	err := r.callMethod(ctx, "home", map[string]any{"page": 1}, &out)
	return out, err
}

func (r *AFPRuntime) Category(ctx context.Context, catID string, page int) (AFPListResult, error) {
	if page <= 0 {
		page = 1
	}
	var out AFPListResult
	err := r.callMethod(ctx, "category", map[string]any{"id": catID, "category": catID, "page": page}, &out)
	return out, err
}

func (r *AFPRuntime) Search(ctx context.Context, keyword string, page int) (AFPListResult, error) {
	if page <= 0 {
		page = 1
	}
	var out AFPListResult
	err := r.callMethod(ctx, "search", map[string]any{"keyword": keyword, "query": keyword, "page": page}, &out)
	return out, err
}

func (r *AFPRuntime) Detail(ctx context.Context, id string) (AFPDetailResult, error) {
	var out AFPDetailResult
	err := r.callMethod(ctx, "detail", map[string]any{"id": id, "dramaId": id, "mangaId": id}, &out)
	return out, err
}

func (r *AFPRuntime) Play(ctx context.Context, dramaID, episodeID string) (AFPPlayResult, error) {
	var out AFPPlayResult
	err := r.callMethod(ctx, "play", map[string]any{
		"id":        episodeID,
		"dramaId":   dramaID,
		"episodeId": episodeID,
	}, &out)
	return out, err
}

func (r *AFPRuntime) Pages(ctx context.Context, mangaID, chapterID string) (AFPPagesResult, error) {
	var out AFPPagesResult
	err := r.callMethod(ctx, "pages", map[string]any{
		"id":        chapterID,
		"mangaId":   mangaID,
		"chapterId": chapterID,
	}, &out)
	return out, err
}

func (r *AFPRuntime) callMethod(ctx context.Context, name string, arg map[string]any, dst any) error {
	fn, ok := r.methods[name]
	if !ok {
		return fmt.Errorf("插件未实现 %s() 方法", name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}
	r.host.ctx = ctx
	defer func() { r.host.ctx = context.Background() }()

	argVal, err := encodeToGoja(r.vm, arg)
	if err != nil {
		argVal = r.vm.NewObject()
	}
	thisVal := goja.Undefined()
	if r.exported != nil {
		thisVal = r.exported
	}

	val, err := r.runWithTimeout(ctx, func() (goja.Value, error) {
		return fn(thisVal, argVal)
	})
	if err != nil {
		return fmt.Errorf("%s() 执行失败: %w", name, err)
	}

	// Unwrap settled JS Promise returned by async functions.
	if val != nil && !goja.IsUndefined(val) && !goja.IsNull(val) {
		if p, ok := val.Export().(*goja.Promise); ok {
			switch p.State() {
			case goja.PromiseStateFulfilled:
				val = p.Result()
			case goja.PromiseStateRejected:
				reason := p.Result()
				if reason != nil {
					return fmt.Errorf("%s() 异常: %s", name, reason.String())
				}
				return fmt.Errorf("%s() Promise 被拒绝", name)
			case goja.PromiseStatePending:
				return fmt.Errorf("%s() 返回了未完成的异步 Promise", name)
			}
		}
	}

	if err := decodeGojaValue(r.vm, val, dst); err != nil {
		return fmt.Errorf("%s() 返回数据解析失败: %w", name, err)
	}
	return nil
}

func (r *AFPRuntime) runWithTimeout(ctx context.Context, fn func() (goja.Value, error)) (goja.Value, error) {
	r.vm.ClearInterrupt()
	done := make(chan struct{})
	timer := time.AfterFunc(r.timeout, func() {
		r.vm.Interrupt("afp1 plugin script timeout")
	})
	go func() {
		select {
		case <-ctx.Done():
			r.vm.Interrupt("afp1 plugin script cancelled")
		case <-done:
		}
	}()
	defer func() {
		timer.Stop()
		close(done)
		r.vm.ClearInterrupt()
	}()
	return fn()
}
