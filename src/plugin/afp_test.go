package plugin

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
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

func TestAllConvertedIDJPluginsCompileInAFPRuntime(t *testing.T) {
	indexPath := filepath.Join("..", "..", "plugins", "idj-afp1", "index.json")
	idxData, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read converted index.json: %v", err)
	}
	var idx AFPIndex
	if err := json.Unmarshal(idxData, &idx); err != nil {
		t.Fatalf("unmarshal index.json: %v", err)
	}
	if idx.Protocol != ProtocolAFP1 || len(idx.Plugins) != 74 {
		t.Fatalf("unexpected converted index: protocol=%q count=%d", idx.Protocol, len(idx.Plugins))
	}

	entries, err := ParseIndex(idxData, indexPath)
	if err != nil || len(entries) != 68 {
		t.Fatalf("ParseIndex(afp1) = %d, err=%v", len(entries), err)
	}

	for _, e := range entries {
		if MediaType(e.Type, "") == "" {
			t.Fatalf("unsupported media type in converted index: %s %s", e.ID, e.Type)
		}
		raw, err := os.ReadFile(e.FileURL)
		if err != nil {
			t.Fatalf("read %s: %v", e.FileURL, err)
		}
		pkg, err := ParseAFP(raw)
		if err != nil {
			t.Fatalf("ParseAFP(%s): %v", e.ID, err)
		}
		rt, err := NewAFPRuntime(pkg.Code)
		if err != nil {
			t.Fatalf("NewAFPRuntime(%s): %v", e.ID, err)
		}
		if len(rt.Capabilities()) == 0 {
			t.Fatalf("plugin %s exported zero capabilities", e.ID)
		}
	}
}

