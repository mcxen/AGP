package app

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/maphash"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/project"
	"github.com/nsgo-dev/nsgo/ui"
)

func TestNaturalCompare(t *testing.T) {
	cases := [][2]string{
		{"img2.jpg", "img10.jpg"},
		{"a01.mp4", "a002.mp4"},
		{"Episode 1.mp4", "episode 2.mp4"},
		{"001.mp4", "002.jpg"},
		{"第2集.mp4", "第10集.mp4"},
	}
	for _, tc := range cases {
		if got := naturalCompare(tc[0], tc[1]); got >= 0 {
			t.Errorf("naturalCompare(%q, %q) = %d, want < 0", tc[0], tc[1], got)
		}
		if got := naturalCompare(tc[1], tc[0]); got <= 0 {
			t.Errorf("naturalCompare(%q, %q) = %d, want > 0", tc[1], tc[0], got)
		}
	}
	if got := naturalCompare("Test_01.JPG", "test_01.jpg"); got != 0 {
		t.Errorf("case-insensitive equal = %d, want 0", got)
	}
}

func TestArrangeGroupingAndCursor(t *testing.T) {
	items := []source.Item{
		{ID: "1.mp4", Name: "1.mp4", Kind: source.Video},
		{ID: "2.jpg", Name: "2.jpg", Kind: source.Image},
		{ID: "3.png", Name: "3.png", Kind: source.Image},
		{ID: "10.jpg", Name: "10.jpg", Kind: source.Image},
		{ID: "11.mov", Name: "11.mov", Kind: source.Video},
	}
	groups, pos := arrange(items, rule{Order: 0, Last: "3.png"}, maphash.MakeSeed())
	if len(groups) != 3 {
		t.Fatalf("len(groups) = %d, want 3", len(groups))
	}
	if len(groups[1]) != 3 {
		t.Fatalf("len(groups[1]) = %d, want 3 consecutive images", len(groups[1]))
	}
	if groups[1][2].Name != "10.jpg" {
		t.Fatalf("groups[1][2] = %q, want 10.jpg (natural order)", groups[1][2].Name)
	}
	if pos != (cursor{Row: 1, Column: 1}) {
		t.Fatalf("restored pos = %+v, want {1, 1}", pos)
	}

	next := pos.step(groups, 0, 1)
	if next != (cursor{Row: 1, Column: 2}) {
		t.Fatalf("step right = %+v, want {1, 2}", next)
	}
	down := next.step(groups, 1, 0)
	if down != (cursor{Row: 2, Column: 0}) {
		t.Fatalf("step down = %+v, want {2, 0}", down)
	}

	previous := cursor{Row: 2, Column: 0}.neighbor(groups, -1)
	if previous != (cursor{Row: 1, Column: 2}) {
		t.Fatalf("neighbor previous = %+v, want {1, 2}", previous)
	}
	nextNeighbor := cursor{Row: 1, Column: 2}.neighbor(groups, 1)
	if nextNeighbor != (cursor{Row: 2, Column: 0}) {
		t.Fatalf("neighbor next = %+v, want {2, 0}", nextNeighbor)
	}

	// Separate mode keeps every image in its own row.
	sep, _ := arrange(items, rule{Order: 0, Separate: true}, maphash.MakeSeed())
	if len(sep) != 5 {
		t.Fatalf("separate len(groups) = %d, want 5", len(sep))
	}
}

