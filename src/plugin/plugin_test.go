package plugin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcxen/AGP/src/source"
)

const sampleCumAdapterMJS = `
const postHref = /<a\b[^>]*href\s*=\s*["']([^"']*\/post\/[^"']+)["'][^>]*>([\s\S]*?)<\/a>/gi
const mediaTag = /<(img|video|source)\b([^>]*)>/gi
const attribute = /([:\w-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')/gi

function decode(value) {
  return String(value || "").replace(/&amp;/gi, "&").replace(/&quot;/gi, '"')
}
function attrs(raw) {
  const result = {}
  attribute.lastIndex = 0
  for (let match; (match = attribute.exec(raw)); ) result[match[1].toLowerCase()] = decode(match[2] ?? match[3])
  return result
}
function absolute(raw, base) {
  const value = decode(raw).trim()
  if (!value || /^(?:javascript|data):/i.test(value)) return ""
  try { return new URL(value, base).href } catch { return "" }
}
function firstImage(fragment, base) {
  mediaTag.lastIndex = 0
  for (let match; (match = mediaTag.exec(fragment)); ) {
    const values = attrs(match[2])
    const src = values.src || values["data-src"]
    if (src) return absolute(src, base)
  }
  return ""
}
export function parseCreatorPage(html, baseURL) {
  const output = []
  const seen = new Set()
  postHref.lastIndex = 0
  for (let match; (match = postHref.exec(html)); ) {
    const url = absolute(match[1], baseURL)
    if (!url || seen.has(url)) continue
    seen.add(url)
    const id = url.split("/").filter(Boolean).pop() || String(output.length + 1)
    output.push({ id, url, cover: firstImage(match[2], baseURL), content: [], media: null })
  }
  return output
}
export function parseArticlePage(html, pageURL) {
  const media = []
  mediaTag.lastIndex = 0
  for (let match; (match = mediaTag.exec(html)); ) {
    const tag = match[1].toLowerCase()
    const values = attrs(match[2])
    const src = values.src || values["data-src"]
    const poster = absolute(values.poster || "", pageURL)
    if (tag === "video" && poster) media.push({ type: "image", url: poster, role: "poster", poster: "" })
    if (src) media.push({ type: tag === "img" ? "image" : "video", url: absolute(src, pageURL), poster, role: tag === "source" ? "video-source" : tag })
  }
  const content = [...html.matchAll(/<(?:p|figcaption)\b[^>]*>([\s\S]*?)<\/(?:p|figcaption)>/gi)]
    .map((m) => decode(m[1].replace(/<[^>]+>/g, " ")).trim())
    .filter(Boolean)
  return { media, content }
}
`

const sampleBarWidget = `<bar protocol-version="0" version="1.0.0" id="cum-st-media-groups"
     title="cum.st 媒体组" category="media" icon="gallery-vertical-end"
     description="将创作者页的文章解析为媒体组">
  <permissions>
    <network origin="https://cum.st" />
    <network origin="https://*.cum.st" />
  </permissions>
  <inputs>
    <input name="creator_url" type="text" label="创作者页面"
           default="https://cum.st/creators/onlyfans/64147867" required="true" />
  </inputs>
  <script><![CDATA[
    const nav = $ui.createNav("list");
    ` + sampleCumAdapterMJS + `
    export default { render() { return h("Text", {}, "ok"); } };
  ]]></script>
</bar>`

func TestParseBarAndRuntime(t *testing.T) {
	manifest, script, err := ParseBar([]byte(sampleBarWidget))
	if err != nil {
		t.Fatalf("ParseBar: %v", err)
	}
	if manifest.ID != "cum-st-media-groups" || manifest.Name != "cum.st 媒体组" {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
	if len(manifest.Origins) != 2 || manifest.DefaultInput().Default != "https://cum.st/creators/onlyfans/64147867" {
		t.Fatalf("unexpected origins/inputs: %+v", manifest)
	}

	rt, err := NewRuntime(script)
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}

	creatorHTML := `
		<a href="/creators/example/1/post/1001"><img src="/thumbs/1001.jpg"></a>
		<a href="/creators/example/1/post/1002"><img data-src="/thumbs/1002.jpg"></a>
	`
	groups, err := rt.ParseCreatorPage(context.Background(), creatorHTML, "https://cum.st/creators/example/1")
	if err != nil {
		t.Fatalf("ParseCreatorPage: %v", err)
	}
	if len(groups) != 2 || groups[0].ID != "1001" || groups[0].Cover != "https://cum.st/thumbs/1001.jpg" || groups[1].Cover != "https://cum.st/thumbs/1002.jpg" {
		t.Fatalf("unexpected groups: %+v", groups)
	}

	postHTML := `
		<img src="/media/one.jpg">
		<video poster="/media/poster.jpg" src="/media/two.mp4"><source src="/media/three.mp4"></video>
		<p>metadata only</p>
	`
	page, err := rt.ParseArticlePage(context.Background(), postHTML, "https://cum.st/creators/example/1/post/1001")
	if err != nil {
		t.Fatalf("ParseArticlePage: %v", err)
	}
	if len(page.Media) != 4 || page.Media[0].URL != "https://cum.st/media/one.jpg" || page.Media[1].Role != "poster" || page.Media[2].Type != "video" {
		t.Fatalf("unexpected article media: %+v", page.Media)
	}
	if len(page.Content) != 1 || page.Content[0] != "metadata only" {
		t.Fatalf("unexpected content: %+v", page.Content)
	}
}

