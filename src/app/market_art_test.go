package app

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mcxen/AGP/src/plugin"
)

func TestPluginPreviewUsesRealHomeCover(t *testing.T) {
	var previewURL string
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/cover.jpg":
			pixels := image.NewRGBA(image.Rect(0, 0, 16, 24))
			pixels.Set(0, 0, color.RGBA{R: 32, G: 64, B: 96, A: 255})
			_ = jpeg.Encode(response, pixels, nil)
		case "/plugin.afplugin":
			code := fmt.Sprintf(`export default { async home() { return { items: [{ id: "demo", title: "演示", cover: %q }] }; } };`, previewURL+"/cover.jpg")
			payload, err := json.Marshal(plugin.AFPPackage{
				Protocol: plugin.ProtocolAFP1,
				Manifest: plugin.AFPManifest{Protocol: plugin.ProtocolAFP1, ID: "preview-plugin", Name: "预览插件", Type: "video"},
				Code:     code,
			})
			if err != nil {
				http.Error(response, err.Error(), http.StatusInternalServerError)
				return
			}
			_, _ = response.Write(payload)
		default:
			http.NotFound(response, request)
		}
	}))
	defer server.Close()
	previewURL = server.URL

	market := plugin.MarketSource{ID: "test", Name: "测试市场", URL: server.URL + "/index.json"}
	item := plugin.MarketWidget{
		ID: "preview-plugin", Kind: "afplugin", Type: "video", Name: "预览插件",
		FileURL: server.URL + "/plugin.afplugin",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	covers := fetchPluginPreview(ctx, market, item)
	if len(covers) != 1 || covers[0] != previewURL+"/cover.jpg" {
		t.Fatalf("plugin home preview = %+v", covers)
	}
	if pixels := fetchCover(ctx, market, item, covers, coverPage{}, true); pixels == nil || pixels.Bounds().Dy() != 24 {
		t.Fatal("preview cover was not decoded")
	}
}