func TestAFPRuntimeHostAPIsAndLazyHLSProxy(t *testing.T) {
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	_, _ = gz.Write([]byte(`{"ok":true,"msg":"gunzip-works"}`))
	_ = gz.Close()
	gzB64 := base64.StdEncoding.EncodeToString(gzBuf.Bytes())

	var seenPlayHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/home":
			_, _ = w.Write([]byte(`<div class="card" data-id="d1"><h3>第一部短剧</h3><img src="/cover/d1.png"><span>更新全60集</span></div>`))
		case "/cat/hot":
			_, _ = w.Write([]byte(`<div class="card" data-id="d2"><h3>热门剧集</h3><img src="/cover/d2.png"></div>`))
		case "/detail/d1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"title": "第一部短剧",
				"desc":  "高能反转短剧正文简介",
				"lines": []map[string]any{
					{"name": "主线", "episodes": []map[string]any{{"id": "ep1", "name": "第1集"}, {"id": "ep2", "name": "第2集"}}},
				},
			})
		case "/play/ep1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"streams": []map[string]any{{
					"name":    "超清",
					"url":     "http://" + r.Host + "/hls/master.m3u8",
					"format":  "hls",
					"headers": map[string]string{"Referer": "https://cdn-ref.example/", "X-Token": "afp1-secret"},
				}},
			})
		case "/hls/master.m3u8":
			seenPlayHeaders = r.Header.Clone()
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:5.0,\nseg1.ts\n"))
		case "/hls/seg1.ts":
			seenPlayHeaders = r.Header.Clone()
			_, _ = w.Write([]byte("TS-SEGMENT-BYTES"))
		case "/cover/d1.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("COVERPNG"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	afpCode := fmt.Sprintf(`
	export default {
		async home() {
			// Verify host.crypto & host.codec & host.storage & host.html
			const hash = host.crypto.sha256("afp1");
			const unzip = JSON.parse(host.codec.gunzip(%q));
			const enc = host.crypto.aes({
				op: "encrypt", mode: "cbc", padding: "pkcs7",
				key: "0123456789abcdef", keyEncoding: "utf8",
				iv: "abcdef9876543210", ivEncoding: "utf8",
				data: unzip.msg, in: "utf8", out: "hex"
			});
			const dec = host.crypto.aes({
				op: "decrypt", mode: "cbc", padding: "pkcs7",
				key: "0123456789abcdef", keyEncoding: "utf8",
				iv: "abcdef9876543210", ivEncoding: "utf8",
				data: enc, in: "hex", out: "utf8"
			});
			host.storage.set("verify", hash + ":" + dec);
			const res = await host.http.get(%q + "/home");
			const doc = host.html.parse(res.body);
			const items = doc.select(".card").map(el => ({
				id: el.attr("data-id"),
				title: el.selectFirst("h3").text(),
				cover: host.url.resolve(%q + "/", el.selectFirst("img").attr("src")),
				remarks: host.storage.get("verify")
			}));
			return {
				categories: [{ id: "hot", name: "热门" }],
				items: items,
				hasMore: false
			};
		},
		async category(args) {
			const res = await host.http.get(%q + "/cat/" + args.id);
			const doc = host.html.parse(res.body);
			return { items: doc.select(".card").map(el => ({ id: el.attr("data-id"), title: el.selectFirst("h3").text() })) };
		},
		async detail(args) {
			const res = await host.http.request({ url: %q + "/detail/" + args.id, responseType: "json" });
			return res.body;
		},
		async play(args) {
			const res = await host.http.request({ url: %q + "/play/" + args.episodeId, responseType: "json" });
			return res.body;
		}
	};
	`, gzB64, srv.URL, srv.URL, srv.URL, srv.URL, srv.URL)

	pkg := &AFPPackage{
		Protocol: ProtocolAFP1,
		Manifest: AFPManifest{Protocol: ProtocolAFP1, ID: "demo-drama", Name: "短剧测试", Type: "shortdrama"},
		Code:     afpCode,
	}
	src, err := OpenAFPMediaSource(context.Background(), pkg, "")
	if err != nil {
		t.Fatalf("OpenAFPMediaSource: %v", err)
	}
	defer src.Close()

	rootItems, err := src.List(context.Background(), ".")
	if err != nil {
		t.Fatalf("List root: %v", err)
	}
	if len(rootItems) != 2 || rootItems[0].Kind != source.Folder || rootItems[0].ID != "cat/hot" || !rootItems[1].Lazy {
		t.Fatalf("unexpected root items: %+v", rootItems)
	}

	// Expand shortdrama -> returns 2 lazy episode video items WITHOUT calling play() yet!
	eps, err := src.ExpandGroup(context.Background(), "d1")
	if err != nil {
		t.Fatalf("ExpandGroup: %v", err)
	}
	if len(eps) != 2 || eps[0].Kind != source.Video || eps[0].Desc != "高能反转短剧正文简介" {
		t.Fatalf("unexpected episodes: %+v", eps)
	}

	// Request episode 1 through local proxy -> triggers play() + HLS m3u8 URI rewrite + custom Referer/X-Token!
	resp, err := http.Get(eps[0].URI)
	if err != nil {
		t.Fatalf("GET ep1 proxy: %v", err)
	}
	m3u8Bytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(m3u8Bytes), "/seg?k=") {
		t.Fatalf("unexpected rewritten m3u8 (status=%d): %s", resp.StatusCode, string(m3u8Bytes))
	}
	if seenPlayHeaders.Get("Referer") != "https://cdn-ref.example/" || seenPlayHeaders.Get("X-Token") != "afp1-secret" {
		t.Fatalf("custom headers missing on upstream request: %+v", seenPlayHeaders)
	}
}

func TestBuiltinCumPluginAndCustomCreatorParam(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/patreon/user/6255090/posts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total": 1,
				"posts": []map[string]any{{
					"id":          "158972241",
					"title":       "Lake Merianor Multi-Aspect",
					"captionText": "Full lore description from patreon/6255090",
					"tags":        []string{"lore", "landscape"},
					"attachments": []map[string]any{
						{
							"storageKey":       "hash-portrait",
							"kind":             "image",
							"mimeType":         "image/png",
							"originalFilename": "tall.png",
							"variants":         []map[string]any{{"name": "original.png"}},
						},
						{
							"storageKey":       "hash-video",
							"kind":             "video",
							"mimeType":         "video/mp4",
							"originalFilename": "clip.mp4",
							"variants":         []map[string]any{{"name": "original.mp4"}},
						},
					},
				}},
			})
		case r.URL.Path == "/api/v1/patreon/user/999999/posts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total": 1,
				"posts": []map[string]any{{
					"id":          "20001",
					"title":       "Custom Creator Works",
					"captionText": "Customized parameter creator feed",
					"attachments": []map[string]any{{
						"storageKey": "hash-custom",
						"kind":       "image",
						"mimeType":   "image/jpeg",
						"variants":   []map[string]any{{"name": "original.jpg"}},
					}},
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewManager(filepath.Join(t.TempDir(), "plugins"))
	if err := mgr.EnsureBuiltins(); err != nil {
		t.Fatalf("EnsureBuiltins: %v", err)
	}
	pkg := BuiltinCumPackage()
	pkg.Code = strings.ReplaceAll(pkg.Code, `"https://cum.st"`, `"`+srv.URL+`"`)

	// 1. Default creator (patreon/6255090) -> mixed image + video post
	src, err := OpenAFPMediaSourceWithParams(context.Background(), pkg, "", nil)
	if err != nil {
		t.Fatalf("OpenAFPMediaSourceWithParams default: %v", err)
	}
	defer src.Close()

	items, err := src.List(context.Background(), ".")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) < 1 || items[len(items)-1].Author != "patreon/6255090" {
		t.Fatalf("unexpected default cum items: %+v", items)
	}
	if !src.SourceCapabilities().Categories || !src.SourceCapabilities().RemoteSearch {
		t.Fatalf("cum.st source should expose category and search capabilities: %+v", src.SourceCapabilities())
	}
	if categories := src.Categories(); len(categories) == 0 {
		t.Fatal("cum.st home page should expose category navigation")
	}
	if page, err := src.Search(context.Background(), "Lake", 1); err != nil || len(page.Items) == 0 {
		t.Fatalf("cum.st keyword search failed: items=%d err=%v", len(page.Items), err)
	}
	if page, err := src.LoadCategory(context.Background(), src.Categories()[0].ID, 1); err != nil || len(page.Items) == 0 {
		t.Fatalf("cum.st category browse failed: items=%d err=%v", len(page.Items), err)
	}
	postGroupID := items[len(items)-1].Group
	media, err := src.ExpandGroup(context.Background(), postGroupID)
	if err != nil {
		t.Fatalf("ExpandGroup: %v", err)
	}
	if len(media) != 2 || media[0].Kind != source.Image || media[1].Kind != source.Video {
		t.Fatalf("expected [image, video] attachments, got %+v", media)
	}
	if !strings.Contains(media[0].Desc, "patreon/6255090") || !strings.Contains(media[0].URI, "https://cdn.cum.st/media/hash-portrait/original.png") {
		t.Fatalf("unexpected media[0]: %+v", media[0])
	}

	// 2. Customized creator_url parameter -> switches creator seamlessly!
	customSrc, err := OpenAFPMediaSourceWithParams(context.Background(), pkg, "", map[string]string{
		"creator_url": "https://cum.st/creators/patreon/999999",
	})
	if err != nil {
		t.Fatalf("OpenAFPMediaSourceWithParams custom: %v", err)
	}
	defer customSrc.Close()

	customItems, _ := customSrc.List(context.Background(), ".")
	if len(customItems) == 0 || customItems[len(customItems)-1].Author != "patreon/999999" {
		t.Fatalf("expected custom creator patreon/999999, got %+v", customItems)
	}
}

func TestLiveCumPatreon6255090Smoke(t *testing.T) {
	if os.Getenv("LIVE_CUM_TEST") == "" {
		t.Skip("set LIVE_CUM_TEST=1 to run live network smoke test against cum.st/creators/patreon/6255090")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	src, err := OpenAFPMediaSourceWithParams(ctx, BuiltinCumPackage(), "", map[string]string{
		"creator_url": DefaultCumCreatorURL,
	})
	if err != nil {
		t.Fatalf("live OpenAFPMediaSource: %v", err)
	}
	defer src.Close()

	items, err := src.List(ctx, ".")
	if err != nil || len(items) == 0 {
		t.Fatalf("live List failed: len=%d err=%v", len(items), err)
	}
	var firstGroup string
	for _, it := range items {
		if it.Kind != source.Folder && it.Group != "" {
			firstGroup = it.Group
			break
		}
	}
	if firstGroup == "" {
		t.Fatal("no media post groups found on live patreon/6255090")
	}
	expanded, err := src.ExpandGroup(ctx, firstGroup)
	if err != nil || len(expanded) == 0 {
		t.Fatalf("live ExpandGroup(%s): len=%d err=%v", firstGroup, len(expanded), err)
	}
	// Verify at least one real image downloads from cum.st CDN with Referer!
	if expanded[0].Read != nil {
		b, err := expanded[0].Read(ctx)
		if err != nil || len(b) < 100 {
			t.Fatalf("live image Read(%s): bytes=%d err=%v", expanded[0].URI, len(b), err)
		}
	}
}
