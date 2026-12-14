package main

import (
	"context"
	"fmt"
	"hash/maphash"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/mcxen/AGP/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

var (
	base      = core.RGB(0x0e1515)
	panel     = core.RGB(0x172221)
	raised    = core.RGB(0x243330)
	accent    = core.RGB(0x97e4bf)
	highlight = core.RGB(0x203f36)
	ink       = core.RGB(0xf1f7f5)
	muted     = core.RGB(0xa3b9b2)
	glass     = core.RGBA(0x0c1514, .78)
	fill      = core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}
)

func box(style core.Style, nodes ...core.Node) core.View {
	return core.View{Style: style, Children: nodes}
}
func line(nodes ...core.Node) core.View {
	return box(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, nodes...)
}
func title(value string, size core.Points, color core.Color) core.Text {
	style := core.Style{FontSize: size, Color: color, FlexShrink: core.Shrink(1)}
	if size >= 17 {
		style.FontWeight = core.FontWeightBold
	}
	return core.Text{Content: value, Style: style, MaxLines: 1}
}
func glyph(image *core.SVG, size core.Points, color core.Color) core.Icon {
	return core.Icon{SVG: image, Style: core.Style{FontSize: size, Color: color, Width: core.Pt(size), Height: core.Pt(size)}}
}
func action(label string, image *core.SVG, active bool, press func()) core.View {
	color := ink
	style := core.Style{MinHeight: core.Pt(42), Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Left: 12, Right: 12}, Gap: 10, CornerRadius: 10}
	if active {
		style.Background = highlight
		color = accent
	}
	var nodes []core.Node
	if image != nil {
		nodes = append(nodes, glyph(image, 19, color))
	}
	if label != "" {
		nodes = append(nodes, title(label, 15, color))
	}
	return core.View{Style: style, Children: nodes, Label: label, OnPress: func(core.PressEvent) { press() }}
}
func symbol(label string, image *core.SVG, press func()) core.View {
	button := action("", image, false, press)
	button.Label = label
	button.Style.Background = glass
	button.Style.CornerRadius = 22
	return button
}
func (client *app) button(label string, image *core.SVG, key string) core.Node {
	return symbol(label, image, func() { client.command(key) })
}
func (client *app) dynamic(render func() core.Node) core.Node {
	return core.Dynamic(func(*core.Scope) core.Node { client.revision.Get(); return render() })
}
func (client *app) narrow() bool { return client.compact.Get() || client.focus.Get() }
func (client *app) layout() core.Node {
	layers := client.engine.surfaces()
	layers = append(layers, core.View{TestID: "gesture", Style: layer(), OnPress: func(core.PressEvent) { client.command("space") }, OnPan: func(event core.PanEvent) {
		if event.Phase == core.GestureEnded {
			client.swipe(float64(event.Translation.X), float64(event.Translation.Y))
		}
	}, OnWheel: client.wheel})
	layers = append(layers, client.dynamic(client.header), client.dynamic(client.controls), client.dynamic(client.status))
	showPanels := func() bool { return !client.narrow() }
	main := box(fill.Merge(core.Style{Direction: core.Row}),
		core.Show{When: showPanels, Then: func(*core.Scope) core.Node { return client.dynamic(client.sidebar) }},
		box(fill.Merge(core.Style{Overflow: core.Hidden, Background: core.RGB(0x090f0e)}), layers...),
		core.Show{When: showPanels, Then: func(*core.Scope) core.Node {
			return client.dynamic(func() core.Node {
				return box(core.Style{Width: core.Pt(280), Padding: core.All(16), Gap: 14}, line(title("播放队列", 18, ink), box(fill), client.button("排序", lucide.ListOrdered(), "s")), client.queue(), client.button("单条循环", lucide.Repeat1(), "r"))
			})
		}},
	)
	root := box(fill.Merge(core.Style{Background: base, Color: ink, PaddingEnv: core.EnvAll(core.EnvSafeArea)}), main, client.dynamic(client.dialog))
	root.OnFileDrop = func(paths []string) {
		if len(paths) > 0 {
			client.openPath(paths[0])
		}
	}
	return root
}
func (client *app) sidebar() core.Node {
	nav := []core.Node{line(glyph(lucide.Flower(), 32, accent), title("AcayFlower", 21, ink)), box(core.Style{Height: core.Pt(12)})}
	for index, name := range []string{"浏览", "收藏", "历史"} {
		filter := name
		if index == 0 {
			filter = ""
		}
		nav = append(nav, action(name, []*core.SVG{lucide.PanelsTopLeft(), lucide.Heart(), lucide.Clock()}[index], filter == client.filter, func() { client.filter = filter; client.rebuild() }))
	}
	nav = append(nav, line(title("媒体源", 13, muted), box(fill), symbol("添加媒体源", lucide.Plus(), func() { client.show("sources") })))
	list := []core.Node{action("本地文件夹", lucide.FolderOpen(), false, client.pickDirectory), action("SMB 服务器", lucide.HardDrive(), false, func() { client.show("smb") }), action("短剧订阅", lucide.Clapperboard(), false, func() { client.show("drama") })}
	for _, store := range client.sources {
		list = append(list, action(store.Title(), lucide.Folder(), client.store == store, func() { client.scan(store, ".") }))
	}
	if client.store != nil {
		list = append(list, client.directoryRows()...)
	}
	nav = append(nav, core.Scroll{Style: fill, Children: list}, action("键盘快捷键", lucide.CircleQuestionMark(), false, func() { client.show("help") }), action("文件夹设置", lucide.Settings2(), false, func() { client.show("sort") }))
	return box(core.Style{Width: core.Pt(222), Padding: core.All(15), Gap: 7, Background: panel}, nav...)
}
func (client *app) directoryRows() []core.Node {
	var nodes []core.Node
	if client.dir != "." {
		nodes = append(nodes, action("上一级", lucide.ArrowLeft(), false, func() { client.scan(client.store, path.Dir(client.dir)) }))
	}
	for _, folder := range client.folders {
		nodes = append(nodes, action(folder.Name, lucide.Folder(), false, func() { client.scan(client.store, folder.ID) }))
	}
	return nodes
}
func (client *app) header() core.Node {
	style := core.Style{Position: core.Absolute, Top: core.Pt(14), Left: core.Pt(15), Right: core.Pt(15), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}
	if client.focus.Get() {
		return box(style, box(fill), client.button("退出沉浸", lucide.Minimize(), "f"))
	}
	menu := symbol("媒体源", lucide.PanelsTopLeft(), func() { client.show("sources") })
	name := action(client.folderName(), lucide.ChevronDown(), false, func() {
		if client.store == nil {
			client.show("sources")
		} else {
			client.show("folders")
		}
	})
	name.Style.Background = glass
	name.Style.FlexShrink = core.Shrink(1)
	nodes := []core.Node{menu, name, box(fill), client.button("文件夹设置", lucide.SlidersHorizontal(), "s")}
	if client.compact.Get() {
		nodes = append(nodes, client.button("播放队列", lucide.ListVideo(), "q"))
	} else {
		nodes = append(nodes, client.button("沉浸浏览", lucide.Maximize(), "f"))
	}
	return box(style, nodes...)
}
func (client *app) status() core.Node {
	if client.selected().ID == "" {
		nodes := []core.Node{glyph(lucide.Flower(), 54, accent), title("AcayFlower", 29, ink), title("打开媒体源，开始浏览", 15, muted), action("选择文件夹", lucide.FolderOpen(), true, client.pickDirectory), action("相册、SMB 与短剧", lucide.Plus(), false, func() { client.show("sources") })}
		if client.notice != "" {
			nodes = append(nodes, core.Text{Content: client.notice, Style: core.Style{Color: muted, FontSize: 14}, MaxLines: 3})
		}
		return box(layer().Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 14, Padding: core.All(26)}), nodes...)
	}
	if client.notice == "" {
		return nil
	}
	return box(core.Style{Position: core.Absolute, Top: core.Pt(73), Left: core.Pt(16), Right: core.Pt(16), AlignItems: core.AlignCenter}, box(core.Style{Padding: core.All(10), Background: glass, CornerRadius: 10, MaxWidth: core.Pct(100)}, title(client.notice, 13, ink)))
}
func (client *app) controls() core.Node {
	item := client.selected()
	if item.ID == "" || client.focus.Get() {
		return nil
	}
	engine := client.engine
	fav := client.button("收藏", lucide.Heart(), "l")
	if client.prefs.Favorites[client.key(item)] {
		fav = action("已收藏", lucide.Heart(), true, client.favorite)
	}
	meta := []core.Node{box(fill, title(client.describe(), 17, ink)), fav}
	if client.compact.Get() {
		meta = append(meta, client.button("沉浸浏览", lucide.Expand(), "f"))
	}
	nodes := []core.Node{line(meta...)}
	previous, next := client.button("上一项", lucide.ChevronUp(), "up"), client.button("下一项", lucide.ChevronDown(), "down")
	if item.Kind == source.Image {
		group := client.groups[client.pos.Row]
		if len(group) > 1 {
			var thumbnails []core.Node
			limit := min(5, len(group))
			start := min(len(group)-limit, max(0, client.pos.Column-2))
			for index := start; index < start+limit; index++ {
				photo := group[index]
				var thumbnail core.Node
				if filepath.IsAbs(photo.URI) {
					thumbnail = core.Image{Source: core.ImageSource{URI: photo.URI}, ResizeMode: core.Cover, MaxPixels: 144, Style: core.Style{Width: core.Pt(42), Height: core.Pt(46), CornerRadius: 6}}
				} else {
					thumbnail = title(fmt.Sprint(index+1), 14, ink)
				}
				style := core.Style{Padding: core.All(3), CornerRadius: 9, Width: core.Pt(48), Height: core.Pt(52), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: raised}
				if index == client.pos.Column {
					style.Background = accent
				}
				thumbnails = append(thumbnails, core.View{Style: style, Children: []core.Node{thumbnail}, OnPress: func(core.PressEvent) { client.move(0, index-client.pos.Column) }})
			}
			nodes = append(nodes, box(core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, Gap: 6}, thumbnails...))
		}
		strip := []core.Node{client.button("上一张", lucide.ChevronLeft(), "left"), title(fmt.Sprintf("%d / %d", client.pos.Column+1, len(group)), 14, accent), client.button("下一张", lucide.ChevronRight(), "right"), box(fill), previous, next}
		nodes = append(nodes, line(strip...))
	} else {
		buffer := engine.shown()
		if buffer != nil && buffer.key == engine.target {
			media := buffer.video
			nodes = append(nodes, ui.Slider{Label: "播放进度", Value: func() float64 { return media.position().Seconds() }, MaxFunc: func() float64 { return max(.01, media.duration().Seconds()) }, OnChange: func(value float64) { media.seek(time.Duration(value * float64(time.Second))) }, Style: core.Style{Width: core.Pct(100)}})
			playIcon, soundIcon := lucide.Pause(), lucide.Volume2()
			if engine.paused || media.ended() {
				playIcon = lucide.Play()
			}
			if engine.muted {
				soundIcon = lucide.VolumeX()
			}
			clock := core.Text{ContentFunc: func() string { return stamp(media.position()) + " / " + stamp(media.duration()) }, Style: core.Style{FontSize: 13, Color: ink, FlexShrink: core.Shrink(1)}, MaxLines: 1}
			buttons := []core.Node{client.button("播放或暂停", playIcon, "space"), clock, box(fill), client.button("声音", soundIcon, "m")}
			if !client.compact.Get() && client.cx.Env().Window().Width >= 1040 {
				buttons = append(buttons, action(fmt.Sprintf("%.1f×", engine.rate), nil, false, func() { client.command("v") }), action("", lucide.Repeat1(), engine.loop, func() { client.command("r") }))
			}
			nodes = append(nodes, line(append(buttons, previous, next)...))
		} else {
			nodes = append(nodes, line(client.button("重试", lucide.RefreshCw(), "enter"), box(fill), previous, next))
		}
	}
	return box(core.Style{Position: core.Absolute, Left: core.Pt(12), Right: core.Pt(12), Bottom: core.Pt(12), Background: glass, CornerRadius: 15, Padding: core.All(12), Gap: 6}, nodes...)
}
func stamp(value time.Duration) string {
	seconds := int(value.Seconds())
	return fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
}
func (client *app) queue() core.Node {
	pref := client.pref()
	direction := "升序"
	if pref.Descending {
		direction = "降序"
	}
	rows := []core.Node{title(fmt.Sprintf("%d 项  ·  %s%s", len(client.groups), orders[pref.Order], direction), 13, muted)}
	start := max(0, client.pos.Row-5)
	if start > 0 {
		rows = append(rows, action("向前 10 项", lucide.ChevronUp(), false, func() { client.move(max(-10, -client.pos.Row), 0) }))
	}
	for index := start; index < min(len(client.groups), start+36); index++ {
		batch := client.groups[index]
		cover := batch[0]
		image := lucide.Film()
		label := cover.Name
		if cover.Kind == source.Image {
			image = lucide.Images()
			label = fmt.Sprintf("%d 张  ·  %s", len(batch), label)
		}
		row := action(label, image, client.pos.Row == index, func() { client.pos = cursor{Row: index}; client.panel = ""; client.play() })
		row.Style.MinHeight = core.Pt(58)
		if cover.Kind == source.Image && filepath.IsAbs(cover.URI) {
			row.Children[0] = core.Image{Source: core.ImageSource{URI: cover.URI}, ResizeMode: core.Cover, MaxPixels: 140, Style: core.Style{Width: core.Pt(54), Height: core.Pt(42), CornerRadius: 6}}
		} else if cover.Kind == source.Video && filepath.IsAbs(cover.URI) && client.cx.Env().Desktop() {
			cache := client.videoCover(cover.URI)
			row.Children[0] = core.Image{SourceFunc: cache.Get, ResizeMode: core.Cover, Style: core.Style{Width: core.Pt(54), Height: core.Pt(42), CornerRadius: 7, Background: raised}}
		}
		rows = append(rows, row)
	}
	if start+36 < len(client.groups) {
		rows = append(rows, action("向后 30 项", lucide.ChevronDown(), false, func() { client.move(30, 0) }))
	}
	return core.Scroll{Style: fill, Children: rows}
}

