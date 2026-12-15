package app

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/mcxen/AGP/src/plugin"
	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

type coverPage struct {
	url    string
	images *regexp.Regexp
	kind   string
}

var publicCovers = map[string]coverPage{
	"com.pojiaai.duanjujui": {
		url:    "https://duanjujui.com/",
		images: regexp.MustCompile(`https://(?:p\.lztutu\.com|img\.lzipic\.com)/upload/vod/[\w./-]+\.jpg`),
	},
	"com.iduanju.comic.mangadex": {
		url:  "https://api.mangadex.org/manga?limit=3&includes[]=cover_art&contentRating[]=safe&order[latestUploadedChapter]=desc",
		kind: "mangadex",
	},
}

func (cache *historyCache) marketIndex(ctx context.Context, address string) plugin.MarketIndex {
	var index plugin.MarketIndex
	if cache.available() {
		var data []byte
		if cache.db.QueryRowContext(ctx, `SELECT data FROM market_index WHERE id=?`, plugin.SHA256Hex([]byte(address))).Scan(&data) == nil {
			_ = json.Unmarshal(data, &index)
		}
	}
	index.FilterMedia()
	return index
}

func (cache *historyCache) saveMarketIndex(address string, index plugin.MarketIndex) {
	index.FilterMedia()
	if !cache.available() || len(index.Widgets) == 0 {
		return
	}
	data, err := json.Marshal(index)
	if err != nil || len(data) > 4<<20 {
		return
	}
	_, _ = cache.db.Exec(`INSERT OR REPLACE INTO market_index VALUES (?,?,?)`, plugin.SHA256Hex([]byte(address)), data, time.Now().UnixNano())
	_, _ = cache.db.Exec(`DELETE FROM market_index WHERE id IN (SELECT id FROM market_index ORDER BY updated DESC LIMIT -1 OFFSET 12)`)
}

func marketImages(market plugin.MarketSource, item plugin.MarketWidget) ([]string, coverPage) {
	if item.Adult {
		return nil, coverPage{}
	}
	var images []string
	origin, _ := url.Parse(market.URL)
	for _, raw := range append([]string{item.Cover}, item.Screenshots...) {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.User != nil || parsed.Host == "" || origin == nil {
			continue
		}
		if strings.EqualFold(parsed.Host, origin.Host) && parsed.Scheme == origin.Scheme && plugin.IsWebURL(raw) || parsed.Scheme == "https" && parsed.Host == "raw.githubusercontent.com" {
			images = append(images, raw)
		}
		if len(images) == 3 {
			break
		}
	}
	var page coverPage
	if market.URL == plugin.DefaultAFPMarketURL || market.URL == plugin.DefaultIDJUpstreamURL {
		page = publicCovers[item.ID]
	}
	return images, page
}

type mangadexPreview struct {
	Data []struct {
		ID            string `json:"id"`
		Relationships []struct {
			Type       string `json:"type"`
			Attributes struct {
				FileName string `json:"fileName"`
			} `json:"attributes"`
		} `json:"relationships"`
	} `json:"data"`
}

func fetchPreview(ctx context.Context, address string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Safari/605.1.15")
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 3 || next.URL.Host != request.URL.Host || next.URL.Scheme != request.URL.Scheme {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, http.ErrNotSupported
	}
	return source.ReadLimit(response.Body, limit)
}

func fetchPluginPreview(ctx context.Context, market plugin.MarketSource, item plugin.MarketWidget) []string {
	if item.Adult || item.Kind != "afplugin" {
		return nil
	}
	detail, err := plugin.NewMarketClient(market.URL).Get(ctx, item)
	if err != nil {
		return nil
	}
	pkg, err := plugin.ParseAFP([]byte(detail.Source))
	if err != nil {
		return nil
	}
	runtime, err := plugin.NewAFPRuntime(pkg.Code)
	if err != nil {
		return nil
	}
	list, err := runtime.Home(ctx)
	if err != nil {
		return nil
	}
	var covers []string
	for _, entry := range list.Items {
		if plugin.IsWebURL(entry.Cover) {
			covers = append(covers, entry.Cover)
		}
		if len(covers) == 3 {
			break
		}
	}
	return covers
}

