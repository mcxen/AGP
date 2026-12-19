package app

import (
	"context"
	"fmt"
	"hash/maphash"
	"image"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mcxen/AGP/src/plugin"
	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
)

type hudTone uint8

const (
	hudDefault hudTone = iota
	hudAccent
	hudMuted
	hudRose
)

type hudBadge struct {
	icon  *core.SVG
	label string
	tone  hudTone
	seq   uint64
}

type app struct {
	cx           *core.Scope
	engine       *engine
	thumbs       *thumbPool
	plugins      *plugin.Manager
	pluginsReady chan struct{}
	cache        *historyCache
	toaster      *ui.Toaster
	queueRef     core.Ref

	rowSig          *core.Signal[int]
	colSig          *core.Signal[int]
	listRev         *core.Signal[int]
	sourceRev       *core.Signal[int]
	pluginRev       *core.Signal[int]
	marketRev       *core.Signal[int]
	mcpRev          *core.Signal[int]
	homeRev         *core.Signal[int]
	pluginTabSig    *core.Signal[int]
	settingsTab     *core.Signal[int]
	inspectorTabSig *core.Signal[int]
	favRev          *core.Signal[int]
	panelSig        *core.Signal[string]
	filterSig       *core.Signal[string]
	searchSig       *core.Signal[string]
	compact         *core.Signal[bool]
	focus           *core.Signal[bool]
	hideLibrary     *core.Signal[bool]
	hideQueue       *core.Signal[bool]
	hudSig          *core.Signal[hudBadge]
	hudVisible      *core.Signal[bool]
	autoHide        *core.Signal[bool]
	feedMode        *core.Signal[bool]
	seriesAutoNext  *core.Signal[bool]
	autoCheckUpdates *core.Signal[bool]
	updateChecking   *core.Signal[bool]
	updateLatest     *core.Signal[string]
	updateLastCheck  *core.Signal[time.Time]
	updateError      *core.Signal[string]
	boostSig        *core.Signal[float64]
	sleepText       *core.Signal[string]
	gridMode        *core.Signal[bool]
	gridLimit       *core.Signal[int]
	gridRev         *core.Signal[int]
	mobileTab       *core.Signal[int]
	mobileNav       *base.Nav[string]
	sidebarExpanded *core.Signal[bool]
	sourceSearchRef core.Ref
	treeActive      bool
	browseCancel    context.CancelFunc
	browseID        uint64
	browseLoading   *core.Signal[bool]
	browseMode      string
	browseKey       string
	browsePage      int
	browseHasMore   bool
	browseAutoplay  bool

	prefs               preferences
	config              string
	sources             []source.Source
	store               source.Source
	shelf               *seriesShelf
	expandedBook        string
	preview             bookPreview
	bookArt             map[string]bookCover
	feeds               map[string]feedSession
	playing             source.Item
	dir                 string
	folders             []source.Item
	items               []source.Item
	groups              []group
	filtered            []cursor
	pos                 cursor
	seed                maphash.Seed
	scanCancel          context.CancelFunc
	mediaCtx            context.Context
	cancelMedia         context.CancelFunc
	scanID              uint64
	saveLater           func() bool
	hudCancel           func() bool
	hudHideCancel       func() bool
	hudHovering         bool
	hudSeq              uint64
	holdCancel          func() bool
	boostPrevRate       float64
	boostConsumed       bool
	sleepCancel         func() bool
	sleepAfterItem      bool
	sleepUntil          time.Time
	awakeRelease        func()
	temporary           []string
	wheelX              float64
	wheelY              float64
	wheelAt             time.Time
	wheelClaim          bool
	form                [5]string
	subscription        string
	pluginInstallInput  string
	pluginCreatorInputs map[string]string
	pluginParamDrafts   map[string]map[string]string
	expandingGroups     map[string]bool
	homeCards           []homeSourceSnapshot
	market              marketState
	mcp                 mcpRunner
	mcpPortInput        string
	mcpPublicInput      string
	provider            int
	generation          uint64
	exifCache           map[string]time.Time
	exifGen             uint64
	aspectMu            sync.RWMutex
	aspectCache         map[string]float64
	sourceStates        map[string]sourceViewState
}

func WindowOptions() []nsgo.Option {
	options := []nsgo.Option{
		nsgo.WindowSize(1320, 840),
		nsgo.Appearance(core.AppearanceSystem),
	}
	if runtime.GOOS == "darwin" {
		options = append(
			options,
			nsgo.WindowTitleBar(core.TitleBarHidden, 52),
			nsgo.WindowNativeInactiveAppearance(),
		)
	}
	options = append(options, nativeOptions()...)
	return options
}

func Run() {
	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		if args[i] == "--mcp-stdio" {
			RunMCPStdio()
			return
		}
		if args[i] == "--convert-idj" {
			if i+2 >= len(args) {
				fmt.Fprintln(os.Stderr, "用法: --convert-idj <idj-plugins目录> <afp1输出目录>")
				os.Exit(2)
			}
			idx, err := plugin.ConvertIDJRepo(args[i+1], args[i+2])
			if err != nil {
				fmt.Fprintf(os.Stderr, "转换失败: %v\n", err)
				os.Exit(1)
			}
			fmt.Printf("成功转换 %d 个插件到 %s\n", len(idx.Plugins), args[i+2])
			return
		}
	}
	nsgo.Run(Root, WindowOptions()...)
}

func Root(cx *core.Scope) core.Node {
	root := cx.DataDir()
	if root == "" {
		root, _ = os.UserConfigDir()
	}
	config := filepath.Join(root, "AcayFlower", "library.json")
	client := newApp(cx, config)
	if len(os.Args) > 2 && os.Args[1] == "--series" {
		client.openSeriesRoot(os.Args[2])
	} else if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		client.openPath(os.Args[1])
	}
	return client.layout()
}