func TestHistoryCacheRoundTrip(t *testing.T) {
	cachePath := filepath.Join(t.TempDir(), "history.sqlite3")
	cache := openHistoryCache(cachePath)
	if cache == nil {
		t.Fatal("expected SQLite history cache")
	}
	updated := time.Now().Truncate(time.Second)
	progress := MediaProgress{
		Key:       "local:/tmp\x00movie.mp4",
		SourceKey: "local:/tmp",
		ItemID:    "movie.mp4",
		Name:      "movie.mp4",
		Kind:      string(source.Video),
		Position:  42,
		Duration:  120,
		Updated:   updated,
	}
	if err := cache.saveProgress(progress); err != nil {
		t.Fatalf("saveProgress: %v", err)
	}
	if err := cache.saveHomeSource(homeSourceSnapshot{
		SourceKey: progress.SourceKey,
		Target:    "/tmp",
		Title:     "tmp",
		Kind:      "local",
		Last:      progress,
		Updated:   updated,
	}); err != nil {
		t.Fatalf("saveHomeSource: %v", err)
	}
	cache.close()

	reopened := openHistoryCache(cachePath)
	if reopened == nil {
		t.Fatal("expected reopened SQLite history cache")
	}
	defer reopened.close()
	progressRows, err := reopened.loadProgress()
	if err != nil || len(progressRows) != 1 || progressRows[0].Name != progress.Name {
		t.Fatalf("loadProgress = %+v, %v", progressRows, err)
	}
	sourceRows, err := reopened.loadHomeSources()
	if err != nil || len(sourceRows) != 1 || sourceRows[0].Last.Name != progress.Name {
		t.Fatalf("loadHomeSources = %+v, %v", sourceRows, err)
	}
}

func TestImageLRUIsBoundedAndTouchAware(t *testing.T) {
	cache := newImageLRU(2, 1<<20)
	makeImage := func(size int) *image.RGBA {
		return image.NewRGBA(image.Rect(0, 0, size, size))
	}
	cache.Put("a", makeImage(2), nil)
	cache.Put("b", makeImage(2), nil)
	if _, ok := cache.Get("a"); !ok {
		t.Fatal("expected image a to be cached")
	}
	cache.Put("c", makeImage(2), nil)
	if _, ok := cache.Get("b"); ok {
		t.Fatal("expected least-recently-used image b to be evicted")
	}
	if _, ok := cache.Get("a"); !ok {
		t.Fatal("expected touched image a to remain cached")
	}
}

func TestPreferencesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "library.json")
	in := preferences{
		Folders:     map[string]rule{"local:/tmp\x00.": {Order: 2, Descending: true, Recursive: true, Last: "a.mp4"}},
		Favorites:   map[string]bool{"local:/tmp\x00a.mp4": true},
		History:     []string{"local:/tmp\x00a.mp4"},
		Local:       []string{"/tmp"},
		Volume:      0.75,
		FitCover:    true,
		GridMode:    true,
		HideLibrary: true,
	}
	if err := in.save(path); err != nil {
		t.Fatalf("save: %v", err)
	}
	out := readPreferences(path)
	if out.Volume != 0.75 || !out.FitCover || !out.GridMode || !out.HideLibrary {
		t.Fatalf("prefs mismatch: %+v", out)
	}
	if !out.Favorites["local:/tmp\x00a.mp4"] || out.Folders["local:/tmp\x00."].Order != 2 {
		t.Fatalf("folders/favorites mismatch: %+v", out)
	}
}

