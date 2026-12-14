package mcpsvc

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcxen/AGP/src/plugin"
)

const testPluginSource = `
export function parseCreatorPage(html, baseURL) {
  return [{ id: "g1", url: new URL("/post/g1", baseURL).href, cover: "", content: ["demo"] }];
}
export function parseArticlePage(html, pageURL) {
  return { media: [{ type: "image", url: new URL("/a.jpg", pageURL).href }], content: ["ok"] };
}
`

func TestMCPStdioAndHTTPFlow(t *testing.T) {
	mgr := plugin.NewManager(filepath.Join(t.TempDir(), "plugins"))

	// Mock open market gateway supporting index, widget detail, and publish.
	var published plugin.PublishRequest
	marketSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/market/index":
			_ = json.NewEncoder(w).Encode(plugin.MarketIndex{
				Version: 1,
				Repo:    "demo/market",
				Widgets: []plugin.MarketWidget{{
					ID:          "demo-adapter",
					Kind:        "js",
					Name:        "Demo Adapter",
					Version:     "1.0.0",
					Author:      "tester",
					Description: "sample media plugin",
					File:        "demo-adapter.mjs",
				}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/market/widgets/demo-adapter":
			_ = json.NewEncoder(w).Encode(plugin.MarketWidgetDetail{
				Manifest: plugin.MarketWidget{ID: "demo-adapter", Kind: "js", Name: "Demo Adapter", File: "demo-adapter.mjs"},
				Source:   testPluginSource,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/market/publish":
			_ = json.NewDecoder(r.Body).Decode(&published)
			_ = json.NewEncoder(w).Encode(plugin.PublishResult{
				OK:        true,
				ID:        published.ID,
				Mode:      "direct",
				GitHubURL: "https://github.com/demo/market/tree/main/widgets/" + published.ID,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer marketSrv.Close()

	sources := []plugin.MarketSource{{ID: "custom", Name: "Mock Market", URL: marketSrv.URL}}
	srv := Server{
		Plugins:       mgr,
		MarketSources: func() []plugin.MarketSource { return sources },
		AddMarket: func(name, u string) (plugin.MarketSource, error) {
			s := plugin.MarketSource{ID: "added-1", Name: name, URL: u}
			sources = append(sources, s)
			return s, nil
		},
	}

	// 1. Test stdio JSON-RPC initialize + tools/list.
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n")
	var out bytes.Buffer
	if err := srv.Serve(in, &out); err != nil {
		t.Fatalf("Serve stdio: %v", err)
	}
	if !strings.Contains(out.String(), `"acayflower"`) || !strings.Contains(out.String(), `"market_publish"`) {
		t.Fatalf("unexpected stdio output: %s", out.String())
	}

	// 2. Test HTTP handler with bearer key.
	key := NewKey()
	httpSrv := httptest.NewServer(srv.HTTPHandler(key))
	defer httpSrv.Close()

	callHTTP := func(method string, params any) map[string]any {
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 10, "method": method, "params": params})
		req, _ := http.NewRequest(http.MethodPost, httpSrv.URL, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("http post %s: %v", method, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		var res map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return res
	}

	// Unauthorized without key must be 401.
	req401, _ := http.NewRequest(http.MethodPost, httpSrv.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	resp401, _ := http.DefaultClient.Do(req401)
	if resp401.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without bearer token, got %d", resp401.StatusCode)
	}
	_ = resp401.Body.Close()

	// Install from market via MCP tool.
	res := callHTTP("tools/call", map[string]any{
		"name":      "market_install",
		"arguments": map[string]any{"source": "custom", "id": "demo-adapter"},
	})
	if strings.Contains(string(mustJSON(res)), `"isError":true`) {
		t.Fatalf("market_install failed: %+v", res)
	}
	if len(mgr.List()) != 1 {
		t.Fatalf("expected 1 installed plugin, got %d", len(mgr.List()))
	}

	// Publish installed plugin back to market via MCP tool.
	pubRes := callHTTP("tools/call", map[string]any{
		"name":      "market_publish",
		"arguments": map[string]any{"source": "custom", "plugin_id": "demo-adapter", "author": "mcx"},
	})
	if strings.Contains(string(mustJSON(pubRes)), `"isError":true`) {
		t.Fatalf("market_publish failed: %+v", pubRes)
	}
	if published.ID != "demo-adapter" || published.Author != "mcx" || !strings.Contains(published.Source, "parseCreatorPage") {
		t.Fatalf("unexpected published payload: %+v", published)
	}
}
