package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
)

// MediaEntry represents a single parsed media entry returned by parseArticlePage.
type MediaEntry struct {
	Type   string `json:"type"`   // "image" or "video"
	URL    string `json:"url"`
	Poster string `json:"poster,omitempty"`
	Role   string `json:"role,omitempty"`
}

// CreatorGroup represents one post/article media group returned by parseCreatorPage.
type CreatorGroup struct {
	ID      string       `json:"id"`
	URL     string       `json:"url"`
	Cover   string       `json:"cover,omitempty"`
	Content []string     `json:"content,omitempty"`
	Media   []MediaEntry `json:"media,omitempty"`
}

// ArticlePage represents the parsed result of parseArticlePage(html, pageURL).
type ArticlePage struct {
	Media   []MediaEntry `json:"media"`
	Content []string     `json:"content,omitempty"`
}

// Runtime executes a single MoeJS media plugin adapter inside a sandboxed pure-Go goja VM.
type Runtime struct {
	mu      sync.Mutex
	vm      *goja.Runtime
	timeout time.Duration

	fnCreator   goja.Callable
	fnArticle   goja.Callable
	fnNormalize goja.Callable
}

const defaultCallTimeout = 15 * time.Second

// NewRuntime compiles and loads a MoeJS adapter script (.mjs/.js/.ts or <script> from .bar).
func NewRuntime(script string) (*Runtime, error) {
	cleaned := preprocessScript(script)
	vm := goja.New()
	installSandboxGlobals(vm)

	r := &Runtime{vm: vm, timeout: defaultCallTimeout}
	if _, err := r.runWithTimeout(context.Background(), func() (goja.Value, error) {
		return vm.RunString(cleaned)
	}); err != nil {
		return nil, fmt.Errorf("加载插件脚本失败: %w", err)
	}

	r.fnCreator, _ = goja.AssertFunction(vm.Get("parseCreatorPage"))
	r.fnArticle, _ = goja.AssertFunction(vm.Get("parseArticlePage"))
	r.fnNormalize, _ = goja.AssertFunction(vm.Get("normalizeGroup"))

	if r.fnCreator == nil || r.fnArticle == nil {
		return nil, errors.New("插件必须定义 parseCreatorPage(html, baseURL) 和 parseArticlePage(html, pageURL)")
	}
	return r, nil
}

// ParseCreatorPage invokes the plugin's parseCreatorPage(html, baseURL).
func (r *Runtime) ParseCreatorPage(ctx context.Context, html, baseURL string) ([]CreatorGroup, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	val, err := r.runWithTimeout(ctx, func() (goja.Value, error) {
		return r.fnCreator(goja.Undefined(), r.vm.ToValue(html), r.vm.ToValue(baseURL))
	})
	if err != nil {
		return nil, fmt.Errorf("parseCreatorPage 执行失败: %w", err)
	}
	var groups []CreatorGroup
	if err := decodeGojaValue(r.vm, val, &groups); err != nil {
		return nil, fmt.Errorf("parseCreatorPage 返回格式无效: %w", err)
	}
	return groups, nil
}

// ParseArticlePage invokes the plugin's parseArticlePage(html, pageURL).
func (r *Runtime) ParseArticlePage(ctx context.Context, html, pageURL string) (ArticlePage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	val, err := r.runWithTimeout(ctx, func() (goja.Value, error) {
		return r.fnArticle(goja.Undefined(), r.vm.ToValue(html), r.vm.ToValue(pageURL))
	})
	if err != nil {
		return ArticlePage{}, fmt.Errorf("parseArticlePage 执行失败: %w", err)
	}
	var page ArticlePage
	if err := decodeGojaValue(r.vm, val, &page); err != nil {
		return ArticlePage{}, fmt.Errorf("parseArticlePage 返回格式无效: %w", err)
	}
	return page, nil
}

