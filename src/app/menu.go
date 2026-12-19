package app

import (
	"fmt"
	"path/filepath"

	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func menuIcon(svg *core.SVG) desktop.MenuIcon {
	return desktop.MenuIcon{SVG: svg, Template: true}
}

func (client *app) sleepMenuItems() []desktop.MenuItem {
	active := client.sleepText.GetUntracked()
	return []desktop.MenuItem{
		{Label: "关闭定时", Checkable: true, Radio: true, Checked: active == "", OnSelect: func() { client.setSleepTimer(0, false) }},
		{Separator: true},
		{Label: "播完当前视频后暂停", Checkable: true, Radio: true, Checked: client.sleepAfterItem, OnSelect: func() { client.setSleepTimer(0, true) }},
		{Label: "15 分钟后暂停", OnSelect: func() { client.setSleepTimer(15, false) }},
		{Label: "30 分钟后暂停", OnSelect: func() { client.setSleepTimer(30, false) }},
		{Label: "60 分钟后暂停", OnSelect: func() { client.setSleepTimer(60, false) }},
	}
}

func (client *app) enhanceMenuItems() []desktop.MenuItem {
	level := client.engine.enhance.GetUntracked()
	labels := []string{"关闭（原画）", "标准增强", "鲜明增强"}
	var items []desktop.MenuItem
	for i, lbl := range labels {
		lvl := i
		items = append(items, desktop.MenuItem{
			Label:     lbl,
			Checkable: true,
			Radio:     true,
			Checked:   level == lvl,
			OnSelect:  func() { client.setEnhance(lvl) },
		})
	}
	return items
}

func (client *app) trackSubmenus() (audioItems, subItems []desktop.MenuItem) {
	cur := client.engine.shownUntracked()
	if cur == nil || cur.kind != source.Video {
		return nil, nil
	}
	audioTracks, subTracks := cur.video.tracks()
	curAudio := cur.video.audioTrack()
	curSub := cur.video.subtitleTrack()

	for _, tr := range audioTracks {
		track := tr
		audioItems = append(audioItems, desktop.MenuItem{
			Label:     track.Label,
			Checkable: true,
			Radio:     true,
			Checked:   curAudio == track.ID,
			OnSelect: func() {
				if err := cur.video.selectAudio(track.ID); err != nil {
					client.toast(ui.ToastError, "切换音轨失败", err.Error())
				}
			},
		})
	}

	subItems = append(subItems, desktop.MenuItem{
		Label:     "关闭字幕",
		Checkable: true,
		Radio:     true,
		Checked:   curSub < 0,
		OnSelect: func() {
			_ = cur.video.selectSubtitle(-1)
		},
	})
	for _, tr := range subTracks {
		track := tr
		subItems = append(subItems, desktop.MenuItem{
			Label:     track.Label,
			Checkable: true,
			Radio:     true,
			Checked:   curSub == track.ID,
			OnSelect: func() {
				if err := cur.video.selectSubtitle(track.ID); err != nil {
					client.toast(ui.ToastError, "切换字幕失败", err.Error())
				}
			},
		})
	}
	subItems = append(subItems,
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{
			Label:    "加载外挂字幕 (.srt/.vtt/.ass)…",
			Icon:     menuIcon(lucide.FolderOpen()),
			OnSelect: client.pickSubtitle,
		},
	)
	return audioItems, subItems
}

// installMenus registers a reactive native desktop menu bar (macOS menu bar / Windows & Linux menu).
func (client *app) installMenus() {
	if !client.cx.Env().Desktop() {
		return
	}
	client.cx.Effect(func() {
		paused := client.engine.paused.Get()
		muted := client.engine.muted.Get()
		loop := client.engine.loop.Get()
		rate := client.engine.rate.Get()
		fitCover := client.engine.fitCover.Get()
		autoHide := client.autoHide.Get()
		_ = client.engine.enhance.Get()
		_ = client.sleepText.Get()
		hideLib := client.hideLibrary.Get()
		hideQ := client.hideQueue.Get()
		focus := client.focus.Get()
		grid := client.gridMode.Get()
		_ = client.rowSig.Get()
		_ = client.colSig.Get()
		_ = client.favRev.Get()
		_ = client.engine.active.Get()
		item := client.selected()
		hasMedia := item.ID != ""
		isVideo := hasMedia && item.Kind == source.Video
		isFav := hasMedia && client.prefs.Favorites[client.key(item)]

		playLabel := "暂停"
		playIcon := lucide.Pause()
		if paused {
			playLabel = "播放"
			playIcon = lucide.Play()
		}

		var speedItems []desktop.MenuItem
		for _, r := range []float64{0.5, 0.75, 1.0, 1.25, 1.5, 2.0, 3.0} {
			speed := r
			speedItems = append(speedItems, desktop.MenuItem{
				Label:     fmt.Sprintf("%.2g×", speed),
				Checkable: true,
				Radio:     true,
				Checked:   rate == speed,
				OnSelect: func() {
					client.setRate(speed)
				},
			})
		}

		audioMenu, subMenu := client.trackSubmenus()
		if len(audioMenu) == 0 {
			audioMenu = []desktop.MenuItem{{Label: "默认音轨", Disabled: true}}
		}
		if len(subMenu) == 0 {
			subMenu = []desktop.MenuItem{{Label: "暂无字幕", Disabled: true}}
		}

		desktop.SetApplicationMenu(client.cx, []desktop.MenuItem{
			{
				Label: "AcayFlower",
				Items: []desktop.MenuItem{
					{Label: "关于 AcayFlower", Role: desktop.MenuAbout},
					{Label: "检查更新…", Icon: menuIcon(lucide.Download()), OnSelect: func() { client.checkForUpdates(false) }},
					{Separator: true},
					{Label: "设置…", Icon: menuIcon(lucide.Settings()), Shortcut: "mod+,", OnSelect: func() { client.show("sort") }},
					{Separator: true},
					{Label: "隐藏 AcayFlower", Role: desktop.MenuHide},
					{Label: "隐藏其他", Role: desktop.MenuHideOthers},
					{Label: "全部显示", Role: desktop.MenuShowAll},
					{Separator: true},
					{Label: "退出 AcayFlower", Role: desktop.MenuQuit},
				},
			},
			{
				Label: "文件",
				Items: []desktop.MenuItem{
					{Label: "打开本地文件夹…", Icon: menuIcon(lucide.FolderOpen()), Shortcut: "mod+o", OnSelect: client.pickDirectory},
					{Label: "选择视频和图片…", Icon: menuIcon(lucide.Film()), OnSelect: func() { client.pickFiles(false) }},
					{Label: "连接 SMB 服务器…", Icon: menuIcon(lucide.HardDrive()), OnSelect: func() { client.show("smb") }},
					{Label: "短剧目录订阅…", Icon: menuIcon(lucide.Clapperboard()), OnSelect: func() { client.show("drama") }},
					{Label: "选择本地短剧根目录…", Icon: menuIcon(lucide.Clapperboard()), OnSelect: client.pickSeriesRoot},
					{Separator: true},
					{Label: "刷新当前目录", Icon: menuIcon(lucide.RefreshCw()), Shortcut: "mod+r", Disabled: client.store == nil, OnSelect: func() {
						if client.store != nil {
							client.scan(client.store, client.dir)
						}
					}},
					{Separator: true},
					{Label: "复制当前文件", Icon: menuIcon(lucide.Copy()), Disabled: !hasMedia || !filepath.IsAbs(item.URI), OnSelect: func() {
						client.copyItemFile(item)
					}},
					{Separator: true},
					{Label: "关闭窗口", Role: desktop.MenuClose},
				},
			},
			{
				Label: "播放",
				Items: []desktop.MenuItem{
					{Label: playLabel, Icon: menuIcon(playIcon), Disabled: !hasMedia, OnSelect: func() { client.command("space") }},
					{Separator: true},
					{Label: "上一项", Icon: menuIcon(lucide.ChevronUp()), Disabled: !hasMedia, OnSelect: func() { client.move(-1, 0) }},
					{Label: "下一项", Icon: menuIcon(lucide.ChevronDown()), Disabled: !hasMedia, OnSelect: func() { client.move(1, 0) }},
					{Label: "上一张图片", Icon: menuIcon(lucide.ChevronLeft()), Disabled: !hasMedia, OnSelect: func() { client.move(0, -1) }},
					{Label: "下一张图片", Icon: menuIcon(lucide.ChevronRight()), Disabled: !hasMedia, OnSelect: func() { client.move(0, 1) }},
					{Separator: true},
					{Label: "后退 5 秒", Disabled: !isVideo, OnSelect: func() { client.seekBy(-5 * 1e9) }},
					{Label: "前进 5 秒", Disabled: !isVideo, OnSelect: func() { client.seekBy(5 * 1e9) }},
					{Label: "上一帧", Disabled: !isVideo, OnSelect: func() { client.stepFrame(-1) }},
					{Label: "下一帧", Disabled: !isVideo, OnSelect: func() { client.stepFrame(1) }},
					{Separator: true},
					{Label: "静音", Icon: menuIcon(lucide.VolumeX()), Checkable: true, Checked: muted, OnSelect: func() { client.command("m") }},
					{Label: "单条循环", Icon: menuIcon(lucide.Repeat1()), Checkable: true, Checked: loop, OnSelect: func() { client.command("r") }},
					{Label: "播放速度", Items: speedItems},
					{Label: "音轨", Disabled: !isVideo, Items: audioMenu},
					{Label: "字幕", Disabled: !isVideo, Items: subMenu},
					{Label: "定时关闭", Icon: menuIcon(lucide.Moon()), Items: client.sleepMenuItems()},
					{Separator: true},
					{Label: "收藏当前项", Icon: menuIcon(lucide.Heart()), Checkable: true, Checked: isFav, Disabled: !hasMedia, OnSelect: client.favorite},
				},
			},
			{
				Label: "视图",
				Items: []desktop.MenuItem{
					{Label: "显示资料库边栏", Icon: menuIcon(lucide.PanelLeft()), Shortcut: "mod+1", Checkable: true, Checked: !hideLib, OnSelect: client.toggleLibrary},
					{Label: "显示播放队列", Icon: menuIcon(lucide.PanelRight()), Shortcut: "mod+2", Checkable: true, Checked: !hideQ, OnSelect: client.toggleQueue},
					{Label: "网格瀑布流视图", Icon: menuIcon(lucide.LayoutGrid()), Shortcut: "mod+g", Checkable: true, Checked: grid, OnSelect: func() { client.setGridMode(!grid) }},
					{Separator: true},
					{Label: "悬浮自动隐藏控制条", Checkable: true, Checked: autoHide, OnSelect: func() { client.setAutoHide(!autoHide) }},
					{Label: "充满画布 (Cover)", Icon: menuIcon(lucide.Crop()), Checkable: true, Checked: fitCover, OnSelect: client.toggleFit},
					{Label: "GPU 画质增强", Icon: menuIcon(lucide.Sparkles()), Items: client.enhanceMenuItems()},
					{Label: "沉浸模式", Icon: menuIcon(lucide.Maximize()), Checkable: true, Checked: focus, OnSelect: func() { client.command("f") }},
					{Separator: true},
					{Label: "进入全屏幕", Role: desktop.MenuToggleFullScreen},
				},
			},
			{
				Label: "窗口",
				Role:  desktop.MenuWindowMenu,
				Items: []desktop.MenuItem{
					{Label: "最小化", Role: desktop.MenuMinimize},
					{Label: "缩放", Role: desktop.MenuZoom},
					{Separator: true},
					{Label: "前置全部窗口", Role: desktop.MenuBringAllToFront},
				},
			},
			{
				Label: "帮助",
				Role:  desktop.MenuHelpMenu,
				Items: []desktop.MenuItem{
					{Label: "键盘与手势指南", Icon: menuIcon(lucide.Keyboard()), OnSelect: func() { client.show("help") }},
				},
			},
		})
	})
}

// openStageContextMenu opens a native OS context menu at the right-clicked coordinates.
func (client *app) openStageContextMenu(at core.Point) {
	if !client.cx.Env().Desktop() {
		return
	}
	item := client.selected()
	if item.ID == "" {
		desktop.PopupMenu(client.cx, []desktop.MenuItem{
			{Label: "打开本地文件夹…", Icon: menuIcon(lucide.FolderOpen()), OnSelect: client.pickDirectory},
			{Label: "连接 SMB 服务器…", Icon: menuIcon(lucide.HardDrive()), OnSelect: func() { client.show("smb") }},
			{Label: "短剧目录订阅…", Icon: menuIcon(lucide.Clapperboard()), OnSelect: func() { client.show("drama") }},
		}, at, nil)
		return
	}
	client.openItemContextMenu(item, -1, at)
}

func (client *app) openItemContextMenu(item source.Item, rowIndex int, at core.Point) {
	if !client.cx.Env().Desktop() || item.ID == "" {
		return
	}
	key := client.key(item)
	isFav := client.prefs.Favorites[key]
	favLabel := "收藏"
	if isFav {
		favLabel = "取消收藏"
	}
	items := []desktop.MenuItem{}
	if rowIndex >= 0 && (client.gridMode.GetUntracked() || rowIndex != client.queueIndex()) {
		items = append(items, desktop.MenuItem{
			Label:    "立即播放",
			Icon:     menuIcon(lucide.Play()),
			OnSelect: func() { client.openQueueItem(rowIndex) },
		})
	} else if item.Kind == source.Video {
		playLabel := "暂停"
		playIcon := lucide.Pause()
		if client.engine.paused.GetUntracked() {
			playLabel = "播放"
			playIcon = lucide.Play()
		}
		items = append(items, desktop.MenuItem{
			Label:    playLabel,
			Icon:     menuIcon(playIcon),
			OnSelect: func() { client.command("space") },
		})
	}
	items = append(items,
		desktop.MenuItem{
			Label:     favLabel,
			Icon:      menuIcon(lucide.Heart()),
			Checkable: true,
			Checked:   isFav,
			OnSelect:  func() { client.toggleFavoriteFor(item) },
		},
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{
			Label:     "充满画布 (Cover)",
			Icon:      menuIcon(lucide.Crop()),
			Checkable: true,
			Checked:   client.engine.fitCover.GetUntracked(),
			OnSelect:  client.toggleFit,
		},
		desktop.MenuItem{
			Label:     "单条循环",
			Icon:      menuIcon(lucide.Repeat1()),
			Checkable: true,
			Checked:   client.engine.loop.GetUntracked(),
			OnSelect:  func() { client.command("r") },
		},
		desktop.MenuItem{
			Label: "GPU 画质增强",
			Icon:  menuIcon(lucide.Sparkles()),
			Items: client.enhanceMenuItems(),
		},
		desktop.MenuItem{
			Label: "定时关闭",
			Icon:  menuIcon(lucide.Moon()),
			Items: client.sleepMenuItems(),
		},
	)
	if item.Kind == source.Video {
		curRate := client.engine.rate.GetUntracked()
		var speeds []desktop.MenuItem
		for _, r := range []float64{0.5, 0.75, 1.0, 1.25, 1.5, 2.0, 3.0} {
			speed := r
			speeds = append(speeds, desktop.MenuItem{
				Label:     fmt.Sprintf("%.2g×", speed),
				Checkable: true,
				Radio:     true,
				Checked:   curRate == speed,
				OnSelect:  func() { client.setRate(speed) },
			})
		}
		items = append(items, desktop.MenuItem{Label: "播放速度", Items: speeds})
		if rowIndex < 0 {
			audioMenu, subMenu := client.trackSubmenus()
			if len(audioMenu) > 0 {
				items = append(items, desktop.MenuItem{Label: "切换音轨", Items: audioMenu})
			}
			if len(subMenu) > 0 {
				items = append(items, desktop.MenuItem{Label: "字幕与外挂", Items: subMenu})
			}
		}
	}
	if filepath.IsAbs(item.URI) {
		items = append(items,
			desktop.MenuItem{Separator: true},
			desktop.MenuItem{
				Label:    "复制文件",
				Icon:     menuIcon(lucide.Copy()),
				OnSelect: func() { client.copyItemFile(item) },
			},
		)
	}
	items = append(items,
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{
			Label:    "排序与播放设置…",
			Icon:     menuIcon(lucide.SlidersHorizontal()),
			OnSelect: func() { client.show("sort") },
		},
	)
	desktop.PopupMenu(client.cx, items, at, nil)
}

func (client *app) copyItemFile(item source.Item) {
	if !filepath.IsAbs(item.URI) {
		return
	}
	client.cx.WriteClipboardFiles([]string{item.URI}, func(err error) {
		if err != nil {
			client.toast(ui.ToastError, "复制失败", err.Error())
			return
		}
		client.toast(ui.ToastSuccess, "已复制文件", item.Name)
	})
}