func TestTypeScriptAdapterAndTimeout(t *testing.T) {
	tsAdapter := `
interface Group { id: string; url: string; cover: string }
export function parseCreatorPage(html: string, baseURL: string): Group[] {
  return [{ id: "ts1", url: new URL("/post/ts1", baseURL).href, cover: "" }];
}
export function parseArticlePage(html: string, pageURL: string) {
  return { media: [{ type: "image", url: new URL("/img.jpg", pageURL).href }], content: ["ts-ok"] };
}
`
	rt, err := NewRuntime(tsAdapter)
	if err != nil {
		t.Fatalf("NewRuntime TS: %v", err)
	}
	groups, err := rt.ParseCreatorPage(context.Background(), "", "https://example.com/u")
	if err != nil || len(groups) != 1 || groups[0].ID != "ts1" {
		t.Fatalf("TS parseCreatorPage failed: %+v, err=%v", groups, err)
	}

	// Verify infinite loop is interrupted cleanly.
	bad, err := NewRuntime(`
		function parseCreatorPage() { while (true) {} }
		function parseArticlePage() { return { media: [] }; }
	`)
	if err != nil {
		t.Fatalf("NewRuntime bad: %v", err)
	}
	bad.timeout = 80 * time.Millisecond
	if _, err := bad.ParseCreatorPage(context.Background(), "", "https://example.com"); err == nil {
		t.Fatal("expected timeout error for infinite loop")
	}
}

func TestWebURLValidation(t *testing.T) {
	for _, ok := range []string{
		"https://cum.st/creators/1",
		"https://cdn.other-host.com/media/a.mp4",
		"http://192.168.1.10:8080/creators/1",
		"http://localhost:3000/index.json",
	} {
		if !IsWebURL(ok) {
			t.Fatalf("expected valid web URL %q to be allowed", ok)
		}
	}
	for _, bad := range []string{
		"javascript:alert(1)",
		"file:///etc/passwd",
		"data:text/html,hi",
		"",
	} {
		if IsWebURL(bad) {
			t.Fatalf("non-web URL %q should be rejected", bad)
		}
	}
}

func TestFailedPluginOpenReturnsNilSource(t *testing.T) {
	manager := NewManager(t.TempDir())
	for _, fixture := range []struct{ name, code string }{
		{"offline.afplugin", `{"protocol":"afp1","manifest":{"id":"offline","type":"feed"},"code":"export default {home() {throw new Error('offline')}};"}`},
		{"invalid.mjs", sampleCumAdapterMJS},
	} {
		manifest, err := manager.SaveSource(fixture.name, fixture.code, "", "")
		if err != nil {
			t.Fatal(err)
		}
		feed, err := manager.Open(t.Context(), manifest.ID, "invalid", OpenOptions{})
		if err == nil || feed != nil {
			t.Fatalf("%s returned source %T with error %v", fixture.name, feed, err)
		}
	}
}

