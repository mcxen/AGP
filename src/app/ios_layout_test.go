package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func iosPhoneEnv(safeTop, safeBottom core.Points) core.Environment {
	return core.Environment{
		OS:                core.OSIOS,
		Idiom:             core.IdiomPhone,
		Dark:              false,
		SafeArea:          core.Edges{Top: safeTop, Bottom: safeBottom},
		HeaderHeight:      44,
		LargeHeaderHeight: 96,
	}
}

func startIOSApp(t *testing.T, width, height, safeTop, safeBottom core.Points) (*app, *nsgotest.App) {
	t.Helper()
	config := filepath.Join(t.TempDir(), "library.json")
	var client *app
	window := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		client = newApp(cx, config)
		return client.layout()
	}, nsgotest.Environment(iosPhoneEnv(safeTop, safeBottom)), nsgotest.Size(width, height))
	return client, window
}

func assertInsideX(t *testing.T, label string, b core.Bounds, screenW core.Points) {
	t.Helper()
	if b.Size.Width <= 0 || b.Size.Height <= 0 {
		t.Fatalf("%s has degenerate bounds: %+v", label, b)
	}
	if b.Origin.X < -0.5 || b.Origin.X+b.Size.Width > screenW+0.5 {
		t.Fatalf("%s overflows screen width %.0f: %+v", label, screenW, b)
	}
}

func assertNoHorizontalOverlap(t *testing.T, leftLabel string, left core.Bounds, rightLabel string, right core.Bounds) {
	t.Helper()
	if left.Origin.X+left.Size.Width > right.Origin.X+0.5 {
		t.Fatalf("%s overlaps %s horizontally: left=%+v right=%+v", leftLabel, rightLabel, left, right)
	}
}