func makeSyntheticJPEGWithEXIF(orientation uint16, dt string, order binary.ByteOrder) []byte {
	var tiff bytes.Buffer
	if order == binary.LittleEndian {
		tiff.WriteString("II")
	} else {
		tiff.WriteString("MM")
	}
	_ = binary.Write(&tiff, order, uint16(42))
	_ = binary.Write(&tiff, order, uint32(8)) // IFD0 offset

	// IFD0: 2 entries (Orientation, ExifIFDPointer)
	// Offset 8: count(2) + 2*12(24) + next(4) = 30 -> ExifIFD at 38
	exifIFDOff := uint32(38)
	_ = binary.Write(&tiff, order, uint16(2))
	// Tag 0x0112 Orientation (SHORT, count 1)
	_ = binary.Write(&tiff, order, uint16(0x0112))
	_ = binary.Write(&tiff, order, uint16(3))
	_ = binary.Write(&tiff, order, uint32(1))
	_ = binary.Write(&tiff, order, orientation)
	_ = binary.Write(&tiff, order, uint16(0))
	// Tag 0x8769 ExifIFDPointer (LONG, count 1)
	_ = binary.Write(&tiff, order, uint16(0x8769))
	_ = binary.Write(&tiff, order, uint16(4))
	_ = binary.Write(&tiff, order, uint32(1))
	_ = binary.Write(&tiff, order, exifIFDOff)
	_ = binary.Write(&tiff, order, uint32(0)) // next IFD

	// ExifIFD at offset 38: 1 entry (DateTimeOriginal)
	// Offset 38: count(2) + 12 + next(4) = 18 -> string at offset 56
	dtBytes := append([]byte(dt), 0)
	_ = binary.Write(&tiff, order, uint16(1))
	_ = binary.Write(&tiff, order, uint16(0x9003))
	_ = binary.Write(&tiff, order, uint16(2)) // ASCII
	_ = binary.Write(&tiff, order, uint32(len(dtBytes)))
	_ = binary.Write(&tiff, order, uint32(56))
	_ = binary.Write(&tiff, order, uint32(0))
	tiff.Write(dtBytes)

	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	var jpeg bytes.Buffer
	jpeg.Write([]byte{0xFF, 0xD8, 0xFF, 0xE1})
	_ = binary.Write(&jpeg, binary.BigEndian, uint16(len(payload)+2))
	jpeg.Write(payload)
	jpeg.Write([]byte{0xFF, 0xD9})
	return jpeg.Bytes()
}

func TestParseEXIFAndOrientation(t *testing.T) {
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		data := makeSyntheticJPEGWithEXIF(6, "2025:08:15 19:30:45", order)
		meta := parseEXIF(data)
		if meta.Orientation != 6 {
			t.Fatalf("orientation = %d, want 6", meta.Orientation)
		}
		want := time.Date(2025, 8, 15, 19, 30, 45, 0, time.Local)
		if !meta.Taken.Equal(want) {
			t.Fatalf("taken = %v, want %v", meta.Taken, want)
		}
	}

	// Verify 90 deg CW rotation (orientation 6) transforms 4x2 -> 2x4 cleanly.
	src := image.NewRGBA(image.Rect(0, 0, 4, 2))
	src.SetRGBA(0, 0, color.RGBA{R: 255, A: 255}) // top-left -> should move to top-right (1, 0)
	rot := applyOrientation(src, 6)
	if rot.Bounds().Dx() != 2 || rot.Bounds().Dy() != 4 {
		t.Fatalf("rotated bounds = %v, want 2x4", rot.Bounds())
	}
	if got := rot.RGBAAt(1, 0); got.R != 255 {
		t.Fatalf("rotated pixel (1,0) = %+v, want R=255", got)
	}
}

func TestImageLRU(t *testing.T) {
	cache := newImageLRU(2, 1024*1024)
	img1 := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img2 := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img3 := image.NewRGBA(image.Rect(0, 0, 4, 4))
	cache.Put("a", img1, nil)
	cache.Put("b", img2, nil)
	if _, ok := cache.Get("a"); !ok {
		t.Fatal("expected hit for a")
	}
	// 'a' is now MRU, so inserting 'c' must evict 'b'.
	cache.Put("c", img3, nil)
	if _, ok := cache.Get("b"); ok {
		t.Fatal("expected b to be evicted")
	}
	if _, ok := cache.Get("a"); !ok {
		t.Fatal("expected a to remain")
	}
	if _, ok := cache.Get("c"); !ok {
		t.Fatal("expected c to remain")
	}
}

func TestDiffuseOutput(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			src.SetRGBA(x, y, color.RGBA{R: 220, G: 100, B: 60, A: 255})
		}
	}
	amb := diffuse(src)
	if amb == nil || amb.Bounds().Dx() != 16 || amb.Bounds().Dy() != 16 {
		t.Fatalf("diffuse bounds = %v, want 16x16", amb.Bounds())
	}
	c := amb.RGBAAt(8, 8)
	if c.A != 255 || c.R <= c.B {
		t.Fatalf("diffuse center pixel = %+v, want warm non-transparent tint", c)
	}
}