func newApp(cx *core.Scope, config string) *app {
	prefs := readPreferences(config)
	cache := openHistoryCache(filepath.Join(filepath.Dir(config), "history.sqlite3"))

	// Enable native system controls (NSSwitch/UISwitch/Material 3), adaptive sheets on mobile, and touch sizing.
	ui.SetAdapt(cx, ui.Adapt{
		Touch:   ui.TouchAuto,
		Compact: ui.CompactAuto,
		System:  ui.SystemOn,
	})

	cx.SetTitle("AcayFlower")
	theme := core.DefaultTheme()
	lightAccent := core.RGB(0xfe2c55)
	darkAccent := core.RGB(0xff3b5c)
	theme.Light.Background = core.RGB(0xf7f7f8)
	theme.Light.Surface = core.RGB(0xffffff)
	theme.Light.SurfaceHover = core.RGBA(0x000000, .05)
	theme.Light.SurfacePressed = core.RGBA(0x000000, .09)
	theme.Light.Border = core.RGBA(0x000000, .09)
	theme.Light.SetColor("inset", core.RGB(0xf1f1f4))
	theme.Light.SetColor("raised", core.RGB(0xffffff))
	theme.Light.SetColor("line", core.RGBA(0x000000, .07))
	theme.Light.Accent = lightAccent
	theme.Light.AccentHover = core.RGB(0xe52248)
	theme.Light.AccentPressed = core.RGB(0xcc1b3e)
	theme.Light.AccentText = core.RGB(0xffffff)
	theme.Light.Focus = lightAccent
	theme.Light.Selection = core.RGBA(0xfe2c55, .16)
	theme.Light.SetColor("accentFill", lightAccent)

	theme.Dark.Background = core.RGB(0x0b0b0e)
	theme.Dark.Surface = core.RGB(0x141418)
	theme.Dark.SurfaceHover = core.RGBA(0xffffff, .07)
	theme.Dark.SurfacePressed = core.RGBA(0xffffff, .12)
	theme.Dark.Border = core.RGBA(0xffffff, .10)
	theme.Dark.SetColor("inset", core.RGB(0x1c1c22))
	theme.Dark.SetColor("raised", core.RGB(0x222229))
	theme.Dark.SetColor("line", core.RGBA(0xffffff, .08))
	theme.Dark.Accent = darkAccent
	theme.Dark.AccentHover = core.RGB(0xff5270)
	theme.Dark.AccentPressed = core.RGB(0xe6294a)
	theme.Dark.AccentText = core.RGB(0xffffff)
	theme.Dark.Focus = darkAccent
	theme.Dark.Selection = core.RGBA(0xff3b5c, .22)
	theme.Dark.SetColor("accentFill", darkAccent)
	cx.SetTheme(theme)

	client := &app{
		cx:                  cx,
		config:              config,
		prefs:               prefs,
		rowSig:              core.NewSignal(cx, 0),
		colSig:              core.NewSignal(cx, 0),
		listRev:             core.NewSignal(cx, 0),
		sourceRev:           core.NewSignal(cx, 0),
		pluginRev:           core.NewSignal(cx, 0),
		marketRev:           core.NewSignal(cx, 0),
		mcpRev:              core.NewSignal(cx, 0),
		homeRev:             core.NewSignal(cx, 0),
		pluginTabSig:        core.NewSignal(cx, 0),
		settingsTab:         core.NewSignal(cx, 0),
		inspectorTabSig:     core.NewSignal(cx, 0),
		favRev:              core.NewSignal(cx, 0),
		panelSig:            core.NewSignal(cx, ""),
		filterSig:           core.NewSignal(cx, ""),
		searchSig:           core.NewSignal(cx, ""),
		compact:             core.NewSignal(cx, !cx.Env().Desktop()),
		focus:               core.NewSignal(cx, false),
		hideLibrary:         core.NewSignal(cx, prefs.HideLibrary),
		hideQueue:           core.NewSignal(cx, prefs.HideQueue),
		hudSig:              core.NewSignal(cx, hudBadge{}),
		hudVisible:          core.NewSignal(cx, true),
		autoHide:            core.NewSignal(cx, prefs.autoHideEnabled()),
		feedMode:            core.NewSignal(cx, prefs.FeedMode),
		seriesAutoNext:      core.NewSignal(cx, prefs.seriesAutoNextEnabled()),
		autoCheckUpdates:    core.NewSignal(cx, prefs.autoCheckUpdatesEnabled()),
		updateChecking:      core.NewSignal(cx, false),
		updateLatest:        core.NewSignal(cx, ""),
		updateLastCheck:     core.NewSignal(cx, time.Time{}),
		updateError:         core.NewSignal(cx, ""),
		boostSig:            core.NewSignal(cx, 0.0),
		sleepText:           core.NewSignal(cx, ""),
		gridMode:            core.NewSignal(cx, false),
		gridLimit:           core.NewSignal(cx, gridInitialLimit),
		gridRev:             core.NewSignal(cx, 0),
		mobileTab:           core.NewSignal(cx, 0),
		mobileNav:           base.NewNav(cx, "tabs"),
		sidebarExpanded:     core.NewSignal(cx, prefs.SidebarExpanded),
		browseLoading:       core.NewSignal(cx, false),
		toaster:             ui.NewToaster(cx),
		thumbs:              newThumbPool(cx, 3, 256, cache),
		plugins:             plugin.NewManager(filepath.Join(filepath.Dir(config), "plugins")),
		pluginsReady:        make(chan struct{}),
		cache:               cache,
		seed:                maphash.MakeSeed(),
		dir:                 ".",
		exifCache:           make(map[string]time.Time),
		aspectCache:         make(map[string]float64),
		sourceStates:        make(map[string]sourceViewState),
		pluginCreatorInputs: make(map[string]string),
		pluginParamDrafts:   make(map[string]map[string]string),
		expandingGroups:     make(map[string]bool),
		homeCards:           homeCardsFromPreferences(prefs),
		bookArt:             make(map[string]bookCover),
		feeds:               make(map[string]feedSession),
	}
	client.mediaCtx, client.cancelMedia = context.WithCancel(context.Background())
	client.cache.async(func() {
		err := client.plugins.EnsureBuiltins()
		close(client.pluginsReady)
		cx.Post(func() {
			client.bumpPlugins()
			if err != nil {
				client.toast(ui.ToastError, "内置插件初始化失败", err.Error())
			}
		})
	})
	client.loadCachedHistory()

	client.thumbs.onAspect = func(path string, w, h int) {
		r := clampAspect(float64(h) / float64(w))
		client.aspectMu.Lock()
		old, existed := client.aspectCache[path]
		client.aspectCache[path] = r
		client.aspectMu.Unlock()
		if !existed || math.Abs(old-r) > 0.08 {
			if client.gridMode.GetUntracked() {
				client.gridRev.Update(func(v int) int { return v + 1 })
			}
		}
	}

	client.engine = newEngine(cx, prefs.Volume, prefs.Rate, prefs.loopEnabled(), prefs.FitCover, prefs.Enhance)
	client.engine.onShow = client.presented
	client.engine.onFail = func(err error) {
		client.toast(ui.ToastError, "无法载入媒体", err.Error()+"（可继续切换）")
	}
	client.engine.onPoster = func(uri string, preview *image.RGBA) {
		client.thumbs.Seed(uri, preview)
	}

	client.bind()
	client.installMenus()
	if prefs.UpdateLastCheck > 0 {
		client.updateLastCheck.Set(time.Unix(prefs.UpdateLastCheck, 0))
	}
	client.startIOSUpdateScheduler()
	cx.OnOpenFiles(func(paths []string) {
		for _, item := range paths {
			if strings.TrimSpace(item) != "" {
				client.openPath(item)
				break
			}
		}
	})

	cx.Effect(func() {
		client.compact.Set(cx.Env().Window().Width < 800)
	})

	// Auto-advance or sleep-after-item when a non-looping video finishes.
	cx.Effect(func() {
		buffer := client.engine.shown()
		if buffer != nil && buffer.kind == source.Video && buffer.video.ended() {
			cx.Post(func() {
				if buffer != client.engine.shownUntracked() || !buffer.video.ended() || buffer.key != client.engine.target {
					return
				}
				// Clear saved resume position on video completion.
				if item := client.selected(); item.ID != "" {
					delete(client.prefs.Resume, client.key(item))
					client.persist()
				}
				if client.sleepAfterItem {
					client.setSleepTimer(0, false)
					client.engine.paused.Set(true)
					client.engine.apply()
					client.wakeHUD()
					client.toast(ui.ToastInfo, "定时关闭已触发", "当前视频播完，已自动暂停")
					return
				}
				if !client.engine.loop.GetUntracked() {
					client.advancePlayback()
				}
			})
		}
	})

	// Keep floating HUD visible whenever paused, viewing photos, or dialog open; arm auto-hide when video plays.
	cx.Effect(func() {
		_ = client.engine.active.Get()
		_ = client.engine.paused.Get()
		_ = client.panelSig.Get()
		_ = client.autoHide.Get()
		cx.Post(client.wakeHUD)
	})

	// Hide iOS/Android system bars natively in focus/immersion mode.
	cx.Effect(func() {
		if mobile.IsAvailable(cx) {
			mobile.Immersive(cx, client.focus.Get())
		}
	})

	// Keep display awake while a video is actively playing; release immediately when paused/photo/idle.
	cx.Effect(func() {
		buffer := client.engine.shown()
		paused := client.engine.paused.Get()
		playingVideo := buffer != nil && buffer.kind == source.Video && !paused && !buffer.video.ended()
		if playingVideo && client.awakeRelease == nil {
			client.awakeRelease = cx.KeepAwake("AcayFlower 正在播放视频", core.KeepAwakeOptions{Display: true})
		} else if !playingVideo && client.awakeRelease != nil {
			client.awakeRelease()
			client.awakeRelease = nil
		}
	})

	if client.prefs.MCP.Enabled {
		client.applyMCP()
	}

	cx.Cleanup(func() {
		client.cancelMedia()
		if client.browseCancel != nil {
			client.browseCancel()
		}
		if client.market.cancel != nil {
			client.market.cancel()
		}
		client.mcp.stop()
		client.saveResume()
		if client.scanCancel != nil {
			client.scanCancel()
		}
		if client.saveLater != nil {
			client.saveLater()
		}
		if client.hudCancel != nil {
			client.hudCancel()
		}
		if client.hudHideCancel != nil {
			client.hudHideCancel()
		}
		if client.holdCancel != nil {
			client.holdCancel()
		}
		if client.sleepCancel != nil {
			client.sleepCancel()
		}
		if client.awakeRelease != nil {
			client.awakeRelease()
			client.awakeRelease = nil
		}
		client.prefs.save(config)
		client.cache.close()
		for _, store := range client.sources {
			store.Close()
		}
		for _, file := range client.temporary {
			os.Remove(file)
		}
	})
	return client
}

func (client *app) bumpList()   { client.listRev.Update(func(v int) int { return v + 1 }) }
func (client *app) bumpSource() { client.sourceRev.Update(func(v int) int { return v + 1 }) }
func (client *app) bumpFav()    { client.favRev.Update(func(v int) int { return v + 1 }) }

func homeCardsFromPreferences(prefs preferences) []homeSourceSnapshot {
	cards := make([]homeSourceSnapshot, 0, len(prefs.Local))
	for _, target := range prefs.Local {
		key := localSourceKey(target)
		last, _ := prefs.latestProgress(key)
		cards = append(cards, homeSourceSnapshot{
			SourceKey: key,
			Target:    target,
			Title:     filepath.Base(target),
			Kind:      "local",
			Last:      last,
			Updated:   last.Updated,
		})
	}
	return cards
}

func (client *app) loadCachedHistory() {
	if client.cache == nil {
		return
	}
	client.cache.async(func() {
		cards, sourceErr := client.cache.loadHomeSources()
		covers := client.cache.readBookCovers()
		client.cx.Post(func() {
			for key, art := range covers {
				if _, exists := client.bookArt[key]; !exists {
					client.bookArt[key] = art
				}
			}
			if sourceErr == nil && len(cards) > 0 {
				client.homeCards = mergeHomeCards(client.homeCards, cards)
			}
			client.bumpHome()
		})
		progress, progressErr := client.cache.loadProgress()
		client.cx.Post(func() {
			if progressErr == nil {
				for _, item := range progress {
					if old, ok := client.prefs.Progress[item.Key]; ok && !item.Updated.After(old.Updated) {
						continue
					}
					client.prefs.Progress[item.Key] = item
					if item.Kind == string(source.Video) && item.Position >= 3 && item.Duration >= 15 && item.Position < item.Duration-3 {
						client.prefs.Resume[item.Key] = item.Position
					}
				}
				for _, store := range client.sources {
					if catalog, ok := store.(*source.Collection); ok && strings.HasPrefix(store.Key(), "drama:") {
						client.prefs.migrateCatalog(catalog)
					}
				}
			}
			client.bumpHome()
		})
	})
}

func mergeHomeCards(current, cached []homeSourceSnapshot) []homeSourceSnapshot {
	byKey := make(map[string]homeSourceSnapshot, len(current)+len(cached))
	for _, card := range append(append([]homeSourceSnapshot(nil), current...), cached...) {
		if old, ok := byKey[card.SourceKey]; !ok || card.Updated.After(old.Updated) {
			byKey[card.SourceKey] = card
		}
	}
	result := make([]homeSourceSnapshot, 0, len(byKey))
	for _, card := range byKey {
		result = append(result, card)
	}
	slices.SortStableFunc(result, func(a, b homeSourceSnapshot) int {
		return b.Updated.Compare(a.Updated)
	})
	return result
}