func TestIOSLayoutAllTabsAndScreens(t *testing.T) {
	devices := []struct {
		name       string
		w, h       core.Points
		safeTop    core.Points
		safeBottom core.Points
	}{
		{name: "iPhone15Pro", w: 390, h: 844, safeTop: 59, safeBottom: 34},
		{name: "iPhoneSE", w: 375, h: 667, safeTop: 20, safeBottom: 0},
	}

	for _, dev := range devices {
		t.Run(dev.name, func(t *testing.T) {
			client, win := startIOSApp(t, dev.w, dev.h, dev.safeTop, dev.safeBottom)
			win.Settle()

			tabBar := win.FindMounted("tab-bar")
			if tabBar == nil || tabBar.Component == "" {
				t.Fatalf("missing native tab-bar: %+v", tabBar)
			}
			tabBarBounds := tabBar.Bounds()

			// 1. Play tab in Home state (store == nil):
			// mobile-top-bar stays below safe area; home-header starts strictly below mobile-top-bar.
			topBar := win.FindMounted("id:mobile-top-bar")
			homeHeader := win.FindMounted("id:home-header")
			book0 := win.FindMounted("id:home-book-0")
			if topBar == nil || homeHeader == nil || book0 == nil {
				t.Fatalf("missing Play/Home nodes: topBar=%v homeHeader=%v book0=%v", topBar, homeHeader, book0)
			}
			tb := topBar.Bounds()
			hb := homeHeader.Bounds()
			b0 := book0.Bounds()
			if tb.Origin.Y < dev.safeTop {
				t.Fatalf("mobile-top-bar intrudes into status bar/notch: top=%.1f safeTop=%.1f", tb.Origin.Y, dev.safeTop)
			}
			if hb.Origin.Y < tb.Origin.Y+tb.Size.Height {
				t.Fatalf("home-header overlaps mobile-top-bar: headerY=%.1f topBarBottom=%.1f", hb.Origin.Y, tb.Origin.Y+tb.Size.Height)
			}
			assertInsideX(t, "home-header", hb, dev.w)
			assertInsideX(t, "home-book-0", b0, dev.w)
			playHomeScroll := win.FindMounted("id:home-scroll")
			if playHomeScroll == nil || playHomeScroll.Style.Background == core.RGB(0x060608) || playHomeScroll.Style.Background == 0 {
				t.Fatalf("Play/Home scroll should paint themed background in light mode, got %+v", playHomeScroll)
			}
			albumBtn := win.FindMounted("id:home-header >> text:添加相册")
			dramaBtn := win.FindMounted("id:home-header >> text:本地短剧")
			if albumBtn == nil || dramaBtn == nil {
				t.Fatal("missing mobile home action buttons")
			}
			assertNoHorizontalOverlap(t, "添加相册", albumBtn.Bounds(), "本地短剧", dramaBtn.Bounds())

			// 2. Play tab with active photo group: bottom bars stay above floating UITabBar.
			imgData := navigationImage(t)
			read := func(context.Context) ([]byte, error) { return imgData, nil }
			win.Post(func() {
				client.items = []source.Item{
					{ID: "p1.png", Name: "photo-one.png", Kind: source.Image, Read: read},
					{ID: "p2.png", Name: "photo-two.png", Kind: source.Image, Read: read},
				}
				client.groups = []group{client.items}
				client.pos = cursor{Row: 0, Column: 0}
				client.rowSig.Set(0)
				client.colSig.Set(0)
				client.listRev.Update(func(v int) int { return v + 1 })
			})
			win.Settle()

			photoBars := win.FindMounted("id:photo-bars")
			if photoBars == nil {
				t.Fatal("missing photo-bars on Play tab")
			}
			pb := photoBars.Bounds()
			assertInsideX(t, "photo-bars", pb, dev.w)
			if pb.Origin.Y+pb.Size.Height > tabBarBounds.Origin.Y+0.5 {
				t.Fatalf("photo-bars overlap floating tab bar: barsBottom=%.1f tabBarTop=%.1f", pb.Origin.Y+pb.Size.Height, tabBarBounds.Origin.Y)
			}

			// 3. Explore tab (Home, Local folder, Plugin, and Series shelf):
			wantCompactHeader := 44 + dev.safeTop
			wantLargeHeader := 96 + dev.safeTop

			win.Post(func() {
				client.store = nil
				client.shelf = nil
				client.groups = nil
				client.items = nil
				client.listRev.Update(func(v int) int { return v + 1 })
				client.bumpSource()
				client.mobileTab.Set(1)
			})
			win.Settle()

			explorePage := win.FindMounted("id:mobile-explore-page")
			if explorePage == nil || explorePage.Screen.HeaderHeight != wantCompactHeader {
				t.Fatalf("explore page header height = %+v, want %.1f", explorePage, wantCompactHeader)
			}
			homeScroll := win.FindMounted("id:mobile-explore-page >> id:home-scroll")
			if homeScroll == nil || homeScroll.Scroll.HeaderInset != wantCompactHeader {
				t.Fatalf("explore home scroll HeaderInset = %+v, want %.1f", homeScroll, wantCompactHeader)
			}

			// Explore tab with Local directory source (FileTree header + masonry grid):
			localDir := t.TempDir()
			if err := os.Mkdir(filepath.Join(localDir, "Sub"), 0o700); err != nil {
				t.Fatal(err)
			}
			win.Post(func() {
				client.store = &source.Directory{ID: "local:" + localDir, Name: "相册目录", FS: os.DirFS(localDir)}
				client.dir = "."
				client.folders = []source.Item{{ID: "Sub", Name: "Sub", Kind: source.Folder}}
				client.items = []source.Item{
					{ID: "a.png", Name: "a.png", Kind: source.Image, Read: read},
					{ID: "b.png", Name: "b.png", Kind: source.Image, Read: read},
				}
				client.groups = []group{{client.items[0]}, {client.items[1]}}
				client.listRev.Update(func(v int) int { return v + 1 })
				client.bumpSource()
			})
			win.Settle()

			subDirBtn := win.FindMounted("id:mobile-explore-page >> text:子目录")
			refreshBtn := win.FindMounted("id:mobile-explore-page >> text:刷新")
			if subDirBtn == nil || refreshBtn == nil {
				t.Fatalf("missing local explore header actions: sub=%v refresh=%v", subDirBtn, refreshBtn)
			}
			if subDirBtn.Bounds().Origin.Y < wantCompactHeader {
				t.Fatalf("local explore header overlaps nav bar: y=%.1f header=%.1f", subDirBtn.Bounds().Origin.Y, wantCompactHeader)
			}
			assertNoHorizontalOverlap(t, "子目录", subDirBtn.Bounds(), "刷新", refreshBtn.Bounds())
			assertInsideX(t, "刷新", refreshBtn.Bounds(), dev.w)

			// Explore tab with Plugin source (search + categories header):
			win.Post(func() {
				client.store = profileTestSource{}
				client.sourceStates = map[string]sourceViewState{}
				client.items = []source.Item{{ID: "1.png", Name: "sample.png", Kind: source.Image, Read: read}}
				client.groups = []group{client.items}
				client.listRev.Update(func(v int) int { return v + 1 })
				client.bumpSource()
			})
			win.Settle()

			searchInput := win.FindMounted("id:mobile-explore-page >> id:source-search")
			if searchInput == nil {
				t.Fatal("missing source-search in Explore tab for plugin source")
			}
			sb := searchInput.Bounds()
			if sb.Origin.Y < wantCompactHeader {
				t.Fatalf("explore plugin search overlaps nav bar: y=%.1f header=%.1f", sb.Origin.Y, wantCompactHeader)
			}
			assertInsideX(t, "source-search", sb, dev.w)

			// Explore tab with Local Series shelf:
			rootDir := t.TempDir()
			showDir := filepath.Join(rootDir, "非常长的一个短剧名字测试用来验证不会把按钮挤出屏幕")
			if err := os.Mkdir(showDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(showDir, "01.mp4"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			localRoot, err := source.Local(rootDir)
			if err != nil {
				t.Fatal(err)
			}
			win.Post(func() {
				client.shelf = &seriesShelf{
					root: localRoot,
					shows: []localSeries{{
						Dir:      filepath.Base(showDir),
						Episodes: []seriesFile{{Path: filepath.Join(filepath.Base(showDir), "01.mp4")}},
					}},
				}
				client.bumpSource()
			})
			win.Settle()

			seriesShelfNode := win.FindMounted("id:mobile-explore-page >> id:series-shelf")
			pickSeriesBtn := win.FindMounted("id:mobile-explore-page >> text:选择目录")
			if seriesShelfNode == nil || pickSeriesBtn == nil {
				t.Fatalf("missing series-shelf nodes: shelf=%v btn=%v", seriesShelfNode, pickSeriesBtn)
			}
			if pb := pickSeriesBtn.Bounds(); pb.Origin.Y < wantCompactHeader {
				t.Fatalf("series-shelf header overlaps nav bar: y=%.1f header=%.1f", pb.Origin.Y, wantCompactHeader)
			} else {
				assertInsideX(t, "series pick button", pb, dev.w)
			}

			// 4. Sources tab (large title + long path source + 2-column quick tiles):
			win.Post(func() {
				client.shelf = nil
				client.store = &source.Directory{
					ID:   "local:/var/mobile/Containers/Data/Application/12345678-90AB-CDEF-1234-567890ABCDEF/Documents/VeryLongMediaFolderName",
					Name: "VeryLongMediaFolderName",
				}
				client.sources = []source.Source{client.store}
				client.bumpSource()
				client.mobileTab.Set(2)
			})
			win.Settle()

			sourcesPage := win.FindMounted("id:mobile-sources-page")
			sourcesScroll := win.FindMounted("id:mobile-sources-scroll")
			if sourcesPage == nil || sourcesPage.Screen.HeaderHeight != wantLargeHeader {
				t.Fatalf("sources page large header height = %+v, want %.1f", sourcesPage, wantLargeHeader)
			}
			if sourcesScroll == nil || sourcesScroll.Scroll.HeaderInset != wantLargeHeader {
				t.Fatalf("sources scroll HeaderInset = %+v, want %.1f", sourcesScroll, wantLargeHeader)
			}
			removeBtn := win.FindMounted("id:mobile-sources-page >> role:button 从媒体源和最近记录中移除")
			if removeBtn == nil {
				t.Fatal("missing remove button on opened source row")
			}
			assertInsideX(t, "source remove button", removeBtn.Bounds(), dev.w)
			for _, tileLabel := range []string{"本地文件夹", "本地短剧", "添加相册", "视频与图片", "连接 SMB", "短剧订阅 / JSON"} {
				tile := win.FindMounted("id:mobile-sources-page >> role:button " + tileLabel)
				if tile == nil {
					t.Fatalf("missing source quick tile %q", tileLabel)
				}
				assertInsideX(t, "source tile "+tileLabel, tile.Bounds(), dev.w)
			}

			// 5. Settings tab (large title + all 4 sub-tabs fit without clipping):
			win.Post(func() {
				client.mobileTab.Set(3)
				client.settingsTab.Set(settingsPlayback)
			})
			win.Settle()

			settingsPage := win.FindMounted("id:mobile-settings-page")
			settingsScroll := win.FindMounted("id:mobile-settings-scroll")
			if settingsPage == nil || settingsPage.Screen.HeaderHeight != wantLargeHeader {
				t.Fatalf("settings page large header height = %+v, want %.1f", settingsPage, wantLargeHeader)
			}
			if settingsScroll == nil || settingsScroll.Scroll.HeaderInset != wantLargeHeader {
				t.Fatalf("settings scroll HeaderInset = %+v, want %.1f", settingsScroll, wantLargeHeader)
			}
			for _, tabText := range []string{"播放", "当前源", "插件", "MCP"} {
				tabNode := win.FindMounted("id:mobile-settings-page >> role:tab " + tabText)
				if tabNode == nil {
					t.Fatalf("missing settings sub-tab %q", tabText)
				}
				assertInsideX(t, "settings tab "+tabText, tabNode.Bounds(), dev.w)
			}
			enhance := win.FindMounted("id:mobile-settings-page >> label:GPU 画质增强")
			if enhance == nil {
				t.Fatal("missing GPU 画质增强 control")
			}
			assertInsideX(t, "GPU 画质增强", enhance.Bounds(), dev.w)

			// Settings -> Current Source (Local & Plugin):
			win.Post(func() {
				client.settingsTab.Set(settingsLibrary)
			})
			win.Settle()
			orderDir := win.FindMounted("id:mobile-settings-page >> label:顺序方向")
			if orderDir == nil {
				t.Fatal("missing 顺序方向 in local source settings")
			}
			assertInsideX(t, "顺序方向", orderDir.Bounds(), dev.w)

			win.Post(func() {
				client.store = profileTestSource{}
				client.sourceStates = map[string]sourceViewState{}
				client.bumpSource()
			})
			win.Settle()
			applyPluginBtn := win.FindMounted("id:mobile-settings-page >> text:应用并刷新")
			pinPluginBtn := win.FindMounted("id:mobile-settings-page >> text:置顶首页")
			if applyPluginBtn == nil || pinPluginBtn == nil {
				t.Fatal("missing plugin source settings buttons")
			}
			assertNoHorizontalOverlap(t, "应用并刷新", applyPluginBtn.Bounds(), "置顶首页", pinPluginBtn.Bounds())
			assertInsideX(t, "置顶首页", pinPluginBtn.Bounds(), dev.w)

			// Settings -> Plugins -> Market (with custom source card open) & Upload:
			win.Post(func() {
				client.settingsTab.Set(settingsPlugins)
				client.pluginTabSig.Set(1)
				client.market.showCustom = true
				client.bumpMarket()
			})
			win.Settle()
			for _, label := range []string{"刷新市场列表", "添加自定义插件源", "插件分类筛选"} {
				node := win.FindMounted("id:mobile-settings-page >> label:" + label)
				if node == nil {
					t.Fatalf("missing market node %q", label)
				}
				assertInsideX(t, "market "+label, node.Bounds(), dev.w)
			}

			win.Post(func() {
				client.pluginTabSig.Set(2)
			})
			win.Settle()
			fmtTabs := win.FindMounted("id:mobile-settings-page >> label:插件格式")
			if fmtTabs == nil {
				t.Fatal("missing 插件格式 in upload tab")
			}
			assertInsideX(t, "upload 插件格式", fmtTabs.Bounds(), dev.w)

			// Settings -> MCP:
			win.Post(func() {
				client.settingsTab.Set(settingsMCP)
			})
			win.Settle()
			for _, text := range []string{"重置密钥", "应用配置", "AI 提示词", "Claude 命令", "HTTP JSON", "Stdio JSON"} {
				btn := win.FindMounted("id:mobile-settings-page >> text:" + text)
				if btn == nil {
					t.Fatalf("missing MCP button %q", text)
				}
				assertInsideX(t, "MCP "+text, btn.Bounds(), dev.w)
			}

			// 6. Pushed queue route: virtual list must NOT collapse inside an outer scroll view.
			win.Post(func() {
				client.store = &source.Collection{
					ID:   "q",
					Name: "Queue",
					Entries: map[string][]source.Item{
						".": {{ID: "1.png", Name: "queued.png", Kind: source.Image, Read: read}},
					},
				}
				client.items = []source.Item{{ID: "1.png", Name: "queued.png", Kind: source.Image, Read: read}}
				client.groups = []group{client.items}
				client.refreshQueue()
				client.show("queue")
			})
			win.WaitFor("id:mobile-route-queue", 3*time.Second)
			queuePage := win.FindMounted("id:mobile-route-queue")
			if queuePage == nil || queuePage.Screen.HeaderHeight != wantCompactHeader {
				t.Fatalf("queue route header height = %+v, want %.1f", queuePage, wantCompactHeader)
			}
			queuedRow := win.FindMounted("id:mobile-route-queue >> text:queued.png")
			if queuedRow == nil {
				t.Fatal("missing queued.png row in mobile queue route")
			}
			qb := queuedRow.Bounds()
			if qb.Origin.Y < wantCompactHeader {
				t.Fatalf("queue route row overlaps nav bar: y=%.1f header=%.1f", qb.Origin.Y, wantCompactHeader)
			}
			assertInsideX(t, "queued.png row", qb, dev.w)
		})
	}
}

func TestFlashHUDClearsAfterDynamicActionRailRebuild(t *testing.T) {
	client, win := startIOSApp(t, 390, 844, 59, 34)
	imgData := navigationImage(t)
	read := func(context.Context) ([]byte, error) { return imgData, nil }
	win.Post(func() {
		client.items = []source.Item{
			{ID: "p1.png", Name: "Groupe.png", Kind: source.Image, Read: read},
		}
		client.groups = []group{client.items}
		client.pos = cursor{Row: 0, Column: 0}
		client.rowSig.Set(0)
		client.colSig.Set(0)
		client.listRev.Update(func(v int) int { return v + 1 })
	})
	win.Settle()

	// Press fit button inside tiktokActionRail's core.Dynamic (triggers fitCover rebuild).
	win.Press("role:button 完整画面 · 点击充满画布  C")
	win.Settle()
	if !win.Exists("text:充满画布") {
		t.Fatal("expected 充满画布 HUD badge after tapping fit button")
	}
	win.Advance(800 * time.Millisecond)
	win.Settle()
	if win.Exists("text:充满画布") || client.hudSig.GetUntracked().seq != 0 {
		t.Fatalf("充满画布 HUD badge stayed stuck after 800ms: %+v", client.hudSig.GetUntracked())
	}

	// Toggle back to 完整画面 and verify it also clears cleanly.
	win.Press("role:button 已充满画布 · 点击恢复完整画面  C")
	win.Settle()
	if !win.Exists("text:完整画面") {
		t.Fatal("expected 完整画面 HUD badge after toggling fit back")
	}
	win.Advance(800 * time.Millisecond)
	win.Settle()
	if win.Exists("text:完整画面") || client.hudSig.GetUntracked().seq != 0 {
		t.Fatalf("完整画面 HUD badge stayed stuck after 800ms: %+v", client.hudSig.GetUntracked())
	}
}