func TestDramaImport(t *testing.T) {
	raw := `{"version":1,"name":"测试短剧","series":[{"title":"第一季","episodes":[{"title":"第1集","url":"https://example.com/1.mp4"}]}]}`
	store, err := source.Import(strings.NewReader(raw), "test")
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if store.Title() != "测试短剧" {
		t.Fatalf("title = %q", store.Title())
	}
}

func TestMasonryColumns(t *testing.T) {
	ratios := []float64{1.5, 0.7, 0.7, 1.4, 0.8, 1.2}
	cols := masonryColumns(len(ratios), 3, func(i int) float64 { return ratios[i] })
	if len(cols) != 3 {
		t.Fatalf("len(cols) = %d, want 3", len(cols))
	}
	seen := 0
	for _, c := range cols {
		seen += len(c)
	}
	if seen != len(ratios) {
		t.Fatalf("total placed = %d, want %d", seen, len(ratios))
	}
	// Column 0 gets item 0 (1.5), columns 1 & 2 get shorter items first (0.7, 0.7), so item 3 must NOT go into column 0.
	if len(cols[0]) > 2 {
		t.Fatalf("tall item column overloaded: %v", cols)
	}
}

func TestGridPreferenceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.json")
	prefs := preferences{Folders: map[string]rule{}, Favorites: map[string]bool{}, Resume: map[string]float64{}, GridMode: true}
	if err := prefs.save(path); err != nil {
		t.Fatal(err)
	}
	if !readPreferences(path).GridMode {
		t.Fatal("grid mode was not restored")
	}
}

func TestSystemAppearanceAndNativeMobileShell(t *testing.T) {
	// Desktop light mode must remain light (no hardcoded dark appearance), and switch cleanly to dark.
	var desktopClient *app
	desktopEnv := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: false}
	desktopApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		desktopClient = newApp(cx, filepath.Join(t.TempDir(), "library.json"))
		if cx.Dark() {
			t.Error("expected light mode when environment Dark=false")
		}
		if got := ui.AdaptOf(cx); got.System != ui.SystemOn || got.Touch != ui.TouchAuto || got.Compact != ui.CompactAuto {
			t.Errorf("unexpected Adapt = %+v", got)
		}
		return desktopClient.layout()
	}, nsgotest.Environment(desktopEnv), nsgotest.Size(1280, 800))
	if len(desktopApp.Query("text:AcayFlower")) == 0 {
		t.Fatal("expected welcome card title on desktop light mode")
	}
	desktopEnv.Dark = true
	desktopApp.SetEnvironment(desktopEnv)
	desktopApp.Settle()
	if !desktopClient.cx.Dark() {
		t.Error("expected dark mode after system environment switched to Dark=true")
	}

	// iOS phone must mount native UITabBar (TabShell) and UISwitch inside native NavPage settings.
	var iosClient *app
	iosApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		iosClient = newApp(cx, filepath.Join(t.TempDir(), "library.json"))
		return iosClient.layout()
	}, nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Dark: false}), nsgotest.Size(390, 844))

	tabBar := iosApp.FindMounted("tab-bar")
	if tabBar == nil || tabBar.Component == "" {
		t.Fatalf("expected native iOS TabBar component, got %+v", tabBar)
	}

	iosApp.Post(func() { iosClient.show("sort") })
	iosApp.Settle()
	sw := iosApp.FindMounted("label:单条循环播放")
	if sw == nil || sw.Component == "" {
		t.Fatalf("expected native iOS UISwitch component in settings page, got %+v", sw)
	}
}