func (client *app) recordProgress(item source.Item) {
	if client.store == nil || item.ID == "" {
		return
	}
	key := client.key(item)
	progress := MediaProgress{
		Key:       key,
		SourceKey: client.store.Key(),
		ItemID:    item.ID,
		Name:      item.Name,
		URI:       item.URI,
		Kind:      string(item.Kind),
		Updated:   time.Now(),
	}
	if item.Kind == source.Video {
		if current := client.engine.shownUntracked(); current != nil && current.key == client.engine.target && current.kind == source.Video {
			progress.Position = current.video.position().Seconds()
			progress.Duration = current.video.duration().Seconds()
		}
	}
	client.prefs.Progress[key] = progress
	if len(client.prefs.Progress) > 2000 {
		for oldKey, old := range client.prefs.Progress {
			if old.Updated.Before(progress.Updated) {
				delete(client.prefs.Progress, oldKey)
				if len(client.prefs.Progress) <= 2000 {
					break
				}
			}
		}
	}
	client.persist()
	client.saveHomeSnapshot(progress)
	if client.cache != nil {
		client.cache.async(func() { _ = client.cache.saveProgress(progress) })
	}
}

func (client *app) saveHomeSnapshot(progress MediaProgress) {
	if client.store == nil {
		return
	}
	target := client.store.Key()
	kind := "plugin"
	if strings.HasPrefix(target, "local:") {
		target = strings.TrimPrefix(target, "local:")
		kind = "local"
	} else if strings.HasPrefix(target, "series:") {
		kind = "series"
	}
	snapshot := homeSourceSnapshot{
		SourceKey: client.store.Key(),
		Target:    target,
		Title:     client.store.Title(),
		Kind:      kind,
		Last:      progress,
		Updated:   progress.Updated,
	}
	client.homeCards = mergeHomeCards(client.homeCards, []homeSourceSnapshot{snapshot})
	client.bumpHome()
	if client.cache != nil {
		client.cache.async(func() { _ = client.cache.saveHomeSource(snapshot) })
	}
}

func (client *app) rememberLocalSource(target string) {
	key := localSourceKey(target)
	last, _ := client.prefs.latestProgress(key)
	snapshot := homeSourceSnapshot{
		SourceKey: key,
		Target:    target,
		Title:     filepath.Base(target),
		Kind:      "local",
		Last:      last,
		Updated:   last.Updated,
	}
	client.homeCards = mergeHomeCards(client.homeCards, []homeSourceSnapshot{snapshot})
	if client.cache != nil {
		client.cache.async(func() { _ = client.cache.saveHomeSource(snapshot) })
	}
}

func (client *app) toast(kind ui.ToastType, titleText, desc string) {
	client.toaster.Show(ui.ToastContent{
		ID:          titleText,
		Type:        kind,
		Title:       titleText,
		Description: desc,
		Duration:    3200 * time.Millisecond,
	})
}

// after arms a timer owned by cx itself rather than whatever transient
// core.Dynamic/core.Show scope happens to be dispatching the current event.
func after(cx *core.Scope, d time.Duration, fn func()) func() bool {
	var stop func() bool
	cx.Run(func() {
		stop = cx.AfterFunc(d, fn)
	})
	return stop
}

func (client *app) flashHUD(icon *core.SVG, label string, tone hudTone) {
	if client.hudCancel != nil {
		client.hudCancel()
	}
	client.hudSeq++
	seq := client.hudSeq
	client.hudSig.Set(hudBadge{icon: icon, label: label, tone: tone, seq: seq})
	client.hudCancel = after(client.cx, 720*time.Millisecond, func() {
		if client.hudSeq == seq {
			client.hudSig.Set(hudBadge{})
		}
	})
}

func (client *app) show(panel string) {
	switch panel {
	case "plugins":
		client.pluginTabSig.Set(0)
		client.settingsTab.Set(settingsPlugins)
		panel = "sort"
	case "librarySettings":
		client.settingsTab.Set(settingsLibrary)
		panel = "sort"
	case "sort":
		client.settingsTab.Set(settingsPlayback)
	}
	if client.panelSig.GetUntracked() == "smb" && panel != "smb" {
		client.form[3] = ""
	}
	if mobile.IsAvailable(client.cx) && panel != "" {
		switch panel {
		case "sources":
			client.mobileNav.PopToRoot()
			client.mobileTab.Set(2)
			return
		case "queue":
			client.mobileNav.Push("queue")
			return
		case "sort":
			client.mobileNav.PopToRoot()
			client.mobileTab.Set(3)
			return
		case "folders", "smb", "drama", "help":
			client.mobileNav.Push(panel)
			return
		}
	}
	client.panelSig.Set(panel)
}

func (client *app) persist() {
	if client.saveLater != nil {
		client.saveLater()
	}
	client.saveLater = after(client.cx, 450*time.Millisecond, func() {
		if err := client.prefs.save(client.config); err != nil {
			client.toast(ui.ToastError, "保存设置失败", err.Error())
		}
	})
}

func (client *app) directoryKey() string {
	if client.store == nil {
		return ""
	}
	return client.store.Key() + "\x00" + client.dir
}

func (client *app) pref() rule { return client.prefs.Folders[client.directoryKey()] }
func (client *app) key(item source.Item) string {
	if client.store == nil {
		return item.ID
	}
	return client.store.Key() + "\x00" + item.ID
}
func (client *app) playbackKey(item source.Item) string {
	if filepath.IsAbs(item.URI) && item.Kind == source.Image {
		return fmt.Sprintf("file:%s:%d:%d", item.URI, item.Size, item.Modified.UnixNano())
	}
	if item.Kind == source.Image && item.URI != "" && client.store != nil {
		if _, ok := client.store.(source.GroupExpander); ok {
			return remoteThumbKey(client.store.Key(), item.URI)
		}
	}
	return fmt.Sprintf("%d:%s", client.generation, client.key(item))
}
func (client *app) selected() source.Item { return client.pos.item(client.groups) }

func (client *app) openPath(name string) {
	if parsed, err := url.Parse(name); err == nil && parsed.Scheme == "file" {
		name = parsed.Path
	}
	var target string
	if info, err := os.Stat(name); err == nil && !info.IsDir() {
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".afplugin", ".idjplugin", ".bar", ".mjs", ".js", ".ts":
			client.installPluginLocation(name)
			return
		case ".json":
			if data, err := os.ReadFile(name); err == nil {
				if _, pErr := plugin.ParseAFP(data); pErr == nil {
					client.installPluginLocation(name)
					return
				}
				if _, pErr := plugin.ParseIndex(data, name); pErr == nil {
					client.installPluginLocation(name)
					return
				}
			}
			client.importCatalog(name)
			return
		}
		target = filepath.Base(name)
		name = filepath.Dir(name)
	}
	store, err := source.Local(name)
	if err != nil {
		client.toast(ui.ToastError, "无法打开路径", err.Error())
		return
	}
	client.scanSource(store, ".", scanOptions{register: true, target: target})
}

func (client *app) openLocalBook(root string, last MediaProgress) {
	if last.SourceKey != localSourceKey(root) || !fs.ValidPath(last.ItemID) || last.ItemID == "." {
		client.openPath(root)
		return
	}
	store, err := source.Local(root)
	if err != nil {
		client.toast(ui.ToastError, "无法打开路径", err.Error())
		return
	}
	dir := path.Dir(last.ItemID)
	for parent := dir; parent != "."; {
		parent = path.Dir(parent)
		pref := client.prefs.Folders[store.Key()+"\x00"+parent]
		if pref.Recursive && pref.Last == last.ItemID {
			dir = parent
			break
		}
	}
	client.scanSource(store, dir, scanOptions{register: true, target: last.ItemID, resume: true})
}

func recent(items []string, value string, limit int) []string {
	items = slices.DeleteFunc(items, func(item string) bool { return value == item })
	return append([]string{value}, items[:min(limit-1, len(items))]...)
}

func (client *app) add(store source.Source) {
	dir := "."
	if state, ok := client.sourceStates[store.Key()]; ok && fs.ValidPath(state.Dir) {
		dir = state.Dir
	}
	client.scanSource(store, dir, scanOptions{register: true})
}

func (client *app) rememberStore(store source.Source) {
	for index, old := range client.sources {
		if old.Key() == store.Key() {
			client.sources = slices.Delete(client.sources, index, index+1)
			if old != store {
				client.forgetFeed(old)
				go old.Close()
			}
			break
		}
	}
	client.sources = append([]source.Source{store}, client.sources...)
	client.bumpSource()
}

func (client *app) removeSource(key string) {
	if client.store != nil && client.store.Key() == key {
		client.goHome()
	} else if client.preview.store != nil && client.preview.store.Key() == key {
		client.collapseBook()
	}
	client.sources = slices.DeleteFunc(client.sources, func(store source.Source) bool {
		if store.Key() != key {
			return false
		}
		client.forgetFeed(store)
		go store.Close()
		return true
	})
	client.prefs.Local = slices.DeleteFunc(client.prefs.Local, func(target string) bool {
		return localSourceKey(target) == key
	})
	client.persist()
	client.bumpSource()
	client.bumpHome()
}

