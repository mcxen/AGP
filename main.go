package main

import (
	"context"
	"fmt"
	"hash/maphash"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mcxen/AGP/source"
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
)

type app struct {
	cx                         *core.Scope
	engine                     *engine
	revision                   *core.Signal[int]
	compact, focus             *core.Signal[bool]
	prefs                      preferences
	config                     string
	sources                    []source.Source
	store                      source.Source
	dir, panel, notice, filter string
	folders, items             []source.Item
	groups                     []group
	pos                        cursor
	seed                       maphash.Seed
	scanCancel                 context.CancelFunc
	scanID                     uint64
	saveLater                  func() bool
	temporary                  []string
	wheelX, wheelY             float64
	wheelAt                    time.Time
	wheelClaim                 bool
	form                       [5]string
	subscription               string
	provider                   int
	coverCache                 map[string]*core.Signal[core.ImageSource]
	generation                 uint64
}

func main() { nsgo.Run(Root, nsgo.WindowSize(1280, 820), nsgo.Appearance(core.AppearanceDark)) }
func Root(cx *core.Scope) core.Node {
	root := cx.DataDir()
	if root == "" {
		root, _ = os.UserConfigDir()
	}
	config := filepath.Join(root, "AcayFlower", "library.json")
	client := newApp(cx, config)
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		client.openPath(os.Args[1])
	} else if len(client.prefs.Local) > 0 && cx.Env().Desktop() {
		client.openPath(client.prefs.Local[0])
	}
	return client.layout()
}
func newApp(cx *core.Scope, config string) *app {
	client := &app{cx: cx, config: config, prefs: readPreferences(config), revision: core.NewSignal(cx, 0), compact: core.NewSignal(cx, !cx.Env().Desktop()), focus: core.NewSignal(cx, false), seed: maphash.MakeSeed(), dir: "."}
	cx.SetTitle("AcayFlower")
	theme := core.DefaultTheme()
	theme.Dark.Accent = accent
	theme.Dark.SetColor("accentFill", accent)
	theme.Light.SetColor("accentFill", accent)
	theme.Dark.AccentText = base
	theme.Dark.Focus = accent
	theme.Dark.Background = base
	theme.Dark.Surface = panel
	cx.SetTheme(theme)
	client.engine = newEngine(cx)
	client.engine.onShow = client.presented
	client.engine.onFail = func(err error) { client.message("无法载入，可继续切换 · " + err.Error()) }
	client.bind()
	cx.Effect(func() { client.compact.Set(cx.Env().Window().Width < 920) })
	cx.Effect(func() {
		buffer := client.engine.shown()
		if buffer != nil && buffer.video.ended() && !client.engine.loop {
			cx.Post(func() {
				if buffer == client.engine.shown() && buffer.video.ended() && buffer.key == client.engine.target {
					client.move(1, 0)
				}
			})
		}
	})
	cx.Cleanup(func() {
		if client.scanCancel != nil {
			client.scanCancel()
		}
		if client.saveLater != nil {
			client.saveLater()
		}
		client.prefs.save(config)
		for _, store := range client.sources {
			store.Close()
		}
		for _, file := range client.temporary {
			os.Remove(file)
		}
	})
	return client
}
func (client *app) change()             { client.revision.Update(func(last int) int { return last + 1 }) }
func (client *app) message(text string) { client.notice = text; client.change() }
func (client *app) show(panel string) {
	if client.panel == "smb" && panel != "smb" {
		client.form[3] = ""
	}
	client.panel = panel
	client.change()
}
func (client *app) persist() {
	if client.saveLater != nil {
		client.saveLater()
	}
	client.saveLater = client.cx.AfterFunc(450*time.Millisecond, func() {
		if err := client.prefs.save(client.config); err != nil {
			client.message("保存设置失败 · " + err.Error())
		}
	})
}
func (client *app) directoryKey() string {
	if client.store == nil {
		return ""
	}
	return client.store.Key() + "\x00" + client.dir
}
func (client *app) pref() rule                  { return client.prefs.Folders[client.directoryKey()] }
func (client *app) key(item source.Item) string { return client.store.Key() + "\x00" + item.ID }
func (client *app) playbackKey(item source.Item) string {
	return fmt.Sprintf("%d:%s", client.generation, client.key(item))
}
func (client *app) selected() source.Item { return client.pos.item(client.groups) }
func (client *app) openPath(name string) {
	if parsed, err := url.Parse(name); err == nil && parsed.Scheme == "file" {
		name = parsed.Path
	}
	var target string
	if info, err := os.Stat(name); err == nil && !info.IsDir() {
		if strings.EqualFold(filepath.Ext(name), ".json") {
			client.importCatalog(name)
			return
		}
		target = filepath.Base(name)
		name = filepath.Dir(name)
	}
	store, err := source.Local(name)
	if err != nil {
		client.message(err.Error())
		return
	}
	absolute := strings.TrimPrefix(store.ID, "local:")
	if client.cx.Env().Desktop() {
		client.prefs.Local = recent(client.prefs.Local, absolute, 8)
		client.persist()
	}
	if target != "" {
		key := store.Key() + "\x00."
		pref := client.prefs.Folders[key]
		pref.Last = target
		client.prefs.Folders[key] = pref
	}
	client.add(store)
}
func recent(items []string, value string, limit int) []string {
	items = slices.DeleteFunc(items, func(item string) bool { return value == item })
	return append([]string{value}, items[:min(limit-1, len(items))]...)
}
func (client *app) add(store source.Source) {
	for index, old := range client.sources {
		if old.Key() == store.Key() {
			client.sources = slices.Delete(client.sources, index, index+1)
			go old.Close()
			break
		}
	}
	client.sources = append([]source.Source{store}, client.sources...)
	client.scan(store, ".")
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
	if store == nil {
		return
	}
	ctx, id := client.begin()
	client.panel = ""
	client.message("正在读取 " + store.Title())
	recursive := client.prefs.Folders[store.Key()+"\x00"+dir].Recursive
	go func() {
		folders, media, err := source.Scan(ctx, store, dir, recursive)
		client.cx.Post(func() {
			if id != client.scanID {
				return
			}
			if err != nil {
				client.message("读取失败 · " + err.Error())
				return
			}
			client.generation++
			client.coverCache = make(map[string]*core.Signal[core.ImageSource])
			client.store = store
			client.dir = dir
			client.filter = ""
			client.folders = folders
			client.items = media
			client.rebuild()
			if len(media) == 0 && len(folders) > 0 {
				client.show("folders")
			}
		})
	}()
}
func (client *app) rebuild() {
	items := client.items
	if client.filter != "" {
		items = nil
		for _, item := range client.items {
			key := client.key(item)
			if client.filter == "收藏" && client.prefs.Favorites[key] || client.filter == "历史" && slices.Contains(client.prefs.History, key) {
				items = append(items, item)
			}
		}
	}
	client.groups, client.pos = arrange(items, client.pref(), client.seed)
	if client.filter == "历史" {
		client.groups = nil
		client.pos = cursor{}
		for _, key := range client.prefs.History {
			for _, item := range items {
				if client.key(item) == key {
					client.groups = append(client.groups, group{item})
					break
				}
			}
		}
	}
	client.play()
}
func (client *app) play() {
	item := client.selected()
	if item.ID == "" {
		client.engine.serial++
		client.engine.target = ""
		if current := client.engine.shown(); current != nil {
			current.video.pause()
		}
		client.engine.active.Set(-1)
		for index := range client.engine.slots {
			client.engine.slots[index].stop()
		}
		client.message("这里还没有可浏览的媒体")
		return
	}
	client.message("正在准备  " + item.Name)
	client.engine.switchTo(client.playbackKey(item), item)
}
func (client *app) presented() {
	item := client.selected()
	if item.ID == "" {
		return
	}
	pref := client.pref()
	pref.Last = item.ID
	client.prefs.Folders[client.directoryKey()] = pref
	client.prefs.History = recent(client.prefs.History, client.key(item), 120)
	client.persist()
	client.message("")
	serial := client.engine.serial
	client.cx.AfterFunc(100*time.Millisecond, func() {
		if serial != client.engine.serial {
			return
		}
		next := client.pos.step(client.groups, 0, 1)
		if next == client.pos {
			next = client.pos.step(client.groups, 1, 0)
		}
		if next != client.pos {
			item := next.item(client.groups)
			client.engine.load(client.playbackKey(item), item)
		}
	})
}
func (client *app) move(row, column int) {
	next := client.pos.step(client.groups, row, column)
	if next == client.pos {
		return
	}
	client.pos = next
	client.play()
}
func (client *app) favorite() {
	if item := client.selected(); item.ID != "" {
		key := client.key(item)
		if client.prefs.Favorites[key] {
			delete(client.prefs.Favorites, key)
		} else {
			client.prefs.Favorites[key] = true
		}
		client.persist()
		if client.filter == "收藏" {
			client.rebuild()
		} else {
			client.change()
		}
	}
}
func (client *app) command(key string) {
	if key == "escape" {
		if client.panel != "" {
			client.show("")
		} else {
			client.focus.Set(false)
		}
		return
	}
	if client.panel != "" {
		return
	}
	engine := client.engine
	switch key {
	case "down", "pagedown":
		client.move(1, 0)
	case "up", "pageup":
		client.move(-1, 0)
	case "left":
		client.move(0, -1)
	case "right":
		client.move(0, 1)
	case "space":
		if current := engine.shown(); current != nil && current.video.ended() {
			engine.paused = true
		}
		if client.selected().Kind == source.Image {
			client.focus.Set(!client.focus.GetUntracked())
			return
		}
		engine.paused = !engine.paused
	case "m":
		engine.muted = !engine.muted
	case "r":
		engine.loop = !engine.loop
	case "f":
		client.focus.Set(!client.focus.GetUntracked())
	case "l":
		client.favorite()
	case "o", "mod+o":
		client.pickDirectory()
	case "s":
		client.show("sort")
	case "q":
		client.show("queue")
	case "h":
		client.show("help")
	case "j", "k":
		if current := engine.shown(); current != nil {
			delta := 5 * time.Second
			if key == "j" {
				delta = -delta
			}
			current.video.seek(max(0, min(current.video.duration(), current.video.position()+delta)))
		}
	case "v":
		engine.rate += 0.5
		if engine.rate > 2 {
			engine.rate = 0.5
		}
	case "enter":
		client.play()
	}
	engine.apply()
	client.change()
}
func (client *app) bind() {
	for _, key := range strings.Fields("up down left right pageup pagedown space escape m r f l o mod+o s q h j k v enter") {
		client.cx.OnKeyWith(key, core.KeyOptions{When: core.KeyNotEditing, Repeat: slices.Contains([]string{"up", "down", "left", "right", "j", "k"}, key)}, func() { client.command(key) })
	}
}
func (client *app) swipe(dx, dy float64) {
	if client.panel != "" || math.Max(math.Abs(dx), math.Abs(dy)) < 26 {
		return
	}
	if math.Abs(dx) > math.Abs(dy) {
		client.move(0, int(math.Copysign(1, -dx)))
	} else {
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
			client.message(err.Error())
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
	client.cx.PickImages(core.PickOptions{Multiple: true, MaxDimension: 2400}, func(files []core.PickedFile) {
		var items []source.Item
		for index, file := range files {
			items = append(items, source.Item{ID: fmt.Sprintf("%d/%s", index, file.Name), Name: file.Name, Kind: source.Image, Size: int64(len(file.Data)), Modified: file.Modified, Read: func(context.Context) ([]byte, error) { return file.Data, nil }})
		}
		if len(items) > 0 {
			client.add(&source.Collection{ID: "photos", Name: "系统相册", Entries: map[string][]source.Item{".": items}})
		}
	})
}
func (client *app) pickFiles(catalog bool) {
	types := []string{"image/*", "video/*"}
	if catalog {
		types = []string{".json"}
	}
	client.show("")
	client.cx.PickFiles(core.PickFilesOptions{Multiple: !catalog, Types: types}, func(files []core.File, err error) {
		if err != nil {
			client.message(err.Error())
			return
		}
		if len(files) == 0 {
			return
		}
		var items []source.Item
		for _, file := range files {
			if file.Temporary {
				client.temporary = append(client.temporary, file.Path)
			}
			if catalog {
				client.importCatalog(file.Path)
				return
			}
			kind := source.Type(file.Name)
			if kind == "" {
				continue
			}
			items = append(items, source.Item{ID: file.Path, Name: file.Name, URI: file.Path, Kind: kind, Size: file.Size, Modified: file.Modified, Read: func(context.Context) ([]byte, error) {
				reader, err := os.Open(file.Path)
				if err != nil {
					return nil, err
				}
				defer reader.Close()
				return source.ReadLimit(reader, 80<<20)
			}})
		}
		client.add(&source.Collection{ID: "picked", Name: "选中的文件", Entries: map[string][]source.Item{".": items}})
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
func (client *app) connect(open func(context.Context) (source.Source, error)) {
	ctx, id := client.begin()
	client.panel = ""
	client.message("正在连接媒体源…")
	go func() {
		store, err := open(ctx)
		client.cx.Post(func() {
			if client.scanID != id {
				if err == nil && store != nil {
					go store.Close()
				}
				return
			}
			if err == nil && store == nil {
				client.message("媒体源未返回内容")
				return
			}
			if err != nil {
				client.message("连接失败 · " + err.Error())
				return
			}
			client.add(store)
		})
	}()
}
func (client *app) folderName() string {
	if client.store == nil {
		return "媒体源"
	}
	if client.dir == "." {
		return client.store.Title()
	}
	return path.Base(client.dir)
}
func (client *app) describe() string {
	item := client.selected()
	if item.ID == "" {
		return ""
	}
	return fmt.Sprintf("%d / %d    ·    %s", client.pos.Row+1, len(client.groups), item.Name)
}