func TestFeedCardRectAdaptive(t *testing.T) {
	stage := core.Size{Width: 1000, Height: 760}
	const (
		maxW = 1000.0 - 12.0*2 - 48.0
		maxH = 760.0 - 48.0 - 12.0
	)

	checkMaxed := func(name string, aspect float64, wantLand bool) {
		w, h, land := feedCardRect(stage, aspect, false)
		if land != wantLand {
			t.Fatalf("%s: land=%v, want %v", name, land, wantLand)
		}
		gotAspect := float64(w) / float64(h)
		if diff := gotAspect - aspect; diff < -0.02 || diff > 0.02 {
			t.Fatalf("%s: aspect distorted (cropped): got %.3f, want %.3f", name, gotAspect, aspect)
		}
		hitW := float64(w) >= maxW-0.5
		hitH := float64(h) >= maxH-0.5
		if !hitW && !hitH {
			t.Fatalf("%s: neither width (%.1f/%.1f) nor height (%.1f/%.1f) reached max", name, w, maxW, h, maxH)
		}
	}

	checkMaxed("ultra-tall 9:21", 9.0/21.0, false)
	checkMaxed("portrait 9:16", 9.0/16.0, false)
	checkMaxed("portrait 3:4", 3.0/4.0, false)
	checkMaxed("square 1:1", 1.0, false)
	checkMaxed("landscape 4:3", 4.0/3.0, true)
	checkMaxed("landscape 16:9", 16.0/9.0, true)

	fw, fh, _ := feedCardRect(stage, 16.0/9.0, true)
	if fw != stage.Width || fh != stage.Height {
		t.Fatalf("focused card = %.1fx%.1f, want full stage %.1fx%.1f", fw, fh, stage.Width, stage.Height)
	}
}

func TestPhotoCarouselHorizontalBars(t *testing.T) {
	var client *app
	testApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		client = newApp(cx, filepath.Join(t.TempDir(), "library.json"))
		client.items = []source.Item{
			{ID: "p1.jpg", Name: "p1.jpg", Kind: source.Image},
			{ID: "p2.jpg", Name: "p2.jpg", Kind: source.Image},
			{ID: "p3.jpg", Name: "p3.jpg", Kind: source.Image},
			{ID: "p4.jpg", Name: "p4.jpg", Kind: source.Image},
		}
		client.groups = []group{client.items}
		client.pos = cursor{Row: 0, Column: 0}
		client.rowSig.Set(0)
		client.colSig.Set(0)
		client.listRev.Set(1)
		return client.layout()
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: false}), nsgotest.Size(1200, 780))

	if testApp.FindMounted("id:photo-bars") == nil {
		t.Fatal("expected photo-bars container for 4-photo carousel")
	}
	for i := 0; i < 4; i++ {
		if testApp.FindMounted(fmt.Sprintf("id:photo-bar-%d", i)) == nil {
			t.Fatalf("missing photo-bar-%d", i)
		}
	}
	if len(testApp.Query("id:photo-bar-4")) != 0 {
		t.Fatal("unexpected 5th photo bar for 4-photo carousel")
	}
	testApp.Press("id:photo-bar-2")
	testApp.Settle()
	if got := client.colSig.GetUntracked(); got != 2 {
		t.Fatalf("after clicking photo-bar-2, col = %d, want 2", got)
	}
}

func TestHomeBookShelfExpands(t *testing.T) {
	root := t.TempDir()
	show := filepath.Join(root, "书架剧")
	if err := os.Mkdir(show, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(show, "01.mp4"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "library.json")
	prefs := preferences{
		Folders:     map[string]rule{},
		Favorites:   map[string]bool{},
		Resume:      map[string]float64{},
		Progress:    map[string]MediaProgress{},
		SeriesRoots: []string{root},
	}
	if err := prefs.save(config); err != nil {
		t.Fatal(err)
	}
	var client *app
	testApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		client = newApp(cx, config)
		return client.layout()
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: false}), nsgotest.Size(1200, 780))
	testApp.WaitUntil(2*time.Second, func() bool {
		return testApp.FindMounted("id:home-book-0") != nil
	})
	testApp.Press("id:home-book-0")
	testApp.WaitUntil(3*time.Second, func() bool {
		return testApp.FindMounted("id:book-preview") != nil
	})
}