func (client *app) begin() (context.Context, uint64) {
	if client.scanCancel != nil {
		client.scanCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	client.scanCancel = cancel
	client.scanID++
	return ctx, client.scanID
}

func (client *app) scan(store source.Source, dir string) {
	client.scanSource(store, dir, scanOptions{})
}

type scanOptions struct {
	register  bool
	connected bool
	feed      string
	target    string
	resume    bool
}

func (client *app) scanSource(store source.Source, dir string, options scanOptions) {
	if store == nil {
		return
	}
	ctx, id := client.begin()
	owned := options.register && !slices.Contains(client.sources, store) && store != client.store
	client.show("")
	client.engine.loading.Set(true)
	recursive := client.prefs.Folders[store.Key()+"\x00"+dir].Recursive
	rootRecursive := client.prefs.Folders[store.Key()+"\x00."].Recursive
	go func() {
		folders, media, err := source.Scan(ctx, store, dir, recursive)
		missing := options.resume && !slices.ContainsFunc(media, func(item source.Item) bool {
			return item.ID == options.target
		})
		if missing && dir != "." && ctx.Err() == nil {
			dir = "."
			folders, media, err = source.Scan(ctx, store, dir, rootRecursive)
		}
		client.cx.Post(func() {
			if id != client.scanID || err != nil {
				if owned {
					go store.Close()
				}
				if id == client.scanID {
					client.engine.loading.Set(false)
					client.toast(ui.ToastError, "读取目录失败", err.Error())
				}
				return
			}
			client.engine.loading.Set(false)
			client.saveResume()
			if options.register {
				client.rememberStore(store)
				if options.feed != "" {
					client.feeds[options.feed] = feedSession{store, time.Now()}
				}
				if client.cx.Env().Desktop() && strings.HasPrefix(store.Key(), "local:") {
					absolute := strings.TrimPrefix(store.Key(), "local:")
					client.prefs.Local = recent(client.prefs.Local, absolute, 8)
					client.rememberLocalSource(absolute)
					desktop.AddRecentFile(client.cx, absolute)
					client.persist()
				}
			}
			if options.connected {
				client.toast(ui.ToastSuccess, "已连接", store.Title())
			}
			if options.target != "" && !missing {
				client.gridMode.Set(false)
			} else if client.store == nil && client.shelf == nil && client.expandedBook == "" && !mobile.IsAvailable(client.cx) {
				client.gridMode.Set(client.prefs.GridMode)
			}
			client.playing = source.Item{}
			client.shelf = nil
			client.expandedBook = ""
			client.preview = bookPreview{}
			client.generation++
			client.cancelMedia()
			client.mediaCtx, client.cancelMedia = context.WithCancel(context.Background())
			client.expandingGroups = make(map[string]bool)
			client.thumbs.resetPending()
			client.store = store
			client.dir = dir
			if client.browseCancel != nil {
				client.browseCancel()
				client.browseCancel = nil
			}
			client.browseLoading.Set(false)
			client.treeActive = false
			state := client.sourceState()
			state.Dir = dir
			if state.TreeExpanded == nil {
				state.TreeExpanded = map[string]bool{}
			}
			if state.TreeChildren == nil {
				state.TreeChildren = map[string][]source.Item{}
			}
			if state.TreeLoading == nil {
				state.TreeLoading = map[string]bool{}
			}
			if state.TreeErrors == nil {
				state.TreeErrors = map[string]string{}
			}
			client.sourceStates[store.Key()] = state
			profile := client.activeSourceProfile()
			restoreSearch := ""
			restoreCategory := ""
			if profile.Capabilities.RemoteSearch && strings.TrimSpace(state.Search) != "" {
				restoreSearch = strings.TrimSpace(state.Search)
			} else if profile.Capabilities.Categories && strings.TrimSpace(state.CategoryID) != "" {
				restoreCategory = strings.TrimSpace(state.CategoryID)
			}
			if catalog, ok := store.(*source.Collection); ok && strings.HasPrefix(store.Key(), "drama:") {
				client.prefs.migrateCatalog(catalog)
				client.persist()
			}
			if missing {
				client.toast(ui.ToastWarning, "上次观看的文件已失效", "已打开媒体源根目录")
			} else if options.target != "" {
				pref := client.pref()
				pref.Last = options.target
				client.prefs.Folders[client.directoryKey()] = pref
			}
			client.filterSig.Set("")
			client.searchSig.Set("")
			client.folders = folders
			client.items = media
			if strings.HasPrefix(store.Key(), "local:") && dir == "." && len(media) > 0 {
				client.updateBookCover(store.Key(), localCover(media[0]))
			}
			client.bumpSource()
			client.groups, client.pos = arrange(client.items, client.pref(), client.seed)
			client.refreshQueue()
			if client.gridMode.GetUntracked() {
				client.engine.clear()
				client.rowSig.Set(client.pos.Row)
				client.colSig.Set(client.pos.Column)
			} else if restoreSearch != "" {
				client.browseAutoplay = true
				client.browseSearch(restoreSearch)
			} else if restoreCategory != "" {
				client.browseAutoplay = true
				client.browseCategory(restoreCategory)
			} else {
				client.play()
			}
			if client.pref().Order == 3 {
				client.ensureEXIFTaken()
			}
			browseFolders := len(media) == 0 && len(folders) > 0
			if mobile.IsAvailable(client.cx) {
				client.mobileNav.PopToRoot()
				if browseFolders {
					client.mobileTab.Set(2)
				} else {
					client.mobileTab.Set(0)
				}
			} else if browseFolders {
				client.show("folders")
			}
		})
	}()
}

// ensureEXIFTaken lazily extracts EXIF DateTimeOriginal in parallel when sorting by Taken time.
func (client *app) ensureEXIFTaken() {
	var todo []int
	for i, it := range client.items {
		if it.Kind != source.Image || !it.Taken.IsZero() || !filepath.IsAbs(it.URI) {
			continue
		}
		if cached, ok := client.exifCache[it.URI]; ok {
			client.items[i].Taken = cached
			continue
		}
		ext := strings.ToLower(filepath.Ext(it.URI))
		if ext == ".jpg" || ext == ".jpeg" {
			todo = append(todo, i)
		}
	}
	if len(todo) == 0 {
		return
	}
	client.exifGen++
	gen := client.exifGen
	snapshot := slices.Clone(client.items)
	go func() {
		type exifResult struct {
			idx   int
			uri   string
			taken time.Time
		}
		workers := min(6, len(todo))
		jobs := make(chan int, len(todo))
		for _, idx := range todo {
			jobs <- idx
		}
		close(jobs)
		var mu sync.Mutex
		var results []exifResult
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					uri := snapshot[idx].URI
					meta := readEXIFFile(uri)
					if !meta.Taken.IsZero() {
						mu.Lock()
						results = append(results, exifResult{idx: idx, uri: uri, taken: meta.Taken})
						mu.Unlock()
					}
				}
			}()
		}
		wg.Wait()
		if len(results) == 0 {
			return
		}
		client.cx.Post(func() {
			if gen != client.exifGen {
				return
			}
			changed := false
			for _, res := range results {
				client.exifCache[res.uri] = res.taken
				if res.idx < len(client.items) && client.items[res.idx].URI == res.uri {
					client.items[res.idx].Taken = res.taken
					changed = true
				}
			}
			if changed && client.pref().Order == 3 {
				client.rebuild()
			}
		})
	}()
}

func (client *app) rebuild() {
	pref := client.pref()
	if item := client.selected(); item.ID != "" {
		pref.Last = item.ID
	}
	client.groups, client.pos = arrange(client.items, pref, client.seed)
	client.rowSig.Set(client.pos.Row)
	client.colSig.Set(client.pos.Column)
	client.refreshQueue()
}

func (client *app) setFilter(filter string) {
	if client.store == nil {
		client.show("sources")
		return
	}
	client.filterSig.Set(filter)
	client.refreshQueue()
	if mobile.IsAvailable(client.cx) {
		client.inspectorTabSig.Set(0)
		client.show("queue")
	} else if !client.gridMode.GetUntracked() {
		client.inspectorTabSig.Set(0)
		client.hideQueue.Set(false)
	}
}

func (client *app) refreshQueue() {
	filter := client.filterSig.GetUntracked()
	query := strings.ToLower(strings.TrimSpace(client.searchSig.GetUntracked()))
	client.filtered = nil
	if filter != "" || query != "" {
		client.filtered = make([]cursor, 0)
		history := make(map[string]cursor)
		for row, batch := range client.groups {
			for column, item := range batch {
				if query != "" && !strings.Contains(strings.ToLower(item.Name), query) {
					continue
				}
				position := cursor{Row: row, Column: column}
				if filter == "历史" {
					history[client.key(item)] = position
					continue
				}
				if filter != "收藏" || client.prefs.Favorites[client.key(item)] {
					client.filtered = append(client.filtered, position)
				}
			}
		}
		if filter == "历史" {
			for _, key := range client.prefs.History {
				if position, ok := history[key]; ok {
					client.filtered = append(client.filtered, position)
				}
			}
		}
	}
	client.gridLimit.Set(gridInitialLimit)
	client.bumpList()
}

func (client *app) queueCount() int {
	if client.filtered != nil {
		return len(client.filtered)
	}
	return len(client.groups)
}

func (client *app) queuePosition(index int) cursor {
	if index < 0 || index >= client.queueCount() {
		return cursor{Row: -1}
	}
	if client.filtered != nil {
		return client.filtered[index]
	}
	return cursor{Row: index}
}

func (client *app) queueGroup(index int) group {
	position := client.queuePosition(index)
	if position.Row < 0 {
		return nil
	}
	batch := client.groups[position.Row]
	if client.filtered != nil {
		return batch[position.Column : position.Column+1]
	}
	return batch
}

