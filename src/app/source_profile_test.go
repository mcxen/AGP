package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcxen/AGP/src/plugin"
	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type profileTestSource struct {
}

func (profileTestSource) Key() string                                         { return "plugin:test" }
func (profileTestSource) Title() string                                       { return "Plugin Test" }
func (profileTestSource) List(context.Context, string) ([]source.Item, error) { return nil, nil }
func (profileTestSource) Close() error                                        { return nil }
func (profileTestSource) Manifest() plugin.AFPManifest {
	return plugin.AFPManifest{ID: "plugin-test", Name: "Plugin Test", Inputs: []plugin.InputSpec{{Name: "query", Label: "测试关键词"}}}
}
func (profileTestSource) SourceCapabilities() source.Capabilities {
	return source.Capabilities{FeedHome: true, Categories: true, RemoteSearch: true, PluginParams: true}
}

func (profileTestSource) Categories() []source.Category {
	return []source.Category{{ID: "hot", Name: "热门"}}
}
func (profileTestSource) LoadCategory(context.Context, string, int) (source.Page, error) {
	return source.Page{}, nil
}
func (profileTestSource) Search(context.Context, string, int) (source.Page, error) {
	return source.Page{}, nil
}

func TestActiveSourceProfileCapabilityMatrix(t *testing.T) {
	cases := []struct {
		name  string
		store source.Source
		shelf *seriesShelf
		kind  SourceKind
		check func(source.Capabilities) bool
	}{
		{name: "home", kind: SourceHome, check: func(c source.Capabilities) bool { return c.FeedHome && c.SeriesRoots }},
		{name: "local", store: &source.Directory{ID: "local:/tmp/library", Name: "library"}, kind: SourceLocal, check: func(c source.Capabilities) bool { return c.FileTree && c.LocalSort && c.RecursiveScan }},
		{name: "smb", store: &source.Directory{ID: "smb:user@host/share", Name: "share"}, kind: SourceSMB, check: func(c source.Capabilities) bool { return c.FileTree && c.SMBConnection }},
		{name: "series", shelf: &seriesShelf{root: &source.Directory{ID: "local:/tmp/shows", Name: "shows"}}, kind: SourceSeries, check: func(c source.Capabilities) bool { return c.SeriesShelf && c.SeriesAutoNext }},
		{name: "drama", store: &source.Collection{ID: "drama:fixture", Name: "catalog"}, kind: SourceDrama, check: func(c source.Capabilities) bool { return c.SeriesShelf && c.PlayFeed }},
		{name: "photos", store: &source.Collection{ID: "photos", Name: "album"}, kind: SourcePhotos, check: func(c source.Capabilities) bool { return c.AppendItems && c.ImageGrouping }},
		{name: "picked", store: &source.Collection{ID: "picked", Name: "files"}, kind: SourcePicked, check: func(c source.Capabilities) bool { return c.AppendItems && c.ClearItems }},
		{name: "plugin", store: profileTestSource{}, kind: SourcePlugin, check: func(c source.Capabilities) bool { return c.Categories && c.RemoteSearch && c.PluginParams }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client := &app{store: testCase.store, shelf: testCase.shelf, sourceStates: map[string]sourceViewState{}}
			profile := client.activeSourceProfile()
			if profile.Kind != testCase.kind {
				t.Fatalf("kind=%s want=%s", profile.Kind, testCase.kind)
			}
			if !testCase.check(profile.Capabilities) {
				t.Fatalf("capability mismatch: %+v", profile.Capabilities)
			}
		})
	}
}

