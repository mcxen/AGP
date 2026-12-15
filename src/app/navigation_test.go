package app

import (
	"bytes"
	"context"
	"hash/maphash"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func navigationApp(test *testing.T, phone bool) (*app, *nsgotest.App) {
	test.Helper()
	env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}
	size := nsgotest.Size(1200, 780)
	if phone {
		env = core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}
		size = nsgotest.Size(390, 844)
	}
	config := filepath.Join(test.TempDir(), "library.json")
	var client *app
	window := nsgotest.Start(test, func(scope *core.Scope) core.Node {
		client = newApp(scope, config)
		return client.layout()
	}, nsgotest.Environment(env), size)
	return client, window
}

func navigationImage(test *testing.T) []byte {
	test.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		test.Fatal(err)
	}
	return data.Bytes()
}

func TestQueueFilterKeepsPlaybackAndOpensExactMatch(test *testing.T) {
	client, window := navigationApp(test, false)
	data := navigationImage(test)
	read := func(context.Context) ([]byte, error) { return data, nil }
	store := &source.Collection{ID: "images", Name: "Images", Entries: map[string][]source.Item{
		".": {
			{ID: "a", Name: "alpha.png", Kind: source.Image, Read: read},
			{ID: "b", Name: "bravo.png", Kind: source.Image, Read: read},
		},
	}}
	window.Post(func() { client.add(store) })
	window.WaitUntil(3*time.Second, func() bool { return client.playing.ID == "a" })
	window.Post(func() { client.engine.paused.Set(true) })
	window.Settle()
	serial := client.engine.serial
	window.Type("id:side-inspector", "bravo")
	if client.queueCount() != 1 || client.queueGroup(0)[0].ID != "b" || client.queueActive(0) {
		test.Fatal("expected only the second photo, without a playing indicator")
	}
	window.Type("id:side-inspector", "missing")
	if client.queueCount() != 0 || client.selected().ID != "a" || client.engine.serial != serial {
		test.Fatal("an empty search changed the active media")
	}
	window.Clear("id:side-inspector")
	window.Post(func() {
		client.toggleFavoriteFor(client.items[1])
		client.setFilter("收藏")
	})
	window.Settle()
	if client.engine.serial != serial || !client.engine.paused.GetUntracked() || len(client.prefs.History) != 1 {
		test.Fatal("filtering changed playback or history")
	}
	window.Post(func() {
		client.setGridMode(true)
		client.toggleQueue()
	})
	window.WaitFor("role:dialog >> text:bravo.png", 3*time.Second)
	window.Post(func() { client.engine.lastSwitch = time.Now() })
	window.Settle()
	window.Press("role:dialog >> text:bravo.png")
	window.Advance(100 * time.Millisecond)
	window.WaitUntil(3*time.Second, func() bool { return client.playing.ID == "b" })
	if client.gridMode.GetUntracked() || client.pos.Column != 1 || client.panelSig.GetUntracked() != "" {
		test.Fatal("selecting a filtered queue row should show the matching photo in the player")
	}
}

func TestGroupedVideosAdvanceWithinShow(test *testing.T) {
	items := []source.Item{
		{ID: "a/1", Name: "1", Kind: source.Video, Group: "a"},
		{ID: "a/2", Name: "3", Kind: source.Video, Group: "a"},
		{ID: "b/1", Name: "2", Kind: source.Video, Group: "b"},
	}
	for _, pref := range []rule{{}, {Descending: true}, {Order: 5, Last: "a/2"}} {
		groups, restored := arrange(items, pref, maphash.MakeSeed())
		if len(groups) != 2 {
			test.Fatalf("split show for %+v: %v", pref, groups)
		}
		first := cursor{}
		if groups[0][0].Group != "a" {
			first.Row = 1
		}
		if first.item(groups).ID != "a/1" || first.neighbor(groups, 1).item(groups).ID != "a/2" {
			test.Fatalf("sort changed the episode sequence: %+v", groups)
		}
		if pref.Last != "" && restored.item(groups).ID != pref.Last {
			test.Fatal("failed to restore episode after sort")
		}
	}
}

type navigationSource struct {
	*source.Collection
	closed atomic.Bool
}

func (store *navigationSource) Close() error {
	store.closed.Store(true)
	return nil
}