func (client *app) queueIndex() int {
	if client.filtered != nil {
		return slices.Index(client.filtered, client.pos)
	}
	return client.pos.Row
}

func (client *app) queueActive(index int) bool {
	_ = client.listRev.Get()
	position := client.queuePosition(index)
	return position.Row == client.rowSig.Get() && (client.filtered == nil || position.Column == client.colSig.Get())
}

func (client *app) saveResume() {
	item := client.playing
	if item.ID == "" || item.Kind != source.Video {
		return
	}
	cur := client.engine.shownUntracked()
	if cur == nil || cur.kind != source.Video || cur.key != client.engine.target || cur.key != client.playbackKey(item) {
		return
	}
	dur := cur.video.duration()
	pos := cur.video.position()
	key := client.key(item)
	if dur < 15*time.Second || pos < 3*time.Second || dur-pos < 3*time.Second {
		delete(client.prefs.Resume, key)
		return
	}
	progress := MediaProgress{
		Key:       key,
		SourceKey: client.store.Key(),
		ItemID:    item.ID,
		Name:      item.Name,
		URI:       item.URI,
		Kind:      string(item.Kind),
		Position:  pos.Seconds(),
		Duration:  dur.Seconds(),
		Updated:   time.Now(),
	}
	client.prefs.Progress[key] = progress
	client.saveHomeSnapshot(progress)
	if client.cache != nil {
		client.cache.async(func() { _ = client.cache.saveProgress(progress) })
	}
	if len(client.prefs.Resume) >= 200 {
		// Evict an arbitrary old key to stay bounded.
		for k := range client.prefs.Resume {
			delete(client.prefs.Resume, k)
			break
		}
	}
	client.prefs.Resume[key] = pos.Seconds()
	client.persist()
}

func (client *app) wakeHUD() {
	if client.hudHideCancel != nil {
		client.hudHideCancel()
		client.hudHideCancel = nil
	}
	client.hudVisible.Set(true)
	client.scheduleHideHUD()
}

func (client *app) setFeedMode(on bool) {
	if client.feedMode.GetUntracked() == on {
		return
	}
	client.feedMode.Set(on)
	client.prefs.FeedMode = on
	client.persist()
	client.wheelX, client.wheelY, client.wheelClaim = 0, 0, false
	client.hudHovering = false
	client.wakeHUD()
	if !on {
		client.engine.dropInactiveVideos()
	} else if current := client.engine.shownUntracked(); current != nil && current.key == client.engine.target {
		client.preloadNeighbors()
	}
}

func (client *app) setGridMode(on bool) {
	if mobile.IsAvailable(client.cx) {
		if on {
			client.mobileNav.PopToRoot()
			client.mobileTab.Set(1)
		} else {
			client.mobileNav.PopToRoot()
			client.mobileTab.Set(0)
		}
		return
	}
	if client.gridMode.GetUntracked() == on {
		return
	}
	client.gridMode.Set(on)
	client.prefs.GridMode = on
	client.persist()
	if on {
		client.saveResume()
		client.endHoldBoost()
		client.focus.Set(false)
		client.engine.paused.Set(true)
		client.engine.apply()
		client.wakeHUD()
	} else {
		client.play()
	}
}

func (client *app) openQueueItem(index int) {
	position := client.queuePosition(index)
	client.jumpTo(position.Row, position.Column)
}

func (client *app) scheduleHideHUD() {
	if client.hudHideCancel != nil {
		client.hudHideCancel()
		client.hudHideCancel = nil
	}
	if client.gridMode.GetUntracked() || !client.autoHide.GetUntracked() || client.hudHovering || client.panelSig.GetUntracked() != "" || client.boostSig.GetUntracked() > 0 {
		return
	}
	item := client.selected()
	if item.ID == "" || item.Kind != source.Video || client.engine.paused.GetUntracked() {
		return
	}
	client.hudHideCancel = after(client.cx, 2600*time.Millisecond, func() {
		if client.hudHovering || !client.autoHide.GetUntracked() || client.panelSig.GetUntracked() != "" || client.boostSig.GetUntracked() > 0 {
			return
		}
		cur := client.selected()
		if cur.ID != "" && cur.Kind == source.Video && !client.engine.paused.GetUntracked() {
			client.hudVisible.Set(false)
		}
	})
}

func (client *app) setHUDHover(over bool) {
	client.hudHovering = over
	if over {
		client.wakeHUD()
	} else {
		client.scheduleHideHUD()
	}
}

func (client *app) beginHoldBoost() {
	if client.panelSig.GetUntracked() != "" || client.selected().Kind != source.Video {
		return
	}
	if client.engine.paused.GetUntracked() {
		return
	}
	if client.holdCancel != nil {
		client.holdCancel()
	}
	client.boostConsumed = false
	client.holdCancel = after(client.cx, 300*time.Millisecond, func() {
		if client.selected().Kind != source.Video || client.engine.paused.GetUntracked() {
			return
		}
		prev := client.engine.rate.GetUntracked()
		boost := min(3.0, max(2.0, prev*2))
		client.boostPrevRate = prev
		client.boostConsumed = true
		client.boostSig.Set(boost)
		client.engine.rate.Set(boost)
		client.engine.apply()
	})
}

func (client *app) endHoldBoost() {
	if client.holdCancel != nil {
		client.holdCancel()
		client.holdCancel = nil
	}
	if client.boostSig.GetUntracked() > 0 {
		prev := client.boostPrevRate
		if prev < 0.25 {
			prev = 1
		}
		client.boostSig.Set(0)
		client.engine.rate.Set(prev)
		client.engine.apply()
	}
}

func (client *app) handleStagePress(event core.PressEvent, stageWidth core.Points) {
	if client.boostConsumed {
		client.boostConsumed = false
		return
	}
	client.wakeHUD()
	item := client.selected()
	if event.Clicks >= 2 {
		if item.Kind == source.Video && stageWidth > 120 {
			ratio := float64(event.Position.X) / float64(stageWidth)
			if ratio < 0.28 {
				client.seekBy(-5 * time.Second)
				return
			}
			if ratio > 0.72 {
				client.seekBy(5 * time.Second)
				return
			}
		}
		if client.feedMode.GetUntracked() {
			client.favorite()
		}
		return
	}
	client.command("space")
}

func (client *app) seekBy(delta time.Duration) {
	current := client.engine.shownUntracked()
	if current == nil || current.key != client.engine.target || current.kind != source.Video || current.video.duration() <= 0 {
		return
	}
	target := max(0, min(current.video.duration(), current.video.position()+delta))
	current.video.seek(target, true)
	label := fmt.Sprintf("+%d 秒", int(delta.Seconds()))
	if delta < 0 {
		label = fmt.Sprintf("%d 秒", int(delta.Seconds()))
	}
	client.flashHUD(lucide.Clock(), label, hudDefault)
}

func (client *app) setSleepTimer(minutes int, afterCurrent bool) {
	if client.sleepCancel != nil {
		client.sleepCancel()
		client.sleepCancel = nil
	}
	client.sleepAfterItem = afterCurrent
	if afterCurrent {
		client.sleepUntil = time.Time{}
		client.sleepText.Set("播完暂停")
		client.toast(ui.ToastInfo, "定时关闭", "当前视频播完后将自动暂停")
		return
	}
	if minutes <= 0 {
		client.sleepUntil = time.Time{}
		client.sleepText.Set("")
		return
	}
	client.sleepUntil = time.Now().Add(time.Duration(minutes) * time.Minute)
	client.toast(ui.ToastInfo, "定时关闭已开启", fmt.Sprintf("%d 分钟后自动暂停播放", minutes))
	var tick func()
	tick = func() {
		rem := time.Until(client.sleepUntil)
		if rem <= 0 {
			client.sleepCancel = nil
			client.sleepUntil = time.Time{}
			client.sleepText.Set("")
			client.engine.paused.Set(true)
			client.engine.apply()
			client.wakeHUD()
			client.toast(ui.ToastInfo, "定时关闭已到达", "已自动暂停播放")
			return
		}
		client.sleepText.Set(stamp(rem))
		client.sleepCancel = after(client.cx, time.Second, tick)
	}
	tick()
}

func (client *app) setAutoHide(on bool) {
	client.autoHide.Set(on)
	client.prefs.AutoHide = boolPtr(on)
	client.persist()
	client.wakeHUD()
}

func (client *app) setEnhance(level int) {
	level = max(0, min(2, level))
	client.engine.enhance.Set(level)
	client.prefs.Enhance = level
	client.persist()
	names := []string{"画质增强已关闭", "画质增强 · 标准", "画质增强 · 鲜明"}
	client.flashHUD(lucide.Sparkles(), names[level], hudAccent)
}

func (client *app) pickSubtitle() {
	cur := client.engine.shownUntracked()
	if cur == nil || cur.kind != source.Video {
		return
	}
	client.cx.PickFiles(core.PickFilesOptions{
		Title: "选择外挂字幕文件",
		Types: []string{".srt", ".vtt", ".ass", ".ssa"},
	}, func(files []core.File, err error) {
		if err != nil {
			client.toast(ui.ToastError, "载入字幕失败", err.Error())
			return
		}
		if len(files) == 0 {
			return
		}
		if err := cur.video.addSubtitle(files[0].Path); err != nil {
			client.toast(ui.ToastError, "字幕格式不支持", err.Error())
			return
		}
		client.toast(ui.ToastSuccess, "已载入外挂字幕", files[0].Name)
	})
}