func TestEndToEndPluginManagerAndLazySource(t *testing.T) {
	var seenReferer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenReferer = r.Header.Get("Referer")
		switch r.URL.Path {
		case "/creators/demo":
			_, _ = w.Write([]byte(`<a href="/post/p1"><img src="/thumbs/p1.png"></a><a href="/post/p2"><img src="/thumbs/p2.png"></a>`))
		case "/post/p1":
			_, _ = w.Write([]byte(`<img src="/img/1.png"><video poster="/img/poster.png" src="/vid/clip.mp4"></video><p>海边日落</p>`))
		case "/thumbs/p1.png", "/thumbs/p2.png", "/img/1.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("PNGDATA"))
		case "/vid/clip.mp4":
			payload := []byte("0123456789ABCDEF")
			w.Header().Set("Content-Type", "video/mp4")
			if r.Header.Get("Range") == "bytes=4-7" {
				w.Header().Set("Content-Range", "bytes 4-7/16")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(payload[4:8])
				return
			}
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Build a local index.json + widget.bar with matching SHA-256.
	repoDir := t.TempDir()
	barContent := strings.ReplaceAll(sampleBarWidget, "https://cum.st", srv.URL)
	barContent = strings.ReplaceAll(barContent, "https://*.cum.st", srv.URL)
	barPath := filepath.Join(repoDir, "widgets", "demo", "widget.bar")
	_ = os.MkdirAll(filepath.Dir(barPath), 0o755)
	_ = os.WriteFile(barPath, []byte(barContent), 0o644)

	sha := SHA256Hex([]byte(barContent))
	indexJSON := fmt.Sprintf(`{"version":1,"widgets":[{"id":"cum-st-media-groups","name":"demo","file":"widgets/demo/widget.bar","sha256":"%s"}]}`, sha)
	indexPath := filepath.Join(repoDir, "index.json")
	_ = os.WriteFile(indexPath, []byte(indexJSON), 0o644)

	mgr := NewManager(filepath.Join(t.TempDir(), "plugins"))
	installed, err := mgr.InstallFile(context.Background(), indexPath)
	if err != nil {
		t.Fatalf("InstallFile index.json: %v", err)
	}
	if len(installed) != 1 || installed[0].ID != "cum-st-media-groups" {
		t.Fatalf("unexpected installed list: %+v", installed)
	}

	// Open the installed plugin against our mock creator page.
	src, err := mgr.Open(context.Background(), installed[0].ID, srv.URL+"/creators/demo", OpenOptions{AllowLoopback: true})
	if err != nil {
		t.Fatalf("mgr.Open: %v", err)
	}
	defer src.Close()

	items, err := src.List(context.Background(), ".")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 2 || !items[0].Lazy || items[0].Group != "p1" || items[1].Group != "p2" {
		t.Fatalf("unexpected initial lazy groups: %+v", items)
	}

	// Expand group p1 lazily -> 1 image + 1 video (poster skipped when video present).
	expanded, err := src.(source.GroupExpander).ExpandGroup(context.Background(), "p1")
	if err != nil {
		t.Fatalf("ExpandGroup: %v", err)
	}
	if len(expanded) != 2 || expanded[0].Kind != source.Image || expanded[1].Kind != source.Video {
		t.Fatalf("unexpected expanded group: %+v", expanded)
	}
	if expanded[0].Group != "p1" || expanded[1].Group != "p1" {
		t.Fatalf("expanded items must keep Group=p1: %+v", expanded)
	}

	// Image Read(ctx) fetches bytes with Referer.
	imgBytes, err := expanded[0].Read(context.Background())
	if err != nil || string(imgBytes) != "PNGDATA" {
		t.Fatalf("image Read = %q, err=%v", string(imgBytes), err)
	}
	if seenReferer != srv.URL+"/" {
		t.Fatalf("referer = %q, want %q", seenReferer, srv.URL+"/")
	}

	// Video URI streams through loopback proxy with Range forwarding.
	req, _ := http.NewRequest(http.MethodGet, expanded[1].URI, nil)
	req.Header.Set("Range", "bytes=4-7")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("proxy range request: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(body) != "4567" {
		t.Fatalf("proxy range status=%d body=%q, want 206 '4567'", resp.StatusCode, string(body))
	}
}

func TestRealMoeJSRepoCumStFixtureIfPresent(t *testing.T) {
	barPath := "/Users/mcx/Documents/OpenSpring/moejs-media-plugins/widgets/cum-st/widget.bar"
	data, err := os.ReadFile(barPath)
	if err != nil {
		t.Skip("local moejs-media-plugins repo not present")
	}
	manifest, script, err := ParseBar(data)
	if err != nil {
		t.Fatalf("ParseBar real widget.bar: %v", err)
	}
	rt, err := NewRuntime(script)
	if err != nil {
		t.Fatalf("NewRuntime real widget.bar: %v", err)
	}
	creatorFixture, err := os.ReadFile("/Users/mcx/Documents/OpenSpring/moejs-media-plugins/tests/fixtures/cum-page.html")
	if err != nil {
		t.Fatalf("read creator fixture: %v", err)
	}
	postFixture, err := os.ReadFile("/Users/mcx/Documents/OpenSpring/moejs-media-plugins/tests/fixtures/cum-post.html")
	if err != nil {
		t.Fatalf("read post fixture: %v", err)
	}
	groups, err := rt.ParseCreatorPage(context.Background(), string(creatorFixture), manifest.DefaultInput().Default)
	if err != nil || len(groups) != 2 || groups[0].ID != "1001" {
		t.Fatalf("real widget.bar ParseCreatorPage failed: %+v, err=%v", groups, err)
	}
	page, err := rt.ParseArticlePage(context.Background(), string(postFixture), groups[0].URL)
	if err != nil || len(page.Media) != 4 || page.Media[2].URL != "https://cum.st/media/two.mp4" {
		t.Fatalf("real widget.bar ParseArticlePage failed: %+v, err=%v", page, err)
	}
}