var thumbnailWorkers = make(chan struct{}, 2)

func (client *app) videoCover(name string) *core.Signal[core.ImageSource] {
	if cached := client.coverCache[name]; cached != nil {
		return cached
	}
	if len(client.coverCache) >= 128 {
		client.coverCache = make(map[string]*core.Signal[core.ImageSource])
	}
	cached := core.NewSignalFunc(client.cx, core.ImageSource{}, nil)
	client.coverCache[name] = cached
	go func() {
		thumbnailWorkers <- struct{}{}
		defer func() { <-thumbnailWorkers }()
		pixels := poster(name)
		if pixels != nil {
			client.cx.Post(func() {
				if client.coverCache[name] == cached {
					cached.Set(core.ImageSource{Pixels: pixels})
				}
			})
		}
	}()
	return cached
}
func (client *app) dialog() core.Node {
	if client.panel == "" {
		return nil
	}
	labels := map[string]string{"sources": "媒体源", "folders": "浏览文件夹", "smb": "连接 SMB 服务器", "drama": "短剧订阅", "help": "键盘快捷键", "queue": "播放队列", "sort": "文件夹设置"}
	header := line(title(labels[client.panel], 21, ink), box(fill), symbol("关闭", lucide.X(), func() { client.show("") }))
	var rows []core.Node
	add := func(label string, image *core.SVG, fn func()) { rows = append(rows, action(label, image, false, fn)) }
	switch client.panel {
	case "sources":
		add("系统相册 · 选择照片", lucide.Images(), client.album)
		add("选择视频和图片", lucide.Film(), func() { client.pickFiles(false) })
		add("本地文件夹", lucide.FolderOpen(), client.pickDirectory)
		add("添加 SMB 服务器", lucide.HardDrive(), func() { client.show("smb") })
		add("短剧订阅与导入", lucide.Clapperboard(), func() { client.show("drama") })
		for _, store := range client.sources {
			add(store.Title(), lucide.Folder(), func() { client.scan(store, ".") })
		}
		for _, name := range client.prefs.Local {
			add("最近 · "+filepath.Base(name), lucide.Clock(), func() { client.openPath(name) })
		}
		for _, filter := range []string{"浏览", "收藏", "历史"} {
			add("当前目录 · "+filter, lucide.ListVideo(), func() {
				client.panel = ""
				client.filter = filter
				if filter == "浏览" {
					client.filter = ""
				}
				client.rebuild()
			})
		}
	case "folders":
		add("切换媒体源", lucide.HardDrive(), func() { client.show("sources") })
		add("刷新目录", lucide.RefreshCw(), func() { client.scan(client.store, client.dir) })
		rows = append(rows, client.directoryRows()...)
	case "smb":
		for index, label := range []string{"主机或主机:端口", "共享名称/子目录", "用户名", "密码", "域（可选）"} {
			rows = append(rows, ui.Input{Placeholder: label, DefaultValue: client.form[index], Masked: index == 3, OnChange: func(value string) { client.form[index] = value }, Style: core.Style{Height: core.Pt(48)}})
		}
		rows = append(rows, action("连接", lucide.HardDrive(), true, func() {
			values := client.form
			client.form[3] = ""
			client.connect(func(ctx context.Context) (source.Source, error) {
				return source.Connect(ctx, source.SMBOptions{Address: values[0], Share: values[1], User: values[2], Password: values[3], Domain: values[4]})
			})
		}))
	case "drama":
		providers := source.Providers()
		for index, plugin := range providers {
			rows = append(rows, action(plugin.Name, lucide.Clapperboard(), client.provider == index, func() { client.provider = index; client.subscription = ""; client.change() }))
		}
		provider := providers[client.provider]
		rows = append(rows, ui.Input{Placeholder: provider.Prompt, DefaultValue: client.subscription, OnChange: func(value string) { client.subscription = value }})
		add("载入短剧目录", lucide.Clapperboard(), func() {
			address := strings.TrimSpace(client.subscription)
			client.connect(func(ctx context.Context) (source.Source, error) { return provider.Open(ctx, address) })
		})
		add("导入本地 JSON 目录", lucide.FolderOpen(), func() { client.pickFiles(true) })
	case "sort":
		if client.store == nil {
			add("先选择媒体源", lucide.FolderOpen(), func() { client.show("sources") })
			break
		}
		pref := client.pref()
		rows = append(rows, title("仅对「"+client.folderName()+"」生效", 13, muted))
		update := func() {
			pref.Last = ""
			client.prefs.Folders[client.directoryKey()] = pref
			client.persist()
			client.panel = ""
			client.filter = ""
			client.rebuild()
		}
		for index, label := range orders {
			rows = append(rows, action(label, lucide.ListOrdered(), pref.Order == index, func() {
				pref.Order = index
				if index == 5 {
					client.seed = maphash.MakeSeed()
				}
				update()
			}))
		}
		direction := "升序"
		if pref.Descending {
			direction = "降序"
		}
		add("排列方向 · "+direction, lucide.ArrowUpDown(), func() { pref.Descending = !pref.Descending; update() })
		rows = append(rows, action("连续图片合并成组", lucide.Images(), !pref.Separate, func() { pref.Separate = !pref.Separate; update() }), action("包含子文件夹", lucide.FolderPlus(), pref.Recursive, func() {
			pref.Recursive = !pref.Recursive
			client.prefs.Folders[client.directoryKey()] = pref
			client.persist()
			client.scan(client.store, client.dir)
		}), action("单条循环", lucide.Repeat1(), client.engine.loop, func() { client.panel = ""; client.command("r") }))
	case "help":
		for _, label := range []string{"↑ ↓   /   滚轮　切换视频和图片组", "← →　组内翻图", "空格　播放 / 暂停", "J / K　后退 / 前进 5 秒", "M　静音　　 V　倍速　　 R　循环", "L　收藏　　 F　沉浸　　 Esc　返回", "O　打开目录　　 S　排序　　 Q　队列", "Enter　重试　　 H　快捷键"} {
			rows = append(rows, box(core.Style{Padding: core.All(8)}, title(label, 15, ink)))
		}
	}
	var body core.Node = core.Scroll{Style: fill, Children: rows}
	if client.panel == "queue" {
		body = client.queue()
	}
	back := layer()
	back.Background = core.RGBA(0x030807, .65)
	surface := box(core.Style{Width: core.Pct(96), MaxWidth: core.Pt(430), Height: core.Pct(85), MaxHeight: core.Pt(660), Background: panel, Padding: core.All(20), Gap: 15, CornerRadius: 20}, header, body)
	return box(layer().Merge(core.Style{JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter}), core.View{Style: back, OnPress: func(core.PressEvent) { client.show("") }}, surface)
}