func (client *app) play() {
	client.saveResume()
	client.endHoldBoost()
	client.rowSig.Set(client.pos.Row)
	client.colSig.Set(client.pos.Column)
	item := client.selected()
	if item.ID == "" {
		client.engine.clear()
		return
	}
	if item.Lazy && item.Group != "" {
		client.ensureGroupExpanded(client.pos.Row)
	}
	client.engine.switchTo(client.playbackKey(item), item)
	client.wakeHUD()
	// Smoothly scroll the virtualized queue list so the active item stays comfortably in view.
	if index := client.queueIndex(); index >= 0 {
		client.queueRef.ScrollToIndexAt(index, 0.35, 0, true)
	}
}

// ensureGroupExpanded lazily expands a MoeJS article/post group via source.GroupExpander
// and swaps the group slice in-place without interrupting browsing.
func (client *app) ensureGroupExpanded(row int) {
	if row < 0 || row >= len(client.groups) || len(client.groups[row]) == 0 {
		return
	}
	first := client.groups[row][0]
	if !first.Lazy || first.Group == "" {
		return
	}
	expander, ok := client.store.(source.GroupExpander)
	if !ok {
		return
	}
	gen := client.generation
	gid := first.Group
	if client.expandingGroups[gid] {
		return
	}
	client.expandingGroups[gid] = true
	mediaCtx := client.mediaCtx
	go func() {
		ctx, cancel := context.WithTimeout(mediaCtx, 20*time.Second)
		defer cancel()
		items, err := expander.ExpandGroup(ctx, gid)
		client.cx.Post(func() {
			if gen != client.generation {
				return
			}
			delete(client.expandingGroups, gid)
			if err != nil {
				if row == client.pos.Row {
					client.toast(ui.ToastError, "解析媒体组失败", err.Error())
				}
				return
			}
			if len(items) == 0 {
				return
			}
			// Locate the matching group row cleanly (even if list changed).
			targetRow := -1
			if row >= 0 && row < len(client.groups) && len(client.groups[row]) > 0 && client.groups[row][0].Group == gid {
				targetRow = row
			} else {
				for i := range client.groups {
					if len(client.groups[i]) > 0 && client.groups[i][0].Group == gid {
						targetRow = i
						break
					}
				}
			}
			if targetRow < 0 {
				return
			}
			client.groups[targetRow] = group(items)
			// Keep flat items slice synchronized for search/filter rebuilds.
			updated := make([]source.Item, 0, len(client.items)+len(items))
			replaced := false
			for _, it := range client.items {
				if it.Group == gid {
					if !replaced {
						updated = append(updated, items...)
						replaced = true
					}
					continue
				}
				updated = append(updated, it)
			}
			client.items = updated
			client.refreshQueue()
			if client.pos.Row == targetRow {
				if client.pos.Column >= len(items) {
					client.pos.Column = 0
				}
				client.colSig.Set(client.pos.Column)
				cur := client.selected()
				if cur.ID != "" && !client.gridMode.GetUntracked() {
					client.engine.switchTo(client.playbackKey(cur), cur)
				}
			}
		})
	}()
}

func (client *app) presented() {
	item := client.selected()
	if item.ID == "" {
		return
	}
	client.playing = item
	if !client.feedMode.GetUntracked() {
		client.engine.dropInactiveVideos()
	}
	if client.store != nil && strings.HasPrefix(client.store.Key(), "local:") {
		client.updateBookCover(client.store.Key(), localCover(item))
	}
	key := client.key(item)
	pref := client.pref()
	pref.Last = item.ID
	client.prefs.Folders[client.directoryKey()] = pref
	client.prefs.History = recent(client.prefs.History, key, 120)
	if client.filterSig.GetUntracked() == "历史" {
		client.refreshQueue()
	}

	// Restore saved resume position for longer videos (>15s).
	if item.Kind == source.Video {
		if sec, ok := client.prefs.Resume[key]; ok && sec >= 3 {
			if cur := client.engine.shownUntracked(); cur != nil && cur.key == client.engine.target {
				dur := cur.video.duration()
				target := time.Duration(sec * float64(time.Second))
				if dur >= 15*time.Second && target < dur-3*time.Second {
					cur.video.seek(target, false)
					client.flashHUD(lucide.Clock(), "已从 "+stamp(target)+" 续播", hudAccent)
				}
			}
		}
	}

	client.recordProgress(item)
	serial := client.engine.serial
	after(client.cx, 80*time.Millisecond, func() {
		if serial == client.engine.serial {
			client.preloadNeighbors()
		}
	})
}

func (client *app) preloadNeighbors() {
	feed := client.feedMode.GetUntracked()
	if client.gridMode.GetUntracked() || (!feed && client.selected().Kind != source.Image) {
		return
	}
	neighbor := func(direction int) (string, source.Item) {
		pos := client.pos.neighbor(client.groups, direction)
		item := pos.item(client.groups)
		if pos == client.pos || item.ID == "" || (!feed && (item.Kind != source.Image || item.Lazy)) {
			return "", source.Item{}
		}
		if item.Lazy && item.Group != "" {
			client.ensureGroupExpanded(pos.Row)
		}
		return client.playbackKey(item), item
	}
	previousKey, previous := neighbor(-1)
	nextKey, next := neighbor(1)
	client.engine.preloadContext(previousKey, previous, nextKey, next)
}

func (client *app) advancePlayback() {
	if _, isSeries := client.store.(*episodeSource); isSeries && !client.seriesAutoNext.GetUntracked() {
		client.engine.paused.Set(true)
		client.engine.apply()
		client.flashHUD(lucide.Pause(), "已关闭自动连播", hudMuted)
		return
	}
	next := client.pos.neighbor(client.groups, 1)
	if next == client.pos {
		client.engine.paused.Set(true)
		client.wakeHUD()
		return
	}
	client.moveTo(next)
}

func (client *app) move(row, column int) {
	client.moveTo(client.pos.step(client.groups, row, column))
}

func (client *app) moveTo(next cursor) {
	if next == client.pos {
		return
	}
	client.pos = next
	client.cx.PlayHaptic(core.HapticSelection)
	client.play()
}

func (client *app) gridMove(delta int) {
	if client.queueCount() == 0 {
		return
	}
	next := client.queuePosition(max(0, min(client.queueCount()-1, client.queueIndex()+delta)))
	if next == client.pos {
		return
	}
	client.pos = next
	client.rowSig.Set(next.Row)
	client.colSig.Set(next.Column)
	client.cx.PlayHaptic(core.HapticSelection)
}

func (client *app) jumpTo(row, column int) {
	if row < 0 || row >= len(client.groups) {
		return
	}
	col := max(0, min(len(client.groups[row])-1, column))
	client.gridMode.Set(false)
	client.pos = cursor{Row: row, Column: col}
	client.show("")
	if mobile.IsAvailable(client.cx) {
		client.mobileNav.PopToRoot()
		client.mobileTab.Set(0)
	}
	client.cx.PlayHaptic(core.HapticSelection)
	client.play()
}

func (client *app) toggleFavoriteFor(item source.Item) {
	if item.ID == "" {
		return
	}
	key := client.key(item)
	liked := !client.prefs.Favorites[key]
	if liked {
		client.prefs.Favorites[key] = true
	} else {
		delete(client.prefs.Favorites, key)
	}
	client.persist()
	client.bumpFav()
	client.cx.PlayHaptic(core.HapticLight)
	if liked {
		client.flashHUD(lucide.Heart(), "已收藏", hudRose)
	} else {
		client.flashHUD(lucide.Heart(), "取消收藏", hudMuted)
	}
	if client.filterSig.GetUntracked() == "收藏" {
		client.refreshQueue()
	}
}

func (client *app) favorite() {
	client.toggleFavoriteFor(client.selected())
}

func (client *app) toggleLibrary() {
	next := !client.hideLibrary.GetUntracked()
	client.hideLibrary.Set(next)
	client.prefs.HideLibrary = next
	client.persist()
}

func (client *app) toggleSidebarExpanded() {
	next := !client.sidebarExpanded.GetUntracked()
	client.sidebarExpanded.Set(next)
	client.prefs.SidebarExpanded = next
	client.persist()
}

func (client *app) toggleQueue() {
	if client.narrow() || client.gridMode.GetUntracked() {
		if mobile.IsAvailable(client.cx) {
			client.show("queue")
			return
		}
		if client.panelSig.GetUntracked() == "queue" {
			client.show("")
		} else {
			client.show("queue")
		}
		return
	}
	next := !client.hideQueue.GetUntracked()
	client.hideQueue.Set(next)
	client.prefs.HideQueue = next
	client.persist()
}

func (client *app) toggleFit() {
	next := !client.engine.fitCover.GetUntracked()
	client.engine.fitCover.Set(next)
	client.prefs.FitCover = next
	client.persist()
	if next {
		client.flashHUD(lucide.Crop(), "充满画布", hudAccent)
	} else {
		client.flashHUD(lucide.Scan(), "完整画面", hudDefault)
	}
}

func (client *app) setRate(speed float64) {
	client.engine.rate.Set(speed)
	client.engine.apply()
	client.prefs.Rate = speed
	client.persist()
	client.flashHUD(lucide.Play(), fmt.Sprintf("%.2g×", speed), hudAccent)
}

func (client *app) setVolume(vol float64) {
	vol = max(0, min(1, vol))
	client.engine.volume.Set(vol)
	if vol == 0 {
		client.engine.muted.Set(true)
	} else if client.engine.muted.GetUntracked() {
		client.engine.muted.Set(false)
	}
	client.engine.apply()
	client.prefs.Volume = max(0.05, vol)
	client.persist()
}

func (client *app) stepFrame(delta int) {
	current := client.engine.shownUntracked()
	if current == nil || current.kind != source.Video {
		return
	}
	client.engine.paused.Set(true)
	client.engine.apply()
	current.video.step(delta)
}