func TestArrangeExplicitPluginGroups(t *testing.T) {
	items := []source.Item{
		{ID: "p2/1", Name: "post2 img", Kind: source.Image, Group: "p2"},
		{ID: "p2/2", Name: "post2 vid", Kind: source.Video, Group: "p2"},
		{ID: "p1/1", Name: "post1 img", Kind: source.Image, Group: "p1"},
	}
	groups, _ := arrange(items, rule{Order: 0}, maphash.MakeSeed())
	if len(groups) != 2 {
		t.Fatalf("len(groups) = %d, want 2 explicit plugin groups", len(groups))
	}
	if len(groups[0]) != 2 || groups[0][0].Group != "p2" || groups[0][1].Kind != source.Video {
		t.Fatalf("group 0 should preserve mixed image+video post p2 in creator order: %+v", groups[0])
	}
	if len(groups[1]) != 1 || groups[1][0].Group != "p1" {
		t.Fatalf("group 1 = %+v, want p1", groups[1])
	}
}

func TestPluginMarketAndMCPPanel(t *testing.T) {
	var client *app
	testApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		client = newApp(cx, filepath.Join(t.TempDir(), "library.json"))
		return client.layout()
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: false}), nsgotest.Size(1280, 800))

	testApp.Post(func() { client.show("plugins") })
	testApp.Settle()
	if testApp.FindMounted("id:settings") == nil || client.settingsTab.GetUntracked() != settingsPlugins || testApp.FindMounted("text:安装插件") == nil {
		t.Fatal("plugin management should open inside settings")
	}

	added, err := client.addMarketSource("My Market", "https://market.example.com")
	if err != nil {
		t.Fatalf("addMarketSource: %v", err)
	}
	if len(client.marketSources()) != 4 {
		t.Fatalf("expected 4 market sources (3 default + 1 custom), got %d", len(client.marketSources()))
	}

	testApp.Post(func() { client.pluginTabSig.Set(2) })
	testApp.Settle()
	testApp.Post(func() { client.settingsTab.Set(settingsMCP) })
	testApp.Settle()
	if testApp.FindMounted("label:开启 HTTP MCP 服务器") == nil {
		t.Fatal("missing MCP controls in settings")
	}
	testApp.Post(func() { client.settingsTab.Set(settingsLibrary) })
	testApp.Settle()
	if testApp.FindMounted("id:settings-library") == nil {
		t.Fatal("missing library settings")
	}
	testApp.Post(func() { client.settingsTab.Set(settingsPlayback) })
	testApp.Settle()
	if testApp.FindMounted("id:settings-playback") == nil {
		t.Fatal("missing playback settings")
	}

	if err := client.removeMarketSource(added.ID); err != nil {
		t.Fatalf("removeMarketSource: %v", err)
	}
	if len(client.marketSources()) != 3 {
		t.Fatalf("expected 3 market sources after removal, got %d", len(client.marketSources()))
	}

	// Verify right side inspector tabs (列表 / 详情 / 首页) & default cum.st Home pin mount cleanly.
	if len(client.prefs.HomePins) == 0 || client.prefs.HomePins[0].Target != "cum-st" {
		t.Fatalf("expected default cum-st pin on Home, got %+v", client.prefs.HomePins)
	}
	testApp.Post(func() { client.inspectorTabSig.Set(1) })
	testApp.Settle()
	testApp.Post(func() { client.inspectorTabSig.Set(2) })
	testApp.Settle()
	if testApp.FindMounted("id:side-inspector") == nil {
		t.Fatal("expected mounted side-inspector on desktop")
	}
}