func TestSourceReplacementCommitsOnlyAfterScan(test *testing.T) {
	client, window := navigationApp(test, false)
	original := &navigationSource{Collection: &source.Collection{ID: "shared", Entries: map[string][]source.Item{".": nil}}}
	broken := &navigationSource{Collection: &source.Collection{ID: "shared"}}
	window.Post(func() { client.add(original) })
	window.WaitUntil(3*time.Second, func() bool { return client.store == original })
	window.Post(func() {
		client.feeds["feed"] = feedSession{original, time.Now()}
		client.scanSource(broken, ".", scanOptions{register: true, feed: "feed"})
	})
	window.WaitUntil(3*time.Second, broken.closed.Load)
	if original.closed.Load() || client.store != original || len(client.sources) != 1 || client.sources[0] != original || client.warmFeed("feed") != original {
		test.Fatal("failed scan replaced the working source")
	}
	replacement := &navigationSource{Collection: original.Collection}
	window.Post(func() { client.add(replacement) })
	window.WaitUntil(3*time.Second, original.closed.Load)
	if client.store != replacement || client.warmFeed("feed") != nil {
		test.Fatal("successful replacement retained a stale source")
	}
	window.Post(func() { client.removeSource("shared") })
	window.WaitUntil(3*time.Second, replacement.closed.Load)
	if client.store != nil || len(client.sources) != 0 {
		test.Fatal("disconnected source remained active")
	}
}

func TestMobileFolderSelectionRevealsPlayer(test *testing.T) {
	client, window := navigationApp(test, true)
	data := navigationImage(test)
	store := &source.Collection{ID: "tree", Name: "Tree", Entries: map[string][]source.Item{
		".":   {{ID: "a", Name: "Parent", Kind: source.Folder}},
		"a":   {{ID: "a/b", Name: "Child", Kind: source.Folder}},
		"a/b": {{ID: "a/b/01", Name: "01.png", Kind: source.Image, Read: func(context.Context) ([]byte, error) { return data, nil }}},
	}}
	window.Post(func() {
		client.show("sources")
		client.add(store)
	})
	window.WaitFor("text:Parent", 3*time.Second)
	window.Press("text:Parent")
	window.WaitFor("text:Child", 3*time.Second)
	if client.mobileNav.Depth() != 0 || client.mobileTab.GetUntracked() != 2 {
		test.Fatal("nested folder screens accumulated")
	}
	window.Press("text:Child")
	window.WaitUntil(3*time.Second, func() bool { return client.playing.ID == "a/b/01" })
	if client.mobileNav.Depth() != 0 || client.mobileTab.GetUntracked() != 0 {
		test.Fatal("folder still covers the player")
	}
}

func TestHomeResumesSubfolderAndRecoversMissingPath(test *testing.T) {
	client, window := navigationApp(test, false)
	root := test.TempDir()
	nested := filepath.Join(root, "nested")
	if err := os.Mkdir(nested, 0700); err != nil {
		test.Fatal(err)
	}
	for _, name := range []string{"root.png", "nested/first.png", "nested/second.png"} {
		if err := os.WriteFile(filepath.Join(root, name), navigationImage(test), 0600); err != nil {
			test.Fatal(err)
		}
	}
	window.Post(func() { client.openPath(root) })
	window.WaitUntil(3*time.Second, func() bool { return client.playing.ID == "root.png" })
	window.Post(func() { client.scan(client.store, "nested") })
	window.WaitUntil(3*time.Second, func() bool { return client.playing.ID == "nested/first.png" })
	window.Post(func() { client.move(0, 1) })
	window.WaitUntil(3*time.Second, func() bool { return client.playing.ID == "nested/second.png" })
	window.Post(client.goHome)
	window.Settle()
	book := client.homeBooks()[0]
	window.Post(func() { client.openBook(book, source.Item{}) })
	window.WaitUntil(3*time.Second, func() bool { return client.playing.ID == "nested/second.png" })
	if client.dir != "nested" {
		test.Fatalf("reopened %s", client.dir)
	}
	window.Post(client.goHome)
	window.Settle()
	if err := os.Rename(nested, filepath.Join(root, "moved")); err != nil {
		test.Fatal(err)
	}
	window.Post(func() { client.openBook(book, source.Item{}) })
	window.WaitUntil(3*time.Second, func() bool { return client.playing.ID == "root.png" })
	window.Post(func() { client.removeSource(localSourceKey(root)) })
	window.Settle()
	if _, err := os.Stat(filepath.Join(root, "root.png")); err != nil || len(client.prefs.Local) != 0 {
		test.Fatal("removing a recent source should only forget the directory")
	}
}