func (client *app) command(key string) {
	if key == "escape" {
		if client.panelSig.GetUntracked() != "" {
			client.show("")
		} else if client.focus.GetUntracked() {
			client.focus.Set(false)
		} else if episodes, ok := client.store.(*episodeSource); ok {
			client.showShelf(episodes.shelf)
		} else if client.shelf != nil {
			client.goHome()
		} else if client.expandedBook != "" {
			client.collapseBook()
		}
		return
	}
	if client.panelSig.GetUntracked() != "" {
		return
	}
	if client.treeActive {
		switch key {
		case "up":
			client.moveTreeCursor(-1)
			return
		case "down":
			client.moveTreeCursor(1)
			return
		case "left":
			client.treeMoveHorizontal(false)
			return
		case "right":
			client.treeMoveHorizontal(true)
			return
		case "enter":
			client.openTreeSelection()
			return
		case "escape":
			client.treeActive = false
			return
		}
	}
	eng := client.engine
	if client.gridMode.GetUntracked() {
		switch key {
		case "up", "left", "pageup":
			client.gridMove(-1)
			return
		case "down", "right", "pagedown":
			client.gridMove(1)
			return
		case "space", "enter":
			client.openQueueItem(max(0, client.queueIndex()))
			return
		case "home":
			client.gridMove(-client.queueCount())
			return
		case "end":
			client.gridMove(client.queueCount())
			return
		}
	}
	switch key {
	case "down", "pagedown":
		client.move(1, 0)
		return
	case "up", "pageup":
		client.move(-1, 0)
		return
	case "left", "right":
		direction := 1
		if key == "left" {
			direction = -1
		}
		if !client.feedMode.GetUntracked() && client.selected().Kind == source.Video {
			client.seekBy(time.Duration(direction) * 5 * time.Second)
		} else {
			client.move(0, direction)
		}
		return
	case "space":
		if client.selected().Kind == source.Image {
			client.focus.Set(!client.focus.GetUntracked())
			return
		}
		if current := eng.shownUntracked(); current != nil && current.key == eng.target && current.video.ended() {
			eng.paused.Set(false)
			current.video.seek(0, false)
			eng.apply()
			client.flashHUD(lucide.Play(), "重播", hudDefault)
			return
		}
		paused := !eng.paused.GetUntracked()
		eng.paused.Set(paused)
		eng.apply()
		if paused {
			client.flashHUD(lucide.Pause(), "已暂停", hudDefault)
		} else {
			client.flashHUD(lucide.Play(), "播放", hudAccent)
		}
		return
	case "m":
		muted := !eng.muted.GetUntracked()
		eng.muted.Set(muted)
		eng.apply()
		if muted {
			client.flashHUD(lucide.VolumeX(), "已静音", hudMuted)
		} else {
			client.flashHUD(lucide.Volume2(), "恢复声音", hudDefault)
		}
		return
	case "r":
		loop := !eng.loop.GetUntracked()
		eng.loop.Set(loop)
		eng.apply()
		client.prefs.Loop = boolPtr(loop)
		client.persist()
		if loop {
			client.flashHUD(lucide.Repeat1(), "单条循环", hudAccent)
		} else {
			client.flashHUD(lucide.Repeat(), "自动连播", hudDefault)
		}
		return
	case "c":
		client.toggleFit()
		return
	case "g", "mod+g":
		client.setGridMode(!client.gridMode.GetUntracked())
		return
	case "f":
		if client.gridMode.GetUntracked() {
			return
		}
		client.focus.Set(!client.focus.GetUntracked())
		return
	case "l":
		client.favorite()
		return
	case "b", "[":
		client.toggleLibrary()
		return
	case "q", "]":
		client.toggleQueue()
		return
	case "o", "mod+o":
		client.pickDirectory()
		return
	case "s", "mod+,":
		client.show("sort")
		return
	case "h":
		client.show("help")
		return
	case "mod+k", "/":
		client.focusSourceSearch()
		return
	case ",":
		client.stepFrame(-1)
		return
	case ".":
		client.stepFrame(1)
		return
	case "j":
		client.seekBy(-5 * time.Second)
		return
	case "k":
		client.seekBy(5 * time.Second)
		return
	case "v":
		rates := []float64{0.5, 0.75, 1.0, 1.25, 1.5, 2.0}
		cur := eng.rate.GetUntracked()
		next := rates[0]
		for i, r := range rates {
			if math.Abs(cur-r) < 0.05 {
				next = rates[(i+1)%len(rates)]
				break
			}
		}
		client.setRate(next)
		return
	case "enter":
		client.play()
		return
	}
}

func (client *app) bind() {
	repeatKeys := []string{"up", "down", "left", "right", "j", "k", ",", "."}
	keys := strings.Fields("up down left right home end pageup pagedown space escape m r c g mod+g f l b [ q ] o mod+o s mod+, h j k v , . enter mod+k /")
	for _, key := range keys {
		k := key
		client.cx.OnKeyWith(k, core.KeyOptions{
			When:   core.KeyNotEditing,
			Repeat: slices.Contains(repeatKeys, k),
		}, func() {
			client.command(k)
		})
	}
}

func (client *app) swipe(dx, dy float64) {
	if client.panelSig.GetUntracked() != "" || math.Max(math.Abs(dx), math.Abs(dy)) < 26 {
		return
	}
	if math.Abs(dx) > math.Abs(dy) {
		if client.feedMode.GetUntracked() || client.selected().Kind == source.Image {
			client.move(0, int(math.Copysign(1, -dx)))
		}
	} else if client.feedMode.GetUntracked() {
		client.move(int(math.Copysign(1, -dy)), 0)
	}
}

func (client *app) wheel(event core.WheelEvent) {
	now := time.Now()
	if event.Phase == core.GestureBegan || now.Sub(client.wheelAt) > 180*time.Millisecond || !event.Touchpad {
		client.wheelX, client.wheelY = 0, 0
		client.wheelClaim = false
	}
	client.wheelAt = now
	if client.wheelClaim {
		return
	}
	client.wheelX += float64(event.Delta.X)
	client.wheelY += float64(event.Delta.Y)
	if math.Max(math.Abs(client.wheelX), math.Abs(client.wheelY)) >= 26 {
		client.swipe(client.wheelX, client.wheelY)
		client.wheelClaim = true
	}
}

func (client *app) pickDirectory() {
	client.show("")
	client.cx.PickDirectories(core.PickDirectoriesOptions{Title: "选择媒体文件夹"}, func(dirs []core.Directory, err error) {
		if err != nil {
			client.toast(ui.ToastError, "无法打开文件夹", err.Error())
			return
		}
		if len(dirs) == 0 {
			return
		}
		dir := dirs[0]
		if dir.Path != "" {
			client.openPath(dir.Path)
			return
		}
		client.add(&source.Directory{ID: "tree:" + dir.Name + dir.Token, Name: dir.Name, FS: dir, Location: dir.MediaURI})
	})
}

func (client *app) album() {
	client.show("")
	client.cx.PickImages(core.PickOptions{Multiple: true, MaxDimension: 2400}, client.addAlbumFiles)
}

func (client *app) addAlbumFiles(files []core.PickedFile) {
	if len(files) == 0 {
		return
	}
	var existing []source.Item
	for _, s := range client.sources {
		if col, ok := s.(*source.Collection); ok && col.ID == "photos" {
			existing = append(existing, col.Entries["."]...)
			break
		}
	}
	base := len(existing)
	var added []source.Item
	for index, file := range files {
		f := file
		name := strings.TrimSpace(f.Name)
		if name == "" {
			name = fmt.Sprintf("照片 %d.jpg", base+index+1)
		}
		added = append(added, source.Item{
			ID:       fmt.Sprintf("%d/%s", base+index, name),
			Name:     name,
			Kind:     source.Image,
			Size:     int64(len(f.Data)),
			Modified: f.Modified,
			Read:     func(context.Context) ([]byte, error) { return f.Data, nil },
		})
	}
	if len(added) == 0 {
		return
	}
	items := append(existing, added...)
	client.add(&source.Collection{ID: "photos", Name: "系统相册", Entries: map[string][]source.Item{".": items}})
	if base > 0 {
		client.toast(ui.ToastSuccess, fmt.Sprintf("已追加 %d 张照片", len(added)), fmt.Sprintf("系统相册共 %d 项", len(items)))
	} else {
		client.toast(ui.ToastSuccess, fmt.Sprintf("已添加 %d 张相册照片", len(added)), "")
	}
}

func (client *app) pickFiles(catalog bool) {
	types := []string{"image/*", "video/*"}
	if catalog {
		types = []string{".json"}
	}
	client.show("")
	client.cx.PickFiles(core.PickFilesOptions{Multiple: !catalog, Types: types}, func(files []core.File, err error) {
		if err != nil {
			client.toast(ui.ToastError, "选择文件失败", err.Error())
			return
		}
		if len(files) == 0 {
			return
		}
		var items []source.Item
		for _, file := range files {
			f := file
			if f.Temporary {
				client.temporary = append(client.temporary, f.Path)
			}
			if catalog {
				client.importCatalog(f.Path)
				return
			}
			kind := source.Type(f.Name)
			if kind == "" {
				continue
			}
			items = append(items, source.Item{
				ID:       f.Path,
				Name:     f.Name,
				URI:      f.Path,
				Kind:     kind,
				Size:     f.Size,
				Modified: f.Modified,
				Read: func(context.Context) ([]byte, error) {
					reader, err := os.Open(f.Path)
					if err != nil {
						return nil, err
					}
					defer reader.Close()
					return source.ReadLimit(reader, 80<<20)
				},
			})
		}
		if len(items) > 0 {
			client.add(&source.Collection{ID: "picked", Name: "选中的文件", Entries: map[string][]source.Item{".": items}})
		}
	})
}