func TestCapabilityDrivenSidebarAndFixedMobileTabs(t *testing.T) {
	client, window := navigationApp(t, false)
	root := t.TempDir()
	if err := os.Mkdir(root+"/child", 0o700); err != nil {
		t.Fatal(err)
	}
	window.Post(func() {
		client.store = &source.Directory{ID: "local:" + root, Name: "Local", FS: os.DirFS(root)}
		client.folders = []source.Item{{ID: "child", Name: "child", Kind: source.Folder}}
		client.dir = "."
		client.sidebarExpanded.Set(true)
		client.bumpSource()
	})
	window.Settle()
	if window.FindMounted("id:sidebar-source-context") == nil || window.FindMounted("id:source-directory-tree") == nil {
		t.Fatal("local source should expose the inline directory tree")
	}
	if window.Exists("id:source-search") {
		t.Fatal("local source must not expose remote plugin search")
	}

	pluginClient := &app{store: profileTestSource{}, sourceStates: map[string]sourceViewState{}}
	pluginProfile := pluginClient.activeSourceProfile()
	if !pluginProfile.Capabilities.Categories || !pluginProfile.Capabilities.RemoteSearch || pluginProfile.PluginID != "plugin-test" {
		t.Fatalf("plugin capabilities not propagated: %+v", pluginProfile.Capabilities)
	}

	mobileClient, mobileWindow := navigationApp(t, true)
	mobileWindow.Settle()
	tabBar := mobileWindow.FindMounted("tab-bar")
	if tabBar == nil {
		t.Fatal("missing native mobile tab bar")
	}
	titles := fmt.Sprint(tabBar.NativeProps)
	for _, label := range []string{"播放", "探索", "媒体源", "设置"} {
		if !strings.Contains(titles, "title:"+label) {
			t.Fatalf("missing fixed mobile tab %q", label)
		}
	}
	topBar := mobileWindow.FindMounted("id:mobile-top-bar")
	if topBar == nil {
		t.Fatal("mobile top bar should stay mounted")
	}
	topBarID := topBar.ID
	mobileWindow.Post(func() { mobileClient.hudVisible.Set(false) })
	mobileWindow.Settle()
	hiddenTopBar := mobileWindow.FindMounted("id:mobile-top-bar")
	if hiddenTopBar == nil || hiddenTopBar.ID != topBarID || !hiddenTopBar.Style.Hidden {
		t.Fatalf("mobile top bar remounted or remained visible while HUD hidden: %+v", hiddenTopBar)
	}
	_ = mobileClient
}

func TestResponsiveNSGoLayoutAndZeroIrrelevantControls(t *testing.T) {
	checkDesktop := func(width, height core.Points) {
		var client *app
		window := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			client = newApp(cx, filepath.Join(t.TempDir(), "library.json"))
			return client.layout()
		}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), nsgotest.Size(width, height))
		window.Post(func() {
			client.store = &source.Directory{ID: "local:/tmp/library", Name: "Local", FS: os.DirFS(t.TempDir())}
			client.sidebarExpanded.Set(true)
			client.show("sort")
			client.settingsTab.Set(settingsLibrary)
			client.bumpSource()
		})
		window.Settle()
		contextNode := window.FindMounted("id:sidebar-source-context")
		treeNode := window.FindMounted("id:source-directory-tree")
		settingsNode := window.FindMounted("id:settings")
		if contextNode == nil || treeNode == nil || settingsNode == nil {
			t.Fatalf("missing responsive nodes at %.0fx%.0f", width, height)
		}
		if treeNode.Bounds().Origin.X < contextNode.Bounds().Origin.X || treeNode.Bounds().Origin.X+treeNode.Bounds().Size.Width > contextNode.Bounds().Origin.X+contextNode.Bounds().Size.Width {
			t.Fatalf("directory tree clips outside sidebar at %.0fx%.0f: tree=%+v context=%+v", width, height, treeNode.Bounds(), contextNode.Bounds())
		}
		if settingsNode.Bounds().Origin.X < 0 || settingsNode.Bounds().Origin.X+settingsNode.Bounds().Size.Width > width {
			t.Fatalf("settings clip at %.0fx%.0f: %+v", width, height, settingsNode.Bounds())
		}
		if window.Exists("text:插件参数 · Plugin Test") || window.Exists("text:插件参数") {
			t.Fatalf("local source rendered plugin-only settings at %.0fx%.0f", width, height)
		}
	}
	checkDesktop(1320, 840)
	checkDesktop(900, 760)

	var pluginClient *app
	pluginWindow := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		pluginClient = newApp(cx, filepath.Join(t.TempDir(), "library.json"))
		return pluginClient.layout()
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), nsgotest.Size(1320, 840))
	pluginWindow.Post(func() {
		pluginClient.store = profileTestSource{}
		pluginClient.sourceStates = map[string]sourceViewState{}
		pluginClient.sidebarExpanded.Set(true)
		pluginClient.show("sort")
		pluginClient.settingsTab.Set(settingsLibrary)
		pluginClient.bumpSource()
	})
	pluginWindow.Settle()
	if !pluginWindow.Exists("id:source-search") || !pluginWindow.Exists("id:sidebar-categories") {
		t.Fatal("plugin source should expose remote search and categories")
	}
	if !pluginWindow.Exists("text:插件参数 · Plugin Test") || pluginWindow.Exists("text:包含子文件夹") {
		t.Fatal("plugin settings should show plugin params and hide local recursion")
	}
}