func TestCatalogReorderAndLegacyProgress(test *testing.T) {
	load := func(body string) *source.Collection {
		store, err := source.Import(strings.NewReader(`{"version":1,"name":"catalog","series":[`+body+`]}`), "fixture")
		if err != nil {
			test.Fatal(err)
		}
		return store
	}
	first := `{"title":"A","episodes":[{"url":"https://example.org/a.mp4"}]}`
	second := `{"title":"B","episodes":[{"url":"https://example.org/b.mp4"}]}`
	before := load(first + "," + second)
	after := load(second + `,{"title":"A","episodes":[{"url":"https://example.org/new.mp4"},{"url":"https://example.org/a.mp4"}]}`)
	dir := before.Entries["."][0].ID
	episode := before.Entries[dir][0]
	if after.Entries["."][1].ID != dir || after.Entries[dir][1].ID != episode.ID {
		test.Fatal("catalog reorder changed episode identity")
	}
	client := &app{store: after, dir: dir}
	if client.folderName() != "A" {
		test.Fatal("the folder title should show the series name")
	}
	repeated := load(`{"title":"A","episodes":[{"url":"https://example.org/a.mp4"},{"url":"https://example.org/a.mp4"}]}`)
	if repeated.Entries[dir][0].ID == repeated.Entries[dir][1].ID {
		test.Fatal("repeated URLs need distinct queue entries")
	}
	prefs := readPreferences("")
	prefix := before.Key() + "\x00"
	old := prefix + "series-1/1"
	key := prefix + episode.ID
	prefs.Favorites[old] = true
	prefs.Resume[old] = 30
	prefs.History = []string{old}
	prefs.Folders[prefix+"series-1"] = rule{Last: "series-1/1"}
	prefs.Progress[old] = MediaProgress{Key: old, ItemID: "series-1/1", URI: episode.URI}
	prefs.migrateCatalog(after)
	if !prefs.Favorites[key] || prefs.Resume[key] != 30 || prefs.History[0] != key || prefs.Folders[prefix+dir].Last != episode.ID {
		test.Fatal("legacy playback data did not follow the original episode")
	}
}

func TestMobileAlbumAddAndSourceSwitching(test *testing.T) {
	client, window := navigationApp(test, true)
	data := navigationImage(test)

	window.Post(func() { client.show("sources") })
	window.WaitFor("text:从系统相册选取", 3*time.Second)

	window.Post(func() {
		client.addAlbumFiles([]core.PickedFile{
			{Name: "", Data: data},
			{Name: "vacation.png", Data: data},
		})
	})
	window.WaitUntil(3*time.Second, func() bool {
		return client.store != nil && client.store.Key() == "photos" && len(client.items) == 2
	})
	if client.items[0].Name != "照片 1.jpg" || client.mobileTab.GetUntracked() != 0 {
		test.Fatalf("unexpected album state: items=%+v tab=%d", client.items, client.mobileTab.GetUntracked())
	}

	window.Post(func() {
		client.addAlbumFiles([]core.PickedFile{{Name: "sunset.png", Data: data}})
	})
	window.WaitUntil(3*time.Second, func() bool { return len(client.items) == 3 })

	window.Post(func() { client.show("sources") })
	window.WaitFor("text:3 张照片", 3*time.Second)
	openSec := window.FindMounted("text:已打开与最近（点击切换）")
	addSec := window.FindMounted("text:添加媒体源")
	if openSec == nil || addSec == nil || openSec.Bounds().Origin.Y > addSec.Bounds().Origin.Y {
		test.Fatalf("expected opened sources above add grid: open=%v add=%v", openSec, addSec)
	}

	// Verify desktop quick switcher in folders dialog includes opened sources directly.
	dClient, dWindow := navigationApp(test, false)
	s1 := &source.Collection{ID: "one", Name: "SourceOne", Entries: map[string][]source.Item{
		".": {{ID: "1.png", Name: "1.png", Kind: source.Image, Read: func(context.Context) ([]byte, error) { return data, nil }}},
	}}
	s2 := &source.Collection{ID: "two", Name: "SourceTwo", Entries: map[string][]source.Item{
		".": {{ID: "2.png", Name: "2.png", Kind: source.Image, Read: func(context.Context) ([]byte, error) { return data, nil }}},
	}}
	dWindow.Post(func() { dClient.add(s1) })
	dWindow.WaitUntil(3*time.Second, func() bool { return dClient.store == s1 })
	dWindow.Post(func() { dClient.add(s2) })
	dWindow.WaitUntil(3*time.Second, func() bool { return dClient.store == s2 })
	dWindow.Post(dClient.sourceNavigation)
	dWindow.WaitFor("role:dialog >> text:快速切换媒体源", 3*time.Second)
	dWindow.Press("role:dialog >> text:SourceOne")
	dWindow.WaitUntil(3*time.Second, func() bool { return dClient.store == s1 })
}