func TestSegmentedTabsAlignment(t *testing.T) {
	var client *app
	testApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		client = newApp(cx, filepath.Join(t.TempDir(), "library.json"))
		client.store = &source.Collection{ID: "temp", Name: "测试目录"}
		client.hideQueue.Set(false)
		return client.layout()
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: false}), nsgotest.Size(1280, 800))

	insp := testApp.FindMounted("id:side-inspector")
	tabs := testApp.FindMounted("label:侧边栏切换")
	closeBtn := testApp.FindMounted("label:收起侧栏  Q")
	if insp == nil || tabs == nil || closeBtn == nil {
		t.Fatalf("missing inspector header controls: insp=%v tabs=%v close=%v", insp, tabs, closeBtn)
	}
	ib, tb, cb := insp.Bounds(), tabs.Bounds(), closeBtn.Bounds()
	if tb.Origin.X < ib.Origin.X || tb.Origin.X+tb.Size.Width >= cb.Origin.X {
		t.Fatalf("inspector tabs overlap or overflow close button: insp=%+v tabs=%+v close=%+v", ib, tb, cb)
	}
	if cb.Origin.X+cb.Size.Width > ib.Origin.X+ib.Size.Width {
		t.Fatalf("inspector close button overflows inspector: insp=%+v close=%+v", ib, cb)
	}
	tabMidY := tb.Origin.Y + tb.Size.Height/2
	closeMidY := cb.Origin.Y + cb.Size.Height/2
	if diff := tabMidY - closeMidY; diff < -1.5 || diff > 1.5 {
		t.Fatalf("inspector tabs vertical center %.1f != close button %.1f", tabMidY, closeMidY)
	}

	testApp.Post(func() { client.show("sort") })
	testApp.Settle()
	enhance := testApp.FindMounted("label:GPU 画质增强")
	if enhance == nil {
		t.Fatal("missing GPU 画质增强 segmented control")
	}
	if eb := enhance.Bounds(); eb.Size.Height > 36 || eb.Size.Width <= 0 || eb.Size.Width > 260 {
		t.Fatalf("unexpected GPU 画质增强 bounds: %+v", eb)
	}

	testApp.Post(func() { client.settingsTab.Set(settingsLibrary) })
	testApp.Settle()
	orderDir := testApp.FindMounted("label:顺序方向")
	if orderDir == nil {
		t.Fatal("missing 顺序方向 segmented control")
	}
	if ob := orderDir.Bounds(); ob.Size.Height > 36 || ob.Size.Width <= 0 || ob.Size.Width > 200 {
		t.Fatalf("unexpected 顺序方向 bounds: %+v", ob)
	}

	testApp.Post(func() {
		client.settingsTab.Set(settingsPlugins)
		client.pluginTabSig.Set(2)
	})
	testApp.Settle()
	fmtTabs := testApp.FindMounted("label:插件格式")
	if fmtTabs == nil {
		t.Fatal("missing 插件格式 segmented control")
	}
	if fb := fmtTabs.Bounds(); fb.Size.Height > 36 || fb.Size.Width < 400 {
		t.Fatalf("expected 插件格式 to stretch cleanly without height distortion: %+v", fb)
	}

	testApp.Post(func() { client.pluginTabSig.Set(1) })
	testApp.Settle()
	catTabs := testApp.FindMounted("label:插件分类筛选")
	if catTabs == nil {
		t.Fatal("missing 插件分类筛选 segmented control")
	}
	if cb := catTabs.Bounds(); cb.Size.Height > 36 || cb.Size.Width < 400 {
		t.Fatalf("expected 插件分类筛选 to stretch cleanly without height distortion: %+v", cb)
	}
}

func TestUIPolishFocusRolesAndNoLayoutShift(t *testing.T) {
	var client *app
	testApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		client = newApp(cx, filepath.Join(t.TempDir(), "library.json"))
		return client.layout()
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: false}), nsgotest.Size(1280, 800))

	if btn := testApp.FindMounted("id:home-book-0"); btn == nil {
		t.Fatal("missing home-book-0")
	}
	if !testApp.Exists("role:button 切换媒体源") {
		t.Fatal("top source switcher pill should expose button role")
	}

	// Verify expanding a home book reserves 116pt preview height while loading (zero layout shift).
	testApp.Post(func() {
		client.expandedBook = client.homeBooks()[0].id
		client.preview = bookPreview{busy: true}
		client.bumpHome()
	})
	testApp.Settle()
	preview := testApp.FindMounted("id:book-preview")
	if preview == nil || preview.Bounds().Size.Height < 116 {
		t.Fatalf("loading book preview should reserve full 116pt tile height, got %+v", preview)
	}

	testApp.Post(func() { client.show("sources") })
	testApp.Settle()
	for _, lbl := range []string{"本地文件夹", "本地短剧", "系统相册"} {
		if !testApp.Exists("role:dialog >> role:button " + lbl) {
			t.Fatalf("source quick tile %s missing button role", lbl)
		}
	}
}