// NormalizeGroup invokes optional normalizeGroup(group, page) if defined, else merges in Go.
func (r *Runtime) NormalizeGroup(ctx context.Context, g CreatorGroup, page ArticlePage) (CreatorGroup, error) {
	if r.fnNormalize == nil {
		return defaultNormalizeGroup(g, page), nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	gVal, err := encodeToGoja(r.vm, g)
	if err != nil {
		return defaultNormalizeGroup(g, page), nil
	}
	pVal, err := encodeToGoja(r.vm, page)
	if err != nil {
		return defaultNormalizeGroup(g, page), nil
	}
	val, err := r.runWithTimeout(ctx, func() (goja.Value, error) {
		return r.fnNormalize(goja.Undefined(), gVal, pVal)
	})
	if err != nil {
		return defaultNormalizeGroup(g, page), nil
	}
	var out CreatorGroup
	if err := decodeGojaValue(r.vm, val, &out); err != nil {
		return defaultNormalizeGroup(g, page), nil
	}
	return out, nil
}

func defaultNormalizeGroup(g CreatorGroup, page ArticlePage) CreatorGroup {
	cover := g.Cover
	if cover == "" {
		for _, m := range page.Media {
			if m.URL != "" {
				cover = m.URL
				break
			}
		}
	}
	return CreatorGroup{
		ID:      g.ID,
		URL:     g.URL,
		Cover:   cover,
		Media:   page.Media,
		Content: page.Content,
	}
}

func (r *Runtime) runWithTimeout(ctx context.Context, fn func() (goja.Value, error)) (goja.Value, error) {
	r.vm.ClearInterrupt()
	done := make(chan struct{})
	timer := time.AfterFunc(r.timeout, func() {
		r.vm.Interrupt("plugin script timeout")
	})
	go func() {
		select {
		case <-ctx.Done():
			r.vm.Interrupt("plugin script cancelled")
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

func decodeGojaValue(vm *goja.Runtime, val goja.Value, dst any) error {
	if val == nil || goja.IsUndefined(val) || goja.IsNull(val) {
		return nil
	}
	jsonObj := vm.Get("JSON").ToObject(vm)
	stringify, ok := goja.AssertFunction(jsonObj.Get("stringify"))
	if !ok {
		return errors.New("JSON.stringify unavailable")
	}
	strVal, err := stringify(jsonObj, val)
	if err != nil {
		return err
	}
	if goja.IsUndefined(strVal) {
		return nil
	}
	return json.Unmarshal([]byte(strVal.String()), dst)
}

func encodeToGoja(vm *goja.Runtime, src any) (goja.Value, error) {
	raw, err := json.Marshal(src)
	if err != nil {
		return nil, err
	}
	jsonObj := vm.Get("JSON").ToObject(vm)
	parse, ok := goja.AssertFunction(jsonObj.Get("parse"))
	if !ok {
		return nil, errors.New("JSON.parse unavailable")
	}
	return parse(jsonObj, vm.ToValue(string(raw)))
}

// installSandboxGlobals registers Web URL constructor, String.prototype.matchAll polyfill,
// and harmless MoeJS widget UI stubs ($ui, $metrix, h) so both .mjs adapters and .bar widgets load cleanly.
func installSandboxGlobals(vm *goja.Runtime) {
	_ = vm.Set("URL", func(call goja.ConstructorCall) *goja.Object {
		raw := ""
		if len(call.Arguments) > 0 {
			raw = call.Arguments[0].String()
		}
		var parsed *url.URL
		var err error
		if len(call.Arguments) > 1 && !goja.IsUndefined(call.Arguments[1]) && !goja.IsNull(call.Arguments[1]) {
			baseStr := call.Arguments[1].String()
			base, bErr := url.Parse(baseStr)
			if bErr != nil {
				panic(vm.NewTypeError("Invalid base URL: %s", baseStr))
			}
			rel, rErr := url.Parse(raw)
			if rErr != nil {
				panic(vm.NewTypeError("Invalid URL: %s", raw))
			}
			parsed = base.ResolveReference(rel)
		} else {
			parsed, err = url.Parse(raw)
			if err != nil || parsed.Scheme == "" {
				panic(vm.NewTypeError("Invalid URL: %s", raw))
			}
		}
		obj := call.This
		href := parsed.String()
		_ = obj.Set("href", href)
		_ = obj.Set("protocol", parsed.Scheme+":")
		_ = obj.Set("host", parsed.Host)
		_ = obj.Set("hostname", parsed.Hostname())
		_ = obj.Set("port", parsed.Port())
		_ = obj.Set("pathname", parsed.Path)
		if parsed.RawQuery != "" {
			_ = obj.Set("search", "?"+parsed.RawQuery)
		} else {
			_ = obj.Set("search", "")
		}
		if parsed.Fragment != "" {
			_ = obj.Set("hash", "#"+parsed.Fragment)
		} else {
			_ = obj.Set("hash", "")
		}
		_ = obj.Set("origin", parsed.Scheme+"://"+parsed.Host)
		_ = obj.Set("toString", func(goja.FunctionCall) goja.Value { return vm.ToValue(href) })
		return nil
	})

	// Polyfill String.prototype.matchAll if absent, and provide harmless MoeJS widget stubs.
	_, _ = vm.RunString(`
		if (!String.prototype.matchAll) {
			String.prototype.matchAll = function(re) {
				var flags = re.flags || (re.global ? "g" : "") + (re.ignoreCase ? "i" : "") + (re.multiline ? "m" : "");
				if (flags.indexOf("g") === -1) throw new TypeError("matchAll requires global RegExp");
				var clone = new RegExp(re.source, flags);
				var str = String(this);
				var out = [];
				var m;
				while ((m = clone.exec(str)) !== null) {
					out.push(m);
					if (m[0] === "") clone.lastIndex++;
				}
				return out;
			};
		}
		var $ui = {
			createNav: function() {
				return { push: function(){}, pop: function(){}, replace: function(){}, current: function(){ return null; } };
			}
		};
		var $metrix = { invalidate: function(){} };
		function h() { return null; }
		var console = { log: function(){}, warn: function(){}, error: function(){} };
	`)
}

var (
	exportDeclRe    = regexp.MustCompile(`(?m)^\s*export\s+(async\s+)?(function|const|let|var|class)\b`)
	exportDefaultRe = regexp.MustCompile(`(?m)^\s*export\s+default\b`)
	exportListRe    = regexp.MustCompile(`(?m)^\s*export\s*\{[^}]*\}\s*;?\s*$`)
	importLineRe    = regexp.MustCompile(`(?m)^\s*import\s+[^\n;]+;?\s*$`)
	tsInterfaceRe   = regexp.MustCompile(`(?m)^\s*(?:export\s+)?interface\s+\w+\s*\{[^}]*\}\s*;?`)
	tsTypeAliasRe   = regexp.MustCompile(`(?m)^\s*(?:export\s+)?type\s+\w+\s*=[^\n;]+;?\s*$`)
	tsFuncSigRe     = regexp.MustCompile(`(\bfunction\s+\w+\s*)\(([^)]*)\)(?:\s*:\s*[^{)\n]+)?(\s*\{)`)
	tsParamItemRe   = regexp.MustCompile(`(\w+)\s*\??:\s*[^,=)]+`)
)

// preprocessScript converts ES Module / lightweight TypeScript syntax into plain script code runnable in goja.
func preprocessScript(src string) string {
	s := strings.ReplaceAll(src, "\r\n", "\n")
	// Remove static import lines (adapters are pure functions; host provides runtime).
	s = importLineRe.ReplaceAllString(s, "")
	// Strip simple TypeScript interfaces/type aliases if a .ts file is loaded.
	s = tsInterfaceRe.ReplaceAllString(s, "")
	s = tsTypeAliasRe.ReplaceAllString(s, "")
	// Convert "export function/const/let/var/class" -> plain declaration.
	s = exportDeclRe.ReplaceAllString(s, "$1$2")
	// Convert "export default ..." -> "var __defaultExport = ..."
	s = exportDefaultRe.ReplaceAllString(s, "var __defaultExport =")
	// Remove bare "export { ... }".
	s = exportListRe.ReplaceAllString(s, "")
	// Strip TypeScript parameter and return annotations only on function declarations (never touching object literals).
	s = tsFuncSigRe.ReplaceAllStringFunc(s, func(sig string) string {
		m := tsFuncSigRe.FindStringSubmatch(sig)
		if len(m) < 4 {
			return sig
		}
		params := tsParamItemRe.ReplaceAllString(m[2], "$1")
		return m[1] + "(" + params + ")" + m[3]
	})
	return s
}