func (client *app) importCatalog(name string) {
	client.connect(func(context.Context) (source.Source, error) {
		input, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer input.Close()
		return source.Import(input, name)
	})
}

func (client *app) bumpPlugins() {
	clear(client.feeds)
	client.pluginRev.Update(func(v int) int { return v + 1 })
}

func (client *app) installPluginLocation(raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		client.toast(ui.ToastWarning, "请输入插件路径或 HTTPS 地址", "")
		return
	}
	client.toast(ui.ToastInfo, "正在安装 MoeJS 插件…", "")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		installed, err := client.plugins.InstallLocation(ctx, raw, false)
		client.cx.Post(func() {
			if err != nil {
				client.toast(ui.ToastError, "安装插件失败", err.Error())
				return
			}
			client.pluginInstallInput = ""
			client.bumpPlugins()
			names := make([]string, 0, len(installed))
			for _, p := range installed {
				names = append(names, p.Name)
			}
			client.toast(ui.ToastSuccess, fmt.Sprintf("已安装 %d 个插件", len(installed)), strings.Join(names, "、"))
			if client.panelSig.GetUntracked() == "" {
				client.show("plugins")
			}
		})
	}()
}

func (client *app) pickPluginFile() {
	client.cx.PickFiles(core.PickFilesOptions{
		Title: "选择媒体插件 (.afplugin / .idjplugin / .bar / .mjs / .json)",
		Types: []string{".afplugin", ".idjplugin", ".bar", ".mjs", ".js", ".ts", ".json"},
	}, func(files []core.File, err error) {
		if err != nil {
			client.toast(ui.ToastError, "选择插件失败", err.Error())
			return
		}
		if len(files) == 0 {
			return
		}
		client.installPluginLocation(files[0].Path)
	})
}

func (client *app) bumpHome() {
	client.homeRev.Update(func(v int) int { return v + 1 })
}

func (client *app) paramsForPlugin(id string) map[string]string {
	m, _ := client.plugins.Get(id)
	out := map[string]string{}
	for _, in := range m.Inputs {
		if in.Default != "" {
			out[in.Name] = in.Default
		}
	}
	for k, v := range client.prefs.PluginParams[id] {
		out[k] = v
	}
	for k, v := range client.pluginParamDrafts[id] {
		out[k] = v
	}
	return out
}

func (client *app) setPluginParamDraft(id, key, val string) {
	if client.pluginParamDrafts[id] == nil {
		client.pluginParamDrafts[id] = map[string]string{}
	}
	client.pluginParamDrafts[id][key] = val
}

func (client *app) openPlugin(id, input string) {
	params := client.paramsForPlugin(id)
	if strings.TrimSpace(input) != "" {
		params["input"] = strings.TrimSpace(input)
		if m, ok := client.plugins.Get(id); ok && len(m.Inputs) > 0 {
			params[m.Inputs[0].Name] = strings.TrimSpace(input)
		}
	}
	client.openPluginWithParams(id, params)
}

func (client *app) openPluginWithParams(id string, params map[string]string) {
	client.openFeed(id, params, false)
}

func (client *app) openFeed(id string, params map[string]string, refresh bool) {
	copied := make(map[string]string, len(params))
	for k, v := range params {
		copied[k] = strings.TrimSpace(v)
	}
	client.prefs.PluginParams[id] = copied
	client.persist()
	key := feedKey(id, copied)
	if store := client.warmFeed(key); !refresh && store != nil {
		client.add(store)
		return
	}
	client.connectSource(key, func(ctx context.Context) (source.Source, error) {
		return client.loadFeed(ctx, id, copied)
	})
}

func (client *app) pinHomePlugin(id string, params map[string]string) {
	m, ok := client.plugins.Get(id)
	if !ok {
		return
	}
	titleText := m.Name
	sub := m.Description
	if id == plugin.BuiltinCumPluginID {
		titleText = plugin.DefaultCumCreatorTitle(params["creator_url"])
		sub = params["creator_url"]
		if sub == "" {
			sub = plugin.DefaultCumCreatorURL
		}
	} else if len(m.Inputs) > 0 && params[m.Inputs[0].Name] != "" {
		sub = params[m.Inputs[0].Name]
	}
	pinID := fmt.Sprintf("pin-%s-%d", id, time.Now().UnixNano()%100000)
	// Avoid duplicating identical pin target+sub.
	for i := range client.prefs.HomePins {
		if client.prefs.HomePins[i].Kind == "plugin" && client.prefs.HomePins[i].Target == id && client.prefs.HomePins[i].Sub == sub {
			client.prefs.HomePins[i].Title = titleText
			client.prefs.HomePins[i].Params = params
			client.persist()
			client.bumpHome()
			client.toast(ui.ToastSuccess, "已更新首页订阅", titleText)
			return
		}
	}
	client.prefs.HomePins = append([]HomePin{{
		ID:     pinID,
		Kind:   "plugin",
		Title:  titleText,
		Sub:    sub,
		Target: id,
		Params: params,
	}}, client.prefs.HomePins...)
	client.persist()
	client.bumpHome()
	client.toast(ui.ToastSuccess, "已添加到首页", titleText)
}

func (client *app) removeHomePin(pinID string) {
	client.prefs.HomePins = slices.DeleteFunc(client.prefs.HomePins, func(p HomePin) bool { return p.ID == pinID })
	client.persist()
	client.bumpHome()
}

func (client *app) openHomePin(pin HomePin) {
	switch pin.Kind {
	case "local":
		client.openPath(pin.Target)
	default:
		client.openPluginWithParams(pin.Target, pin.Params)
	}
}

func (client *app) goHome() {
	client.saveResume()
	client.cancelMedia()
	client.scanID++
	client.generation++
	client.exifGen++
	if client.scanCancel != nil {
		client.scanCancel()
	}
	client.playing = source.Item{}
	client.shelf = nil
	client.expandedBook = ""
	client.preview = bookPreview{}
	client.filterSig.Set("")
	client.searchSig.Set("")
	client.endHoldBoost()
	client.focus.Set(false)
	client.gridMode.Set(false)
	client.engine.clear()
	client.wakeHUD()
	client.store = nil
	client.dir = "."
	client.folders = nil
	client.items = nil
	client.groups = nil
	client.filtered = nil
	client.pos = cursor{}
	client.bumpList()
	client.bumpSource()
	client.bumpHome()
}

func (client *app) removePlugin(id string) {
	if err := client.plugins.Remove(id); err != nil {
		client.toast(ui.ToastError, "卸载插件失败", err.Error())
		return
	}
	delete(client.pluginCreatorInputs, id)
	client.bumpPlugins()
	client.toast(ui.ToastInfo, "已卸载插件", id)
}

func (client *app) connect(open func(context.Context) (source.Source, error)) {
	client.connectSource("", open)
}

func (client *app) connectSMB(values [5]string) {
	connect := func() {
		client.connect(func(ctx context.Context) (source.Source, error) {
			return source.Connect(ctx, source.SMBOptions{
				Address:  values[0],
				Share:    values[1],
				User:     values[2],
				Password: values[3],
				Domain:   values[4],
			})
		})
	}
	client.cx.RequestPermission(core.PermissionLocalNetwork, func(status core.PermissionStatus) {
		if status == core.PermissionDenied {
			client.toast(ui.ToastError, "未授予本地网络权限", "请在系统设置中允许 AcayFlower 访问局域网")
			return
		}
		connect()
	})
}

func (client *app) connectSource(feed string, open func(context.Context) (source.Source, error)) {
	ctx, id := client.begin()
	client.show("")
	client.engine.loading.Set(true)
	client.toast(ui.ToastInfo, "正在连接媒体源…", "")
	go func() {
		store, err := open(ctx)
		client.cx.Post(func() {
			if client.scanID != id {
				if err == nil && store != nil {
					go store.Close()
				}
				return
			}
			client.engine.loading.Set(false)
			if err == nil && store == nil {
				client.toast(ui.ToastWarning, "媒体源未返回内容", "")
				return
			}
			if err != nil {
				client.toast(ui.ToastError, "连接失败", err.Error())
				return
			}
			client.scanSource(store, ".", scanOptions{register: true, connected: true, feed: feed})
		})
	}()
}

func (client *app) navigationTitle() string {
	if client.shelf != nil {
		return client.shelf.root.Name
	}
	if _, ok := client.store.(*episodeSource); ok {
		return "返回剧库 · " + client.store.Title()
	}
	return client.folderName()
}

func (client *app) folderName() string {
	if client.store == nil {
		return "打开媒体源"
	}
	if client.dir == "." {
		return client.store.Title()
	}
	if catalog, ok := client.store.(*source.Collection); ok {
		for _, folder := range catalog.Entries["."] {
			if folder.Kind == source.Folder && folder.ID == client.dir {
				return folder.Name
			}
		}
	}
	return path.Base(client.dir)
}

func (client *app) narrow() bool { return client.compact.Get() || client.focus.Get() }
func (client *app) libraryVisible() bool {
	return !client.narrow() && !client.hideLibrary.Get()
}
func (client *app) queueVisible() bool {
	_ = client.listRev.Get()
	_ = client.inspectorTabSig.Get()
	return client.shelf == nil && (client.store != nil || client.inspectorTabSig.Get() == 2) && !client.narrow() && !client.gridMode.Get() && !client.hideQueue.Get()
}