func TestManifestIconsPlistAndPlatformIntegration(t *testing.T) {
	cfg, err := project.Load(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("project.Load failed: %v", err)
	}
	if cfg.Icon.Apple == "" || cfg.Icon.PNG == "" || cfg.Icon.Windows == "" || cfg.Icon.Linux == "" || cfg.Icon.Android == nil {
		t.Fatalf("expected all platform icons configured, got %+v", cfg.Icon)
	}
	if cfg.Icon.Android.Foreground == "" || cfg.Icon.Android.Background == "" || cfg.Icon.Android.Monochrome == "" {
		t.Fatalf("expected adaptive android icon layers, got %+v", cfg.Icon.Android)
	}
	if cfg.LaunchScreen == nil || cfg.LaunchScreen.Background == "" || cfg.LaunchScreen.Dark.Background == "" {
		t.Fatalf("expected light and dark launch_screen config, got %+v", cfg.LaunchScreen)
	}
	if cfg.IOSRequiresFullScreen() {
		t.Fatal("expected apple.requires_full_screen=false for iPad multitasking")
	}
	if !cfg.Android.LoopbackCleartext || !cfg.Android.UsesCleartextTraffic {
		t.Fatalf("expected android cleartext loopback+traffic flags enabled, got %+v", cfg.Android)
	}
	if _, ok := cfg.Apple.Info["NSAppTransportSecurity"]; !ok {
		t.Fatal("expected NSAppTransportSecurity in apple.info")
	}
	if len(cfg.FileTypes) < 5 {
		t.Fatalf("expected file_types declarations (including media, plugins, and folders), got %d", len(cfg.FileTypes))
	}

	var client *app
	testApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		client = newApp(cx, filepath.Join(t.TempDir(), "library.json"))
		return client.layout()
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), nsgotest.Size(1280, 800))

	testApp.PermissionAnswers[core.PermissionLocalNetwork] = core.PermissionDenied
	testApp.Post(func() {
		client.connectSMB([5]string{"192.168.1.10", "share", "", "", ""})
	})
	testApp.Settle()
	if !testApp.Exists("text:未授予本地网络权限") {
		t.Fatal("expected local network denied toast when PermissionLocalNetwork is refused")
	}

	mediaDir := t.TempDir()
	sampleImg := filepath.Join(mediaDir, "cover.png")
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sampleImg, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	testApp.DropFiles("id:home-book-0", sampleImg)
	testApp.Settle()
	if client.store == nil || client.store.Key() != localSourceKey(mediaDir) {
		t.Fatalf("expected DropFiles to open parent directory %q, got %v", mediaDir, client.store)
	}
}

func BenchmarkDiffuse(b *testing.B) {
	src := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = 180, 120, 90, 255
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = diffuse(src)
	}
}

func BenchmarkArrange10000(b *testing.B) {
	items := make([]source.Item, 10000)
	for i := range items {
		kind := source.Image
		ext := ".jpg"
		if i%4 == 0 {
			kind = source.Video
			ext = ".mp4"
		}
		items[i] = source.Item{
			ID:   fmt.Sprintf("dir/clip_%d%s", 10000-i, ext),
			Name: fmt.Sprintf("clip_%d%s", 10000-i, ext),
			Kind: kind,
			Size: int64(i * 1024),
		}
	}
	seed := maphash.MakeSeed()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = arrange(items, rule{Order: 0}, seed)
	}
}