func fetchCover(ctx context.Context, market plugin.MarketSource, item plugin.MarketWidget, images []string, page coverPage, live bool) *image.RGBA {
	if len(images) == 0 && page.images != nil {
		data, err := fetchPreview(ctx, page.url, 3<<20)
		if err != nil {
			return nil
		}
		seen := map[string]bool{}
		for _, raw := range page.images.FindAllString(string(data), 12) {
			address := strings.Replace(raw, "http://", "https://", 1)
			if seen[address] {
				continue
			}
			seen[address] = true
			images = append(images, address)
			if len(images) == 3 {
				break
			}
		}
	}
	if len(images) == 0 && page.kind == "mangadex" {
		data, err := fetchPreview(ctx, page.url, 1<<20)
		if err == nil {
			var response mangadexPreview
			if json.Unmarshal(data, &response) == nil {
				for _, manga := range response.Data {
					for _, relationship := range manga.Relationships {
						if relationship.Type == "cover_art" && relationship.Attributes.FileName != "" {
							images = append(images, "https://uploads.mangadex.org/covers/"+manga.ID+"/"+relationship.Attributes.FileName+".256.jpg")
							break
						}
					}
				}
			}
		}
	}
	if len(images) == 0 && live {
		images = fetchPluginPreview(ctx, market, item)
	}
	for _, address := range images {
		if ctx.Err() != nil {
			break
		}
		pixels := decodeRemoteThumb(func(context.Context) ([]byte, error) { return fetchPreview(ctx, address, 4<<20) })
		if pixels != nil {
			return pixels
		}
	}
	return nil
}

func (client *app) marketArt(market plugin.MarketSource, item plugin.MarketWidget, live bool) *core.Signal[core.ImageSource] {
	images, page := marketImages(market, item)
	if plugin.MediaType(item.Type, item.Category) == "" || (len(images) == 0 && page.url == "" && (!live || item.Adult || item.Kind != "afplugin")) {
		return nil
	}
	key := "market:" + remoteThumbKey(market.URL, item.ID+strings.Join(images, "\x00"))
	version := time.Now().UTC().Truncate(6 * time.Hour).Format(time.RFC3339)
	memoryKey := key + version
	return client.thumbs.getWithJob(memoryKey, thumbJob{key: memoryKey, render: func() *image.RGBA {
		if hit := client.cache.thumbnail(key, version); hit != nil {
			return hit
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		pixels := fetchCover(ctx, market, item, images, page, live)
		if pixels != nil {
			client.cache.storeThumbnail(key, version, pixels)
			return pixels
		}
		if client.cache.available() {
			var previous string
			if client.cache.db.QueryRow(`SELECT fingerprint FROM local_thumbnails WHERE path=?`, key).Scan(&previous) == nil {
				return client.cache.thumbnail(key, previous)
			}
		}
		return nil
	}})
}

func (client *app) marketIcon(market plugin.MarketSource, item plugin.MarketWidget) core.Node {
	colors := ui.ColorsOf(client.cx)
	icon := ui.Icon(lucide.Sparkles, 16, colors.Accent)
	sig := client.marketArt(market, item, false)
	if sig == nil {
		return icon
	}
	return box(core.Style{Width: core.Pt(38), Height: core.Pt(38), CornerRadius: 8, Overflow: core.Hidden, FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		icon, core.Image{Style: layer(), ResizeMode: core.Cover, SourceFunc: sig.Get})
}

func (client *app) marketHighlights(market plugin.MarketSource) core.Node {
	colors := ui.ColorsOf(client.cx)
	var cards []core.Node
	var mediaCount int
	items := append([]plugin.MarketWidget(nil), client.market.items...)
	sort.SliceStable(items, func(left, right int) bool {
		return items[left].UpdatedAt > items[right].UpdatedAt
	})
	for _, item := range items {
		if item.Adult || plugin.MediaType(item.Type, item.Category) == "" {
			continue
		}
		sig := client.marketArt(market, item, true)
		if sig == nil {
			continue
		}
		mediaCount++
		cards = append(cards, core.View{
			Label: "查看 " + item.Name, Style: fill.Merge(core.Style{FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Height: core.Pt(100), CornerRadius: 11, Overflow: core.Hidden, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}),
			StyleFunc: ui.Filled(colors.Raised),
			OnPress:   func(core.PressEvent) { client.market.search = item.Name; client.bumpMarket() },
			Children: []core.Node{
				ui.Icon(lucide.Images, 23, colors.Muted),
				core.Image{Style: layer(), ResizeMode: core.Cover, SourceFunc: sig.Get},
				box(layer().Merge(core.Style{Gradients: []core.Gradient{core.LinearGradient(180, core.RGBA(0x100c0a, 0), core.RGBA(0x100c0a, .04), core.RGBA(0x100c0a, .9))}, JustifyContent: core.JustifyEnd, Padding: core.All(9)}),
					title(client.cx, item.Name, 13, func() core.Color { return core.RGB(0xffffff) })),
			},
		})
		if len(cards) == 3 || mediaCount >= 3 {
			break
		}
	}
	if len(cards) == 0 {
		return nil
	}
	return box(core.Style{Gap: 8},
		ui.Text("最近可用预览", 12, ui.Semibold, colors.Muted),
		box(core.Style{Direction: core.Row, Gap: 10}, cards...))
}
