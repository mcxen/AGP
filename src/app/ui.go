package app

import (
	"context"
	"fmt"
	"hash/maphash"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/mcxen/AGP/src/source"
	nsbase "github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
)

func box(style core.Style, nodes ...core.Node) core.View {
	return core.View{Style: style, Children: nodes}
}

func title(cx *core.Scope, value string, size core.Points, color func() core.Color) core.Text {
	weight := ui.Regular
	if size >= 15 {
		weight = ui.Semibold
	}
	t := ui.Text(value, size, weight, color)
	t.Style.FlexShrink = core.Shrink(1)
	t.MaxLines = 1
	t.EllipsizeMode = core.EllipsizeTail
	return t
}

func glyph(image *core.SVG, size core.Points, color core.Color) core.Icon {
	return core.Icon{
		SVG:   image,
		Style: core.Style{FontSize: size, Color: color, Width: core.Pt(size), Height: core.Pt(size)},
	}
}

func navRow(cx *core.Scope, label string, icon func() *core.SVG, active bool, press func()) core.View {
	colors := ui.ColorsOf(cx)
	tints := ui.TintsOf(cx)
	fg := colors.Text
	if active {
		fg = colors.Accent
	}
	var children []core.Node
	if icon != nil {
		children = append(children, ui.Icon(icon, 15.5, fg))
	}
	if label != "" {
		w := ui.Regular
		if active {
			w = ui.Medium
		}
		txt := ui.Text(label, 13.5, w, fg)
		txt.Style.FlexShrink = core.Shrink(1)
		txt.MaxLines = 1
		txt.EllipsizeMode = core.EllipsizeTail
		children = append(children, txt)
	}
	return core.View{
		Style: core.Style{
			MinHeight:    core.Pt(34),
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Padding:      core.Symmetric(0, 10),
			Gap:          9,
			CornerRadius: 10,
			BorderCurve:  core.BorderCurveContinuous,
		},
		StyleFunc: func() core.Style {
			s := hoverStyle(cx)
			if active {
				s.Background = tints.Accent()
				s.BorderColor = ui.Alpha(colors.Accent(), 0.24)
				s.BorderWidth = 1
			}
			return s
		},
		Children: children,
		Label:    label,
		Desktop:  core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		OnPress:  func(core.PressEvent) { press() },
	}
}

func pillIcon(cx *core.Scope, tip string, icon func() *core.SVG, selected func() bool, tint func() core.Color, press func()) core.Node {
	colors := ui.ColorsOf(cx)
	tints := ui.TintsOf(cx)
	btn := core.View{
		Label:   tip,
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		Style: core.Style{
			Width:          core.Pt(30),
			Height:         core.Pt(30),
			CornerRadius:   15,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		StyleFunc: func() core.Style {
			s := hoverStyle(cx)
			if selected != nil && selected() {
				s.Background = tints.Accent()
			}
			return s
		},
		OnPress: func(core.PressEvent) { press() },
		Children: []core.Node{
			ui.IconOf(icon, 15.5, func() core.Color {
				if tint != nil {
					return tint()
				}
				if selected != nil && selected() {
					return colors.Accent()
				}
				return colors.Text()
			}),
		},
	}
	if tip == "" || !cx.Env().Desktop() {
		return btn
	}
	return ui.Tooltip{Text: tip, Trigger: btn}
}

// headerMetrics computes the exact optical top-bar height and traffic-light clearance
// from macOS/desktop TitleBar geometry so Traffic Lights, Left Sidebar, Stage Glass Pills,
// and Right Queue Inspector share ONE unified horizontal centerline (Y = tb.Top / 2).
func (client *app) headerMetrics() (panelHeaderH, topBarTop, trafficLeft, trafficRight core.Points) {
	tb := desktop.TitleBar(client.cx)
	const outerMargin core.Points = 8
	const pillHeight core.Points = 36
	if tb.Top > 0 {
		panelHeaderH = max(34, tb.Top-2*outerMargin)
		topBarTop = max(6, (tb.Top-pillHeight)/2)
	} else {
		panelHeaderH = 36
		topBarTop = 8
	}
	return panelHeaderH, topBarTop, tb.Left, tb.Right
}

func (client *app) feedStage(stageSize *core.Signal[core.Size]) core.Node {
	feedLayers := client.engine.surfaces(stageSize)
	feedLayers = append(feedLayers, core.View{
		TestID: "gesture",
		Style:  layer(),
		OnMouseMove: func(core.MouseEvent) {
			client.wakeHUD()
		},
		OnMouseDown: func(event core.MouseButtonEvent) {
			if event.Button == core.MouseButtonLeft {
				client.beginHoldBoost()
			}
		},
		OnMouseUp: func(event core.MouseButtonEvent) {
			if event.Button == core.MouseButtonLeft || event.Clicks == 0 {
				client.endHoldBoost()
			}
		},
		OnPress: func(event core.PressEvent) {
			client.handleStagePress(event, stageSize.GetUntracked().Width)
		},
		OnPan: func(event core.PanEvent) {
			if event.Phase == core.GestureBegan {
				client.endHoldBoost()
			}
			if event.Phase == core.GestureEnded {
				client.swipe(float64(event.Translation.X), float64(event.Translation.Y))
			}
		},
		OnPinch: func(event core.GestureEvent) {
			if event.Phase == core.GestureEnded {
				if event.Value > 1.14 && !client.engine.fitCover.GetUntracked() {
					client.toggleFit()
				} else if event.Value < 0.86 && client.engine.fitCover.GetUntracked() {
					client.toggleFit()
				}
			}
		},
		OnWheel: client.wheel,
		OnContextMenu: func(event core.ContextMenuEvent) {
			client.endHoldBoost()
			client.openStageContextMenu(event.PagePosition)
		},
	})

	return core.View{
		StyleFunc: func() core.Style {
			s := layer()
			if !mobile.IsAvailable(client.cx) && client.gridMode.Get() {
				s.Visibility = core.VisibilityHidden
			}
			return s
		},
		Children: append(
			feedLayers,
			client.fadeScrim(true),
			client.fadeScrim(false),
			client.subtitleOverlay(),
			client.boostBanner(),
			client.whisperBar(),
			client.bottomDeck(),
		),
	}
}

func (client *app) layout() core.Node {
	if mobile.IsAvailable(client.cx) {
		return client.mobileLayout()
	}
	return client.desktopLayout()
}

func (client *app) desktopLayout() core.Node {
	colors := ui.ColorsOf(client.cx)
	stageSize := core.NewSignal(client.cx, core.Size{})

	feedStage := client.feedStage(stageSize)
	gridStage := core.Show{
		When: client.gridMode.Get,
		Then: func(*core.Scope) core.Node {
			return core.View{
				Style:    layer(),
				Children: []core.Node{client.masonryView(stageSize, nil)},
			}
		},
	}

	stage := core.View{
		Style: fill.Merge(core.Style{Overflow: core.Hidden}),
		OnLayout: func(bounds core.Bounds) {
			stageSize.Set(bounds.Size)
		},
		Children: []core.Node{
			feedStage,
			gridStage,
			client.topBar(),
			client.centerOverlay(),
			client.emptyState(),
		},
	}

	body := box(
		fill.Merge(core.Style{Direction: core.Row}),
		core.Show{
			When: client.libraryVisible,
			Then: func(*core.Scope) core.Node { return client.sidebar() },
		},
		stage,
		core.Show{
			When: client.queueVisible,
			Then: func(*core.Scope) core.Node { return client.queueInspector() },
		},
	)

	root := core.View{
		Style: fill.Merge(core.Style{
			PaddingEnv: core.EnvAll(core.EnvSafeArea),
		}),
		StyleFunc: func() core.Style {
			return core.Style{
				Background: stageBackdropColor(client.cx),
				Color:      colors.Text(),
			}
		},
		Children: []core.Node{
			client.backdrop(),
			body,
			client.dialogs(),
			ui.Toasts{
				Toaster:   client.toaster,
				Placement: ui.ToastTopEnd,
				Inset:     16,
			},
		},
	}
	root.OnFileDrop = func(paths []string) {
		if len(paths) > 0 {
			client.openPath(paths[0])
		}
	}
	return root
}

// mobileLayout builds the native iOS / Android experience using ui.TabShell
// (native Liquid Glass UITabBar on iOS 26+ / Material 3 bar on Android) and
// base.Nav + ui.NavPage (native UINavigationBar with large titles & SF Symbols).
func (client *app) mobileLayout() core.Node {
	colors := ui.ColorsOf(client.cx)
	stageSize := core.NewSignal(client.cx, core.Size{})
	gridScroll := &core.Ref{}
	sourcesScroll := &core.Ref{}

	playTab := core.View{
		Style: fill.Merge(core.Style{Overflow: core.Hidden}),
		OnLayout: func(bounds core.Bounds) {
			stageSize.Set(bounds.Size)
		},
		Children: []core.Node{
			client.backdrop(),
			client.feedStage(stageSize),
			client.mobileTopBar(),
			client.centerOverlay(),
			client.emptyState(),
		},
	}

	navHeaderAction := func(icon func() *core.SVG, label string, press func()) core.Node {
		return ui.IconButton{
			Icon:    icon,
			Label:   label,
			Variant: ui.IconButtonGhost,
			Size:    32,
			OnPress: press,
		}
	}

	gridTab := ui.NavPage(client.cx, nsbase.NavPage{
		Title: "瀑布流",
		Children: []core.Node{
			core.View{
				Style: fill,
				OnLayout: func(bounds core.Bounds) {
					stageSize.Set(bounds.Size)
				},
				Children: []core.Node{
					core.Dynamic(func(*core.Scope) core.Node {
						_ = client.listRev.Get()
						if len(client.groups) == 0 {
							return client.emptyState()
						}
						return client.masonryView(stageSize, gridScroll)
					}),
				},
			},
		},
	}, ui.NavHeader{
		Scroll: gridScroll,
		Trailing: []core.Node{
			navHeaderAction(lucide.SlidersHorizontal, "排序与设置", func() { client.show("sort") }),
			navHeaderAction(lucide.Plus, "媒体源", func() { client.show("sources") }),
		},
		Symbols: func() []core.HeaderSymbol {
			return []core.HeaderSymbol{
				{Name: "slider.horizontal.3", Label: "排序与设置"},
				{Name: "plus", Label: "媒体源"},
			}
		},
	})

	sourcesTab := ui.NavPage(client.cx, nsbase.NavPage{
		Title:            "媒体源",
		HeaderLargeTitle: client.cx.Env().OS() == core.OSIOS && !client.cx.Env().Simulated(),
		Children: []core.Node{
			core.Scroll{
				Ref:   sourcesScroll,
				Style: fill,
				StyleFunc: func() core.Style {
					return core.Style{
						Padding: core.Edges{
							Top:    12,
							Left:   16,
							Right:  16,
							Bottom: 24 + ui.TabBarInset(client.cx),
						},
						Gap: 16,
					}
				},
				Children: []core.Node{
					appSegmented(client.cx, "筛选范围", []ui.Option[string]{
						{Value: "", Label: "全部"},
						{Value: "收藏", Label: "收藏"},
						{Value: "历史", Label: "历史"},
					}, client.filterSig.Get, func(v string) {
						client.filterSig.Set(v)
						client.rebuild()
					}, true, false),
					client.sourcesPageSections(),
				},
			},
		},
	}, ui.NavHeader{
		Scroll: sourcesScroll,
		Trailing: []core.Node{
			navHeaderAction(lucide.SlidersHorizontal, "播放与排序设置", func() { client.show("sort") }),
			navHeaderAction(lucide.Keyboard, "手势指南", func() { client.show("help") }),
		},
		Symbols: func() []core.HeaderSymbol {
			return []core.HeaderSymbol{
				{Name: "slider.horizontal.3", Label: "播放与排序设置"},
				{Name: "questionmark.circle", Label: "手势指南"},
			}
		},
	})

	queueTab := ui.NavPage(client.cx, nsbase.NavPage{
		Title:            "播放队列",
		HeaderLargeTitle: client.cx.Env().OS() == core.OSIOS && !client.cx.Env().Simulated(),
		Children: []core.Node{
			core.View{
				Style: fill.Merge(core.Style{
					Padding: core.Edges{Top: 8, Left: 12, Right: 12},
					Gap:     8,
				}),
				Children: []core.Node{
					ui.Input{
						Placeholder: "筛选当前列表…",
						Value:       client.searchSig.Get,
						OnChange: func(v string) {
							client.searchSig.Set(v)
							client.rebuild()
						},
					},
					client.virtualQueueList(&client.queueRef),
				},
			},
		},
	}, ui.NavHeader{
		Scroll: &client.queueRef,
		Trailing: []core.Node{
			navHeaderAction(lucide.SlidersHorizontal, "排序与设置", func() { client.show("sort") }),
		},
		Symbols: func() []core.HeaderSymbol {
			return []core.HeaderSymbol{
				{Name: "slider.horizontal.3", Label: "排序与设置"},
			}
		},
	})

	tabs := []ui.ShellTab{
		{
			Text:       "播放",
			SystemIcon: "play.rectangle.fill",
			Icon:       lucide.Play,
			Content:    func(*core.Scope) core.Node { return playTab },
		},
		{
			Text:       "瀑布流",
			SystemIcon: "square.grid.2x2.fill",
			Icon:       lucide.LayoutGrid,
			Content:    func(*core.Scope) core.Node { return gridTab },
		},
		{
			Text:       "媒体源",
			SystemIcon: "folder.fill",
			Icon:       lucide.FolderOpen,
			Content:    func(*core.Scope) core.Node { return sourcesTab },
		},
		{
			Text:       "队列",
			SystemIcon: "list.bullet",
			Icon:       lucide.ListVideo,
			Content:    func(*core.Scope) core.Node { return queueTab },
		},
	}

	navStack := client.mobileNav.Stack(fill, func(cx *core.Scope, route string, _ func() int) nsbase.NavPage {
		if route == "tabs" {
			return nsbase.NavPage{
				HeaderHidden: true,
				Children: []core.Node{
					ui.TabShell{
						Label:     "主导航",
						Tabs:      tabs,
						Selected:  client.mobileTab.Get,
						BarHidden: func() bool { return client.mobileTab.Get() == 0 && client.focus.Get() },
						OnChange: func(idx int) {
							prev := client.mobileTab.GetUntracked()
							if prev == idx {
								return
							}
							client.mobileTab.Set(idx)
							if idx == 0 {
								client.gridMode.Set(false)
								client.play()
							} else if prev == 0 {
								client.saveResume()
								client.endHoldBoost()
								client.focus.Set(false)
								client.engine.paused.Set(true)
								client.engine.apply()
							}
						},
					},
				},
			}
		}

		pageTitle := map[string]string{
			"folders": "文件夹",
			"smb":     "连接 SMB 服务器",
			"drama":   "短剧目录订阅",
			"sort":    "播放与文件夹设置",
			"help":    "手势与快捷键",
		}[route]

		var body core.Node
		switch route {
		case "folders":
			body = client.foldersDialogBody()
		case "smb":
			body = client.smbDialogBody()
		case "drama":
			body = client.dramaDialogBody()
		case "sort":
			body = client.sortDialogBody()
		case "help":
			body = client.helpDialogBody()
		}

		scrollRef := &core.Ref{}
		return ui.NavPage(cx, nsbase.NavPage{
			Title: pageTitle,
			Children: []core.Node{
				core.Scroll{
					Ref:   scrollRef,
					Style: fill,
					StyleFunc: func() core.Style {
						return core.Style{
							Padding: core.Edges{
								Top:    14,
								Left:   16,
								Right:  16,
								Bottom: 24 + core.Insets(cx).Bottom,
							},
						}
					},
					Children: []core.Node{body},
				},
			},
		}, ui.NavHeader{Scroll: scrollRef})
	})

	return core.View{
		Style: fill,
		StyleFunc: func() core.Style {
			return core.Style{
				Background: colors.Background(),
				Color:      colors.Text(),
			}
		},
		Children: []core.Node{
			navStack,
			client.dialogs(),
			ui.Toasts{
				Toaster:   client.toaster,
				Placement: ui.ToastTopEnd,
				Inset:     16,
			},
		},
	}
}

func (client *app) mobileTopBar() core.Node {
	colors := ui.ColorsOf(client.cx)
	return core.Show{
		When: func() bool { return client.focus.Get() || client.hudVisible.Get() },
		Then: func(*core.Scope) core.Node {
			return core.View{
				PointerEvents: core.PointerEventsBoxNone,
				StyleFunc: func() core.Style {
					top := max(core.Points(10), core.Insets(client.cx).Top+4)
					return core.Style{
						Position:   core.Absolute,
						Top:        core.Pt(top),
						Left:       core.Pt(12),
						Right:      core.Pt(12),
						Height:     core.Pt(38),
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        8,
					}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return !client.focus.Get() },
						Then: func(*core.Scope) core.Node {
							cap := client.capsule(
								core.View{
									Style: hoverStyle(client.cx).Merge(core.Style{
										Height:       core.Pt(30),
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Padding:      core.Symmetric(0, 10),
										Gap:          5,
										CornerRadius: 15,
										MaxWidth:     core.Pt(210),
									}),
									OnPress: func(core.PressEvent) {
										if client.store == nil {
											client.show("sources")
										} else {
											client.show("folders")
										}
									},
									Children: []core.Node{
										core.Text{
											MaxLines:      1,
											EllipsizeMode: core.EllipsizeMiddle,
											Style:         core.Style{FontSize: 13, FontWeight: ui.Medium, FlexShrink: core.Shrink(1)},
											StyleFunc:     ui.Colored(colors.Text),
											ContentFunc: func() string {
												_ = client.sourceRev.Get()
												return client.folderName()
											},
										},
										core.Text{
											MaxLines:  1,
											Style:     core.Style{FontSize: 11.5, FontVariant: core.FontTabularNums},
											StyleFunc: ui.Colored(colors.Muted),
											ContentFunc: func() string {
												_ = client.listRev.Get()
												if len(client.groups) == 0 {
													return ""
												}
												return fmt.Sprintf("· %d", len(client.groups))
											},
										},
										ui.Icon(lucide.ChevronDown, 12.5, colors.Muted),
									},
								},
							)
							cap.Style.Height = core.Pt(38)
							return cap
						},
					},
					box(fill),
					core.Show{
						When: func() bool { return client.sleepText.Get() != "" },
						Then: func(*core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Height:     core.Pt(34),
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Padding:    core.Symmetric(0, 10),
									Gap:        5,
								},
								StyleFunc: func() core.Style { return client.glassCapsuleStyle(17, true) },
								OnPress: func(core.PressEvent) {
									client.setSleepTimer(0, false)
									client.toast(ui.ToastInfo, "已取消定时关闭", "")
								},
								Children: []core.Node{
									ui.Icon(lucide.Moon, 13, colors.Accent),
									core.Text{
										Style:       core.Style{FontSize: 12, FontWeight: ui.Medium, FontVariant: core.FontTabularNums},
										StyleFunc:   ui.Colored(colors.Accent),
										ContentFunc: client.sleepText.Get,
									},
								},
							}
						},
					},
					core.Show{
						When: client.focus.Get,
						Then: func(*core.Scope) core.Node {
							cap := client.capsule(
								pillIcon(client.cx, "退出沉浸", lucide.Minimize2, nil, nil, func() { client.command("f") }),
							)
							cap.Style.Height = core.Pt(38)
							return cap
						},
						Else: func(*core.Scope) core.Node {
							cap := client.capsule(
								pillIcon(client.cx, "充满画布 / 完整画面", func() *core.SVG {
									if client.engine.fitCover.Get() {
										return lucide.Crop()
									}
									return lucide.Scan()
								}, client.engine.fitCover.Get, nil, client.toggleFit),
								pillIcon(client.cx, "设置", lucide.SlidersHorizontal, nil, nil, func() { client.show("sort") }),
								pillIcon(client.cx, "沉浸模式", lucide.Maximize2, nil, nil, func() { client.command("f") }),
							)
							cap.Style.Height = core.Pt(38)
							return cap
						},
					},
				},
			}
		},
	}
}

func (client *app) fadeScrim(top bool) core.Node {
	style := core.Style{
		Position:   core.Absolute,
		Left:       core.Pt(0),
		Right:      core.Pt(0),
		Height:     core.Pt(176),
		Bottom:     core.Pt(0),
		Transition: core.Transition{Duration: 240 * time.Millisecond, Easing: core.EaseOut},
	}
	angle := float32(180)
	if top {
		style.Height = core.Pt(88)
		style.Top = core.Pt(0)
		style.Bottom = core.Length{}
		angle = 0
	}
	return core.View{
		PointerEvents: core.PointerEventsNone,
		Style:         style,
		StyleFunc: func() core.Style {
			if client.focus.Get() || !client.hudVisible.Get() || client.selected().ID == "" {
				return core.Style{Opacity: core.Alpha(0)}
			}
			var grads []core.Gradient
			if client.cx.Dark() {
				grads = []core.Gradient{
					core.LinearGradient(angle, core.RGBA(0x050810, 0), core.RGBA(0x050810, .14), core.RGBA(0x050810, .48)),
				}
			} else {
				grads = []core.Gradient{
					core.LinearGradient(angle, core.RGBA(0x050810, 0), core.RGBA(0x050810, .06), core.RGBA(0x050810, .24)),
				}
			}
			return core.Style{Opacity: core.Alpha(1), Gradients: grads}
		},
	}
}

// sidebar renders the macOS 26 Tahoe floating Liquid Glass library panel.
func (client *app) sidebar() core.Node {
	colors := ui.ColorsOf(client.cx)
	topRow := core.View{
		StyleFunc: func() core.Style {
			headerH, _, tbLeft, _ := client.headerMetrics()
			leftPad := core.Points(12)
			if tbLeft > 0 {
				leftPad = max(12, tbLeft-8)
			}
			return core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Height:     core.Pt(headerH),
				Padding:    core.Edges{Left: leftPad, Right: 6},
				Gap:        6,
			}
		},
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Children: []core.Node{
			core.Show{
				When: func() bool { return desktop.TitleBar(client.cx).Left == 0 },
				Then: func(*core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							ui.Icon(lucide.Flower, 16, colors.Accent),
							title(client.cx, "AcayFlower", 14.5, colors.Text),
						},
					}
				},
			},
			box(fill),
			pillIcon(client.cx, "收起边栏  B", lucide.PanelLeft, nil, colors.Muted, client.toggleLibrary),
		},
	}

	// Native segmented control: NSSegmentedControl on macOS, ui.Tabs elsewhere.
	filterTabs := core.View{
		Style: core.Style{Padding: core.Edges{Top: 6, Bottom: 2, Left: 8, Right: 8}},
		Children: []core.Node{
			appSegmented(client.cx, "筛选范围", []ui.Option[string]{
				{Value: "", Label: "全部"},
				{Value: "收藏", Label: "收藏"},
				{Value: "历史", Label: "历史"},
			}, client.filterSig.Get, func(v string) {
				client.filterSig.Set(v)
				client.rebuild()
			}, true, true),
		},
	}

	addSourceMenu := ui.Menu{
		Label: "添加媒体源",
		Face: core.View{
			Style: core.Style{
				Width:          core.Pt(26),
				Height:         core.Pt(26),
				CornerRadius:   13,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			StyleFunc: func() core.Style { return hoverStyle(client.cx) },
			Children:  []core.Node{ui.Icon(lucide.Plus, 15, colors.Text)},
		},
		Children: []core.Node{
			ui.MenuItem{Text: "打开本地文件夹…", Icon: lucide.FolderOpen, Shortcut: "mod+o", OnSelect: client.pickDirectory},
			ui.MenuItem{Text: "选择视频和图片…", Icon: lucide.Film, OnSelect: func() { client.pickFiles(false) }},
			ui.MenuItem{Text: "从系统相册选择照片…", Icon: lucide.Images, OnSelect: client.album},
			ui.MenuSeparator{},
			ui.MenuItem{Text: "连接 SMB 服务器…", Icon: lucide.HardDrive, OnSelect: func() { client.show("smb") }},
			ui.MenuItem{Text: "短剧目录订阅 / JSON…", Icon: lucide.Clapperboard, OnSelect: func() { client.show("drama") }},
		},
	}

	sourcesHeader := box(
		core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Left: 2, Right: 8, Top: 4}},
		sectionLabel(client.cx, "媒体源"),
		box(fill),
		addSourceMenu,
	)

	sourceTree := core.Dynamic(func(*core.Scope) core.Node {
		_ = client.sourceRev.Get()
		var rows []core.Node
		for _, store := range client.sources {
			s := store
			rows = append(rows, navRow(client.cx, s.Title(), lucide.HardDrive, client.store == s && client.dir == ".", func() {
				client.scan(s, ".")
			}))
		}
		if client.store != nil {
			if client.dir != "." {
				rows = append(rows, navRow(client.cx, "上一级 · "+path.Base(path.Dir(client.dir)), lucide.ArrowLeft, false, func() {
					client.scan(client.store, path.Dir(client.dir))
				}))
			}
			if len(client.folders) > 0 {
				rows = append(rows, sectionLabel(client.cx, "子文件夹"))
				for _, folder := range client.folders {
					f := folder
					rows = append(rows, navRow(client.cx, f.Name, lucide.Folder, false, func() {
						client.scan(client.store, f.ID)
					}))
				}
			}
		}
		var recents []string
		for _, p := range client.prefs.Local {
			already := false
			for _, s := range client.sources {
				if s.Key() == "local:"+p {
					already = true
					break
				}
			}
			if !already {
				recents = append(recents, p)
			}
		}
		if len(recents) > 0 {
			rows = append(rows, hairline(client.cx), sectionLabel(client.cx, "最近打开"))
			for _, name := range recents {
				p := name
				rows = append(rows, navRow(client.cx, filepath.Base(p), lucide.Clock, false, func() {
					client.openPath(p)
				}))
			}
		}
		if len(rows) == 0 {
			rows = append(rows, navRow(client.cx, "打开本地文件夹…", lucide.FolderOpen, false, client.pickDirectory))
		}
		return core.Scroll{
			Style:    fill.Merge(core.Style{Padding: core.Symmetric(2, 6), Gap: 2}),
			Children: rows,
		}
	})

	footer := box(
		core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Padding:    core.Edges{Top: 4, Left: 6, Right: 6, Bottom: 2},
			Gap:        4,
		},
		box(fill, navRow(client.cx, "播放与排序设置", lucide.SlidersHorizontal, false, func() { client.show("sort") })),
		pillIcon(client.cx, "键盘与手势  H", lucide.Keyboard, nil, colors.Muted, func() { client.show("help") }),
	)

	return core.View{
		Style: core.Style{
			Width:    core.Pt(230),
			Margin:   core.Edges{Top: 8, Left: 8, Bottom: 8},
			Padding:  core.Edges{Top: 0, Bottom: 8, Left: 2, Right: 2},
			Gap:      4,
			Overflow: core.Hidden,
		},
		StyleFunc: func() core.Style { return client.glassPanelStyle(20) },
		Children:  []core.Node{topRow, filterTabs, sourcesHeader, sourceTree, hairline(client.cx), footer},
	}
}

// topBar draws a calm, balanced macOS 26 Liquid Glass toolbar aligned strictly on Y = 26pt.
func (client *app) topBar() core.Node {
	colors := ui.ColorsOf(client.cx)

	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		OnMouseEnter:  func(core.MouseEvent) { client.setHUDHover(true) },
		OnMouseLeave:  func(core.MouseEvent) { client.setHUDHover(false) },
		StyleFunc: func() core.Style {
			_, topBarTop, tbLeft, tbRight := client.headerMetrics()
			left := core.Points(12)
			if !client.libraryVisible() && tbLeft > 0 {
				left = tbLeft + 8
			}
			right := core.Points(12)
			if !client.queueVisible() && tbRight > 0 {
				right = tbRight + 8
			}
			return core.Style{
				Position:   core.Absolute,
				Top:        core.Pt(topBarTop),
				Left:       core.Pt(left),
				Right:      core.Pt(right),
				Height:     core.Pt(36),
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        8,
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return !client.focus.Get() && client.hudVisible.Get() },
				Then: func(*core.Scope) core.Node {
					var leftNodes []core.Node
					leftNodes = append(leftNodes, core.Show{
						When: func() bool { return !client.libraryVisible() },
						Then: func(*core.Scope) core.Node {
							if client.compact.Get() {
								return pillIcon(client.cx, "媒体源", lucide.PanelsTopLeft, nil, nil, func() { client.show("sources") })
							}
							return pillIcon(client.cx, "展开边栏  B", lucide.PanelLeft, nil, nil, client.toggleLibrary)
						},
					})

					folderBtn := core.View{
						Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
						Style: core.Style{
							Height:       core.Pt(28),
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Padding:      core.Symmetric(0, 10),
							Gap:          5,
							CornerRadius: 14,
							MaxWidth:     core.Pt(220),
						},
						StyleFunc: func() core.Style { return hoverStyle(client.cx) },
						OnPress: func(core.PressEvent) {
							if client.store == nil {
								client.show("sources")
							} else {
								client.show("folders")
							}
						},
						Children: []core.Node{
							core.Text{
								MaxLines:      1,
								EllipsizeMode: core.EllipsizeMiddle,
								Style:         core.Style{FontSize: 13, FontWeight: ui.Medium, FlexShrink: core.Shrink(1)},
								StyleFunc:     ui.Colored(colors.Text),
								ContentFunc: func() string {
									_ = client.sourceRev.Get()
									return client.folderName()
								},
							},
							core.Text{
								MaxLines:  1,
								Style:     core.Style{FontSize: 11.5, FontVariant: core.FontTabularNums},
								StyleFunc: ui.Colored(colors.Muted),
								ContentFunc: func() string {
									_ = client.listRev.Get()
									if len(client.groups) == 0 {
										return ""
									}
									return fmt.Sprintf("· %d", len(client.groups))
								},
							},
							ui.Icon(lucide.ChevronDown, 12.5, colors.Muted),
						},
					}
					leftNodes = append(leftNodes, folderBtn)

					cap := client.capsule(leftNodes...)
					cap.Style.Height = core.Pt(36)
					cap.Style.Padding = core.Symmetric(0, 4)
					return cap
				},
			},
			core.View{
				Style:   fill.Merge(core.Style{Height: core.Pt(36)}),
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
			},
			// Center Native View Switcher: NSSegmentedControl on macOS, ui.Tabs elsewhere.
			core.Show{
				When: func() bool {
					_ = client.listRev.Get()
					return !client.focus.Get() && client.hudVisible.Get() && len(client.items) > 0
				},
				Then: func(*core.Scope) core.Node {
					return core.View{
						Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
						Children: []core.Node{
							appSegmented(client.cx, "视图模式", []ui.Option[bool]{
								{Value: false, Label: "流浏览"},
								{Value: true, Label: "瀑布流"},
							}, client.gridMode.Get, client.setGridMode, false, false),
						},
					}
				},
			},
			core.View{
				Style:   fill.Merge(core.Style{Height: core.Pt(36)}),
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
			},
			core.Show{
				When: func() bool { return client.sleepText.Get() != "" },
				Then: func(*core.Scope) core.Node {
					return ui.Tooltip{
						Text: "点击取消定时关闭",
						Trigger: core.View{
							Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
							Style: core.Style{
								Height:     core.Pt(32),
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Padding:    core.Symmetric(0, 10),
								Gap:        5,
							},
							StyleFunc: func() core.Style { return client.glassCapsuleStyle(18, true) },
							OnPress: func(core.PressEvent) {
								client.setSleepTimer(0, false)
								client.toast(ui.ToastInfo, "已取消定时关闭", "")
							},
							Children: []core.Node{
								ui.Icon(lucide.Moon, 13, colors.Accent),
								core.Text{
									Style:       core.Style{FontSize: 12, FontWeight: ui.Medium, FontVariant: core.FontTabularNums},
									StyleFunc:   ui.Colored(colors.Accent),
									ContentFunc: client.sleepText.Get,
								},
							},
						},
					}
				},
			},
			core.Show{
				When: client.focus.Get,
				Then: func(*core.Scope) core.Node {
					cap := client.capsule(
						pillIcon(client.cx, "退出沉浸  F / Esc", lucide.Minimize2, nil, nil, func() { client.command("f") }),
					)
					cap.Style.Height = core.Pt(36)
					cap.Style.Padding = core.Symmetric(0, 4)
					return cap
				},
				Else: func(*core.Scope) core.Node {
					return core.Show{
						When: client.hudVisible.Get,
						Then: func(*core.Scope) core.Node {
							return core.Dynamic(func(*core.Scope) core.Node {
								if client.gridMode.Get() {
									cap := client.capsule(
										pillIcon(client.cx, "排序与分组  S", lucide.ListFilter, nil, nil, func() { client.show("sort") }),
									)
									cap.Style.Height = core.Pt(36)
									cap.Style.Padding = core.Symmetric(0, 4)
									return cap
								}
								var actions []core.Node
								actions = append(actions, pillIcon(client.cx, "充满画布 / 完整画面  C", func() *core.SVG {
									if client.engine.fitCover.Get() {
										return lucide.Crop()
									}
									return lucide.Scan()
								}, client.engine.fitCover.Get, nil, client.toggleFit))
								if !client.libraryVisible() {
									actions = append(actions, pillIcon(client.cx, "播放与排序设置  S", lucide.SlidersHorizontal, nil, nil, func() { client.show("sort") }))
								}
								if !client.queueVisible() {
									actions = append(actions, pillIcon(client.cx, "展开播放队列  Q", lucide.PanelRight, nil, nil, client.toggleQueue))
								}
								actions = append(actions, pillIcon(client.cx, "沉浸模式  F", lucide.Maximize2, nil, nil, func() { client.command("f") }))
								cap := client.capsule(actions...)
								cap.Style.Height = core.Pt(36)
								cap.Style.Padding = core.Symmetric(0, 4)
								return cap
							})
						},
					}
				},
			},
		},
	}
}

// boostBanner shows a sleek top-center glass pill while long-pressing for temporary 2x/3x speed boost.
func (client *app) boostBanner() core.Node {
	colors := ui.ColorsOf(client.cx)
	return core.Show{
		When: func() bool { return client.boostSig.Get() > 0 },
		Then: func(*core.Scope) core.Node {
			return core.View{
				PointerEvents: core.PointerEventsNone,
				StyleFunc: func() core.Style {
					top := core.Points(56)
					if mobile.IsAvailable(client.cx) {
						top = max(56, core.Insets(client.cx).Top+50)
					}
					return core.Style{
						Position:   core.Absolute,
						Top:        core.Pt(top),
						Left:       core.Pt(0),
						Right:      core.Pt(0),
						AlignItems: core.AlignCenter,
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Padding:    core.Symmetric(6, 14),
							Gap:        6,
						},
						StyleFunc: func() core.Style { return client.glassCapsuleStyle(18, false) },
						Children: []core.Node{
							ui.Icon(lucide.Play, 13, colors.Accent),
							core.Text{
								Style:     core.Style{FontSize: 12.5, FontWeight: ui.Semibold, FontVariant: core.FontTabularNums},
								StyleFunc: ui.Colored(colors.Text),
								ContentFunc: func() string {
									return fmt.Sprintf("倍速快进 %.2g×", client.boostSig.Get())
								},
							},
						},
					},
				},
			}
		},
	}
}

// subtitleOverlay renders live embedded or external text subtitles cleanly above the media deck.
func (client *app) subtitleOverlay() core.Node {
	onMobile := mobile.IsAvailable(client.cx)
	return core.View{
		PointerEvents: core.PointerEventsNone,
		StyleFunc: func() core.Style {
			bottom := core.Points(28)
			if onMobile {
				bottom = max(28, ui.TabBarInset(client.cx)+16)
			}
			if client.hudVisible.Get() && !client.focus.Get() {
				bottom += 108
			}
			return core.Style{
				Position:   core.Absolute,
				Left:       core.Pt(24),
				Right:      core.Pt(24),
				Bottom:     core.Pt(bottom),
				AlignItems: core.AlignCenter,
				Transition: core.Transition{Duration: 200 * time.Millisecond, Easing: core.EaseOut},
			}
		},
		Children: []core.Node{
			core.Dynamic(func(*core.Scope) core.Node {
				buf := client.engine.shown()
				if buf == nil || buf.kind != source.Video {
					return nil
				}
				lines := buf.video.cues()
				if len(lines) == 0 {
					return nil
				}
				return box(
					core.Style{
						Background:   core.RGBA(0x05080d, .72),
						Padding:      core.Symmetric(6, 14),
						CornerRadius: 10,
						BorderCurve:  core.BorderCurveContinuous,
						MaxWidth:     core.Pt(640),
					},
					core.Text{
						Content: strings.Join(lines, "\n"),
						Style: core.Style{
							FontSize:   16,
							FontWeight: core.FontWeightMedium,
							Color:      core.RGB(0xffffff),
							TextAlign:  core.TextAlignCenter,
							LineHeight: 22,
						},
					},
				)
			}),
		},
	}
}

// whisperBar draws an unobtrusive 3pt ambient progress hairline at the bottom edge when
// the floating playback deck auto-hides during video playback; hovering near it wakes the deck.
func (client *app) whisperBar() core.Node {
	colors := ui.ColorsOf(client.cx)
	onMobile := mobile.IsAvailable(client.cx)
	return core.Show{
		When: func() bool {
			_ = client.listRev.Get()
			_ = client.rowSig.Get()
			item := client.selected()
			return item.Kind == source.Video && !client.hudVisible.Get() && !client.focus.Get()
		},
		Then: func(*core.Scope) core.Node {
			return core.View{
				OnMouseEnter: func(core.MouseEvent) { client.setHUDHover(true) },
				StyleFunc: func() core.Style {
					bottom := core.Points(0)
					if onMobile {
						bottom = ui.TabBarInset(client.cx)
					}
					return core.Style{
						Position:       core.Absolute,
						Left:           core.Pt(0),
						Right:          core.Pt(0),
						Bottom:         core.Pt(bottom),
						Height:         core.Pt(22),
						JustifyContent: core.JustifyEnd,
						Padding:        core.Edges{Left: 18, Right: 18, Bottom: 6},
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Height:       core.Pt(3),
							CornerRadius: 2,
							Overflow:     core.Hidden,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: ui.Alpha(colors.Text(), 0.16)}
						},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									pct := float32(0)
									if buf := client.engine.shown(); buf != nil && buf.kind == source.Video {
										if d := buf.video.duration().Seconds(); d > 0 {
											pct = float32(min(100, max(0, buf.video.position().Seconds()*100/d)))
										}
									}
									return core.Style{
										Height:       core.Pct(100),
										Width:        core.Pct(pct),
										CornerRadius: 2,
										Background:   colors.Accent(),
									}
								},
							},
						},
					},
				},
			}
		},
	}
}

func (client *app) hudColor(tone hudTone) func() core.Color {
	colors := ui.ColorsOf(client.cx)
	switch tone {
	case hudAccent:
		return colors.Accent
	case hudMuted:
		return colors.Muted
	case hudRose:
		return func() core.Color { return roseColor(client.cx) }
	default:
		return colors.Text
	}
}

// centerOverlay shows native loading indicator or brief OSD feedback badge.
func (client *app) centerOverlay() core.Node {
	colors := ui.ColorsOf(client.cx)
	return core.View{
		PointerEvents: core.PointerEventsNone,
		Style:         layer().Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}),
		Children: []core.Node{
			core.Show{
				When: func() bool { return client.engine.loading.Get() && client.hudSig.Get().seq == 0 },
				Then: func(*core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Padding:        core.All(14),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						},
						StyleFunc: func() core.Style { return client.glassCapsuleStyle(20, false) },
						Children:  []core.Node{appSpinner(client.cx, "正在加载", false)},
					}
				},
			},
			core.Dynamic(func(*core.Scope) core.Node {
				badge := client.hudSig.Get()
				if badge.seq == 0 {
					return nil
				}
				var parts []core.Node
				if badge.icon != nil {
					parts = append(parts, ui.Icon(func() *core.SVG { return badge.icon }, 24, client.hudColor(badge.tone)))
				}
				if badge.label != "" {
					lbl := title(client.cx, badge.label, 13, colors.Text)
					lbl.Style.FontWeight = ui.Medium
					parts = append(parts, lbl)
				}
				return core.View{
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Padding:        core.Symmetric(11, 18),
						Gap:            8,
					},
					StyleFunc: func() core.Style { return client.glassCapsuleStyle(22, false) },
					Children:  parts,
				}
			}),
		},
	}
}

// emptyState renders the welcome card when no media is loaded or current filter is empty.
func (client *app) emptyState() core.Node {
	colors := ui.ColorsOf(client.cx)
	tints := ui.TintsOf(client.cx)
	return core.Dynamic(func(*core.Scope) core.Node {
		_ = client.listRev.Get()
		_ = client.rowSig.Get()
		if client.selected().ID != "" {
			return nil
		}
		filter := client.filterSig.Get()
		query := strings.TrimSpace(client.searchSig.Get())
		heading := "AcayFlower"
		sub := "拖入本地文件夹、视频或剧集目录，即刻开始浏览"
		if mobile.IsAvailable(client.cx) {
			sub = "从本地文件、系统相册、SMB 或剧集订阅导入媒体"
		}
		if client.store != nil && query != "" {
			heading = "未找到匹配项"
			sub = "没有文件名包含「" + query + "」的媒体"
		} else if client.store != nil && filter != "" {
			heading = "暂无" + filter + "内容"
			sub = "切换回「全部」继续浏览当前目录"
		} else if client.store != nil {
			heading = "当前目录为空"
			sub = "可以切换子文件夹或打开其他媒体源"
		}

		var actions []core.Node
		if client.store != nil && (filter != "" || query != "") {
			actions = append(actions, ui.Button{
				Text:    "显示全部媒体",
				Icon:    lucide.ListVideo,
				Variant: ui.ButtonPrimary,
				OnPress: func() {
					client.filterSig.Set("")
					client.searchSig.Set("")
					client.rebuild()
				},
			})
		} else if mobile.IsAvailable(client.cx) {
			actions = append(actions,
				ui.Button{Text: "打开媒体源", Icon: lucide.FolderOpen, Variant: ui.ButtonPrimary, OnPress: func() { client.show("sources") }},
				ui.Button{Text: "系统相册", Icon: lucide.Images, Variant: ui.ButtonSecondary, OnPress: client.album},
			)
		} else {
			actions = append(actions,
				ui.Button{Text: "打开本地文件夹", Icon: lucide.FolderOpen, Variant: ui.ButtonPrimary, OnPress: client.pickDirectory},
				ui.Button{Text: "更多来源", Icon: lucide.Plus, Variant: ui.ButtonSecondary, OnPress: func() { client.show("sources") }},
			)
		}

		badgeBox := core.View{
			Style: core.Style{
				Width:          core.Pt(56),
				Height:         core.Pt(56),
				CornerRadius:   18,
				BorderCurve:    core.BorderCurveContinuous,
				BorderWidth:    1,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			StyleFunc: func() core.Style {
				return core.Style{
					Background:  tints.Accent(),
					BorderColor: ui.Alpha(colors.Accent(), 0.28),
				}
			},
			Children: []core.Node{ui.Icon(lucide.Flower, 30, colors.Accent)},
		}

		subText := core.Text{
			Content:   sub,
			Style:     core.Style{FontSize: 13.5, TextAlign: core.TextAlignCenter, LineHeight: 20},
			StyleFunc: ui.Colored(colors.Muted),
		}

		card := core.View{
			Style: core.Style{
				AlignItems: core.AlignCenter,
				Padding:    core.Symmetric(28, 32),
				Gap:        12,
				MaxWidth:   core.Pt(380),
			},
			StyleFunc: func() core.Style { return client.glassPanelStyle(26) },
			Children: []core.Node{
				badgeBox,
				title(client.cx, heading, 22, colors.Text),
				subText,
				box(core.Style{Direction: core.Row, Gap: 10, Margin: core.Edges{Top: 6}}, actions...),
			},
		}
		return box(layer().Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24)}), card)
	})
}

// bottomDeck renders the floating Liquid Glass media transport HUD.
func (client *app) bottomDeck() core.Node {
	colors := ui.ColorsOf(client.cx)
	tints := ui.TintsOf(client.cx)
	onMobile := mobile.IsAvailable(client.cx)

	return core.Show{
		When: func() bool {
			_ = client.listRev.Get()
			_ = client.rowSig.Get()
			return client.selected().ID != "" && !client.focus.Get() && client.hudVisible.Get()
		},
		Then: func(*core.Scope) core.Node {
			return core.View{
				PointerEvents: core.PointerEventsBoxNone,
				StyleFunc: func() core.Style {
					bottom := core.Points(14)
					if onMobile {
						bottom = max(14, ui.TabBarInset(client.cx)+10)
					}
					return core.Style{
						Position:   core.Absolute,
						Left:       core.Pt(14),
						Right:      core.Pt(14),
						Bottom:     core.Pt(bottom),
						AlignItems: core.AlignCenter,
					}
				},
				Children: []core.Node{
					core.Dynamic(func(*core.Scope) core.Node {
						_ = client.listRev.Get()
						row := client.rowSig.Get()
						col := client.colSig.Get()
						item := client.selected()
						if item.ID == "" {
							return nil
						}
						eng := client.engine

						kindText := "视频"
						if item.Kind == source.Image {
							if len(client.groups[row]) > 1 {
								kindText = "图集"
							} else {
								kindText = "图片"
							}
						}
						kindPill := core.View{
							Style: core.Style{
								Padding:      core.Symmetric(3, 8),
								CornerRadius: 99,
							},
							StyleFunc: ui.Filled(tints.Accent),
							Children: []core.Node{
								core.Text{
									Content:   kindText,
									Style:     core.Style{FontSize: 11, FontWeight: ui.Medium, FontVariant: core.FontTabularNums},
									StyleFunc: ui.Colored(colors.Accent),
								},
							},
						}

						hwBadge := core.Show{
							When: func() bool {
								if item.Kind != source.Video {
									return false
								}
								buf := eng.shown()
								return buf != nil && buf.video.hardware() != ""
							},
							Then: func(*core.Scope) core.Node {
								return core.View{
									Style: core.Style{
										Padding:      core.Symmetric(3, 6),
										CornerRadius: 99,
									},
									StyleFunc: ui.Filled(tints.Accent),
									Children: []core.Node{
										core.Text{
											Content:   "GPU",
											Style:     core.Style{FontSize: 10, FontWeight: ui.Semibold},
											StyleFunc: ui.Colored(colors.Accent),
										},
									},
								}
							},
						}

						nameText := core.Text{
							Content:       item.Name,
							MaxLines:      1,
							EllipsizeMode: core.EllipsizeMiddle,
							Style:         core.Style{FontSize: 14, FontWeight: ui.Medium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
							StyleFunc:     ui.Colored(colors.Text),
						}

						indexBadge := core.Text{
							Content:   fmt.Sprintf("%d / %d", row+1, len(client.groups)),
							Style:     core.Style{FontSize: 12, FontVariant: core.FontTabularNums},
							StyleFunc: ui.Colored(colors.Muted),
						}

						favBtn := pillIcon(client.cx, "收藏  L / 双击", lucide.Heart,
							func() bool {
								_ = client.favRev.Get()
								return client.prefs.Favorites[client.key(item)]
							},
							func() core.Color {
								_ = client.favRev.Get()
								if client.prefs.Favorites[client.key(item)] {
									return roseColor(client.cx)
								}
								return colors.Text()
							},
							client.favorite,
						)

						topMeta := box(
							core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
							kindPill, hwBadge, nameText, indexBadge, favBtn,
						)

						nodes := []core.Node{topMeta}
						prevBtn := pillIcon(client.cx, "上一项  ↑", lucide.ChevronUp, nil, nil, func() { client.move(-1, 0) })
						nextBtn := pillIcon(client.cx, "下一项  ↓", lucide.ChevronDown, nil, nil, func() { client.move(1, 0) })

						if item.Kind == source.Image {
							batch := client.groups[row]
							if len(batch) > 1 {
								limit := min(7, len(batch))
								start := min(len(batch)-limit, max(0, col-limit/2))
								var thumbs []core.Node
								for i := start; i < start+limit; i++ {
									idx := i
									photo := batch[idx]
									var thumb core.Node
									if filepath.IsAbs(photo.URI) {
										thumb = core.Image{
											Source:     core.ImageSource{URI: photo.URI},
											ResizeMode: core.Cover,
											MaxPixels:  144,
											Style:      core.Style{Width: core.Pt(40), Height: core.Pt(44), CornerRadius: 7, BorderCurve: core.BorderCurveContinuous},
										}
									} else {
										thumb = title(client.cx, fmt.Sprint(idx+1), 12, colors.Text)
									}
									thumbs = append(thumbs, core.View{
										Style: core.Style{
											Padding:        core.All(2),
											CornerRadius:   9,
											BorderCurve:    core.BorderCurveContinuous,
											Width:          core.Pt(46),
											Height:         core.Pt(50),
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
										},
										StyleFunc: func() core.Style {
											if idx == col {
												return core.Style{Background: colors.Accent()}
											}
											return core.Style{Background: ui.Alpha(colors.Text(), 0.08)}
										},
										Children: []core.Node{thumb},
										OnPress:  func(core.PressEvent) { client.move(0, idx-col) },
									})
								}
								nodes = append(nodes, box(core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, Gap: 6}, thumbs...))
							}
							strip := box(
								core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
								pillIcon(client.cx, "上一张  ←", lucide.ChevronLeft, nil, nil, func() { client.move(0, -1) }),
								core.Text{
									Content:   fmt.Sprintf("%d / %d", col+1, len(batch)),
									Style:     core.Style{FontSize: 12.5, FontWeight: ui.Medium, FontVariant: core.FontTabularNums, Padding: core.Symmetric(0, 6)},
									StyleFunc: ui.Colored(colors.Accent),
								},
								pillIcon(client.cx, "下一张  →", lucide.ChevronRight, nil, nil, func() { client.move(0, 1) }),
								box(fill),
								prevBtn,
								nextBtn,
							)
							nodes = append(nodes, strip)
						} else {
							nodes = append(nodes, core.Dynamic(func(*core.Scope) core.Node {
								buf := eng.shown()
								if buf == nil || buf.key != eng.target || buf.kind != source.Video {
									return box(
										core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										pillIcon(client.cx, "重试  Enter", lucide.RefreshCw, nil, nil, client.play),
										box(fill),
										prevBtn,
										nextBtn,
									)
								}
								media := buf.video
								var lastSeek time.Time
								slider := appSlider(
									client.cx,
									"播放进度",
									func() float64 { return media.position().Seconds() },
									nil,
									func() float64 { return max(0.01, media.duration().Seconds()) },
									func(value float64) {
										client.wakeHUD()
										now := time.Now()
										if now.Sub(lastSeek) < 28*time.Millisecond {
											return
										}
										lastSeek = now
										media.seek(time.Duration(value*float64(time.Second)), false)
									},
									false,
									core.Style{Width: core.Pct(100)},
								)

								playBtn := pillIcon(client.cx, "播放 / 暂停  Space", func() *core.SVG {
									if eng.paused.Get() || media.ended() {
										return lucide.Play()
									}
									return lucide.Pause()
								}, nil, nil, func() { client.command("space") })

								clock := core.Text{
									MaxLines:  1,
									Style:     core.Style{FontSize: 12.5, FontVariant: core.FontTabularNums},
									StyleFunc: ui.Colored(colors.Muted),
									ContentFunc: func() string {
										return stamp(media.position()) + " / " + stamp(media.duration())
									},
								}

								muteBtn := pillIcon(client.cx, "静音  M", func() *core.SVG {
									if eng.muted.Get() || eng.volume.Get() == 0 {
										return lucide.VolumeX()
									}
									if eng.volume.Get() < 0.5 {
										return lucide.Volume1()
									}
									return lucide.Volume2()
								}, eng.muted.Get, nil, func() { client.command("m") })

								volSlider := core.Show{
									When: func() bool { return !client.compact.Get() && client.cx.Env().Window().Width >= 980 },
									Then: func(*core.Scope) core.Node {
										return box(
											core.Style{Width: core.Pt(74), Margin: core.Edges{Right: 4}},
											appSlider(
												client.cx,
												"音量",
												func() float64 {
													if eng.muted.Get() {
														return 0
													}
													return eng.volume.Get()
												},
												nil,
												func() float64 { return 1 },
												client.setVolume,
												true,
												core.Style{Width: core.Pct(100)},
											),
										)
									},
								}

								rateButton := core.View{
									Style: core.Style{
										Height:         core.Pt(28),
										Padding:        core.Symmetric(0, 9),
										CornerRadius:   14,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									},
									StyleFunc: func() core.Style {
										return hoverStyle(client.cx).Merge(core.Style{
											Background: ui.Alpha(colors.Text(), 0.08),
										})
									},
									OnPress: func(core.PressEvent) { client.command("v") },
									Children: []core.Node{
										core.Text{
											Style:     core.Style{FontSize: 12, FontWeight: ui.Medium, FontVariant: core.FontTabularNums},
											StyleFunc: ui.Colored(colors.Text),
											ContentFunc: func() string {
												return fmt.Sprintf("%.2g×", eng.rate.Get())
											},
										},
									},
								}
								var ratePill core.Node = rateButton
								if client.cx.Env().Desktop() {
									ratePill = ui.Tooltip{Text: "播放速度  V（长按画面可临时 2×）", Trigger: rateButton}
								}

								loopBtn := pillIcon(client.cx, "单条循环 / 自动连播  R", func() *core.SVG {
									if eng.loop.Get() {
										return lucide.Repeat1()
									}
									return lucide.Repeat()
								}, eng.loop.Get, nil, func() { client.command("r") })

								moreBtn := pillIcon(client.cx, "字幕、音轨、画质与定时", lucide.Ellipsis, nil, nil, func() {
									client.show("sort")
								})

								bar := box(
									core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
									playBtn, clock, box(fill), muteBtn, volSlider, ratePill, loopBtn, moreBtn, prevBtn, nextBtn,
								)
								return box(core.Style{Gap: 4}, slider, bar)
							}))
						}

						return core.View{
							Style: core.Style{
								Width:    core.Pct(100),
								MaxWidth: core.Pt(660),
								Padding:  core.Symmetric(11, 14),
								Gap:      7,
							},
							StyleFunc:     func() core.Style { return client.glassCapsuleStyle(22, true) },
							PointerEvents: core.PointerEventsAuto,
							OnMouseEnter:  func(core.MouseEvent) { client.setHUDHover(true) },
							OnMouseLeave:  func(core.MouseEvent) { client.setHUDHover(false) },
							Children:      nodes,
						}
					}),
				},
			}
		},
	}
}

func stamp(value time.Duration) string {
	if value < 0 {
		value = 0
	}
	total := int(value.Seconds())
	hours := total / 3600
	mins := (total % 3600) / 60
	secs := total % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, mins, secs)
	}
	return fmt.Sprintf("%02d:%02d", mins, secs)
}

// queueInspector renders the macOS 26 Tahoe floating Liquid Glass right inspector.
func (client *app) queueInspector() core.Node {
	colors := ui.ColorsOf(client.cx)
	header := core.View{
		StyleFunc: func() core.Style {
			headerH, _, _, tbRight := client.headerMetrics()
			rightPad := core.Points(4)
			if tbRight > 0 {
				rightPad = max(4, tbRight-10+4)
			}
			return core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Height:     core.Pt(headerH),
				Padding:    core.Edges{Left: 10, Right: rightPad},
				Gap:        6,
			}
		},
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Children: []core.Node{
			title(client.cx, "播放队列", 14.5, colors.Text),
			core.Text{
				Style:     core.Style{FontSize: 12, FontVariant: core.FontTabularNums},
				StyleFunc: ui.Colored(colors.Muted),
				ContentFunc: func() string {
					_ = client.listRev.Get()
					return fmt.Sprint(len(client.groups))
				},
			},
			box(fill),
			pillIcon(client.cx, "排序与分组  S", lucide.ListFilter, nil, colors.Muted, func() { client.show("sort") }),
			pillIcon(client.cx, "收起队列  Q", lucide.PanelRight, nil, colors.Muted, client.toggleQueue),
		},
	}

	searchBox := box(
		core.Style{Padding: core.Edges{Top: 6, Bottom: 2, Left: 6, Right: 6}},
		ui.Input{
			Placeholder: "筛选当前列表…",
			Value:       client.searchSig.Get,
			OnChange: func(v string) {
				client.searchSig.Set(v)
				client.rebuild()
			},
			Style: core.Style{
				Height:       core.Pt(30),
				CornerRadius: 10,
			},
		},
	)

	return core.View{
		Style: core.Style{
			Width:    core.Pt(272),
			Margin:   core.Edges{Top: 8, Right: 8, Bottom: 8},
			Padding:  core.Edges{Top: 0, Bottom: 8, Left: 4, Right: 4},
			Gap:      4,
			Overflow: core.Hidden,
		},
		StyleFunc: func() core.Style { return client.glassPanelStyle(20) },
		Children:  []core.Node{header, searchBox, client.virtualQueueList(&client.queueRef)},
	}
}

// virtualQueueList uses NSGo's native cell-recycling core.List for O(1) memory and 120fps scrolling on 10,000+ items.
func (client *app) virtualQueueList(ref *core.Ref) core.Node {
	colors := ui.ColorsOf(client.cx)
	tints := ui.TintsOf(client.cx)
	onMobile := mobile.IsAvailable(client.cx)
	return core.List{
		Ref:           ref,
		Style:         fill,
		StyleFunc: func() core.Style {
			bottom := core.Points(4)
			if onMobile {
				bottom = 12 + ui.TabBarInset(client.cx)
			}
			return core.Style{Padding: core.Edges{Top: 4, Left: 4, Right: 4, Bottom: bottom}}
		},
		EstimatedSize: 60,
		Gap:           4,
		MaxCells:      48,
		Count: func() int {
			_ = client.listRev.Get()
			return len(client.groups)
		},
		Key: func(i int) any {
			_ = client.listRev.Get()
			if i < 0 || i >= len(client.groups) {
				return i
			}
			return client.groups[i][0].ID
		},
		Empty: box(
			core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
			title(client.cx, "没有匹配项目", 13, colors.Muted),
		),
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			getBatch := func() group {
				_ = client.listRev.Get()
				idx := row.Index()
				if idx < 0 || idx >= len(client.groups) {
					return nil
				}
				return client.groups[idx]
			}
			isActive := func() bool {
				return client.rowSig.Get() == row.Index()
			}

			thumbNode := core.View{
				Style: core.Style{
					Width:          core.Pt(56),
					Height:         core.Pt(44),
					CornerRadius:   8,
					BorderCurve:    core.BorderCurveContinuous,
					Overflow:       core.Hidden,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: ui.Filled(colors.Raised),
				Children: []core.Node{
					core.Image{
						Style:      layer(),
						ResizeMode: core.Cover,
						MaxPixels:  144,
						SourceFunc: func() core.ImageSource {
							batch := getBatch()
							if len(batch) == 0 {
								return core.ImageSource{}
							}
							cover := batch[0]
							if cover.Kind == source.Image && filepath.IsAbs(cover.URI) {
								return core.ImageSource{URI: cover.URI}
							}
							if cover.Kind == source.Video && filepath.IsAbs(cover.URI) && client.cx.Env().Desktop() {
								return client.thumbs.Get(cover.URI).Get()
							}
							return core.ImageSource{}
						},
					},
					core.Show{
						When: func() bool {
							batch := getBatch()
							if len(batch) == 0 {
								return false
							}
							return batch[0].Kind == source.Video
						},
						Then: func(*core.Scope) core.Node {
							return box(
								core.Style{
									Position:     core.Absolute,
									Right:        core.Pt(3),
									Bottom:       core.Pt(3),
									Padding:      core.All(2),
									CornerRadius: 5,
									Background:   core.RGBA(0x060a10, .68),
								},
								glyph(lucide.Film(), 10, core.RGB(0xffffff)),
							)
						},
					},
				},
			}

			nameText := core.Text{
				MaxLines:      1,
				EllipsizeMode: core.EllipsizeMiddle,
				StyleFunc: func() core.Style {
					c := colors.Text()
					w := ui.Regular
					if isActive() {
						c = colors.Accent()
						w = ui.Medium
					}
					return core.Style{FontSize: 13, Color: c, FontWeight: w}
				},
				ContentFunc: func() string {
					batch := getBatch()
					if len(batch) == 0 {
						return ""
					}
					return batch[0].Name
				},
			}

			subText := core.Text{
				MaxLines:  1,
				Style:     core.Style{FontSize: 11, FontVariant: core.FontTabularNums},
				StyleFunc: ui.Colored(colors.Muted),
				ContentFunc: func() string {
					batch := getBatch()
					if len(batch) == 0 {
						return ""
					}
					cover := batch[0]
					if cover.Kind == source.Image {
						if len(batch) > 1 {
							return fmt.Sprintf("图集 · %d 张", len(batch))
						}
						return "图片"
					}
					if cover.Size > 0 {
						return fmt.Sprintf("视频 · %s", formatBytes(cover.Size))
					}
					return "视频"
				},
			}

			favDot := core.Show{
				When: func() bool {
					_ = client.favRev.Get()
					batch := getBatch()
					if len(batch) == 0 {
						return false
					}
					return client.prefs.Favorites[client.key(batch[0])]
				},
				Then: func(*core.Scope) core.Node {
					return ui.Icon(lucide.Heart, 12, func() core.Color { return roseColor(client.cx) })
				},
			}

			return core.View{
				Style: core.Style{
					MinHeight:    core.Pt(56),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Padding:      core.Symmetric(6, 8),
					Gap:          10,
					CornerRadius: 12,
					BorderCurve:  core.BorderCurveContinuous,
				},
				StyleFunc: func() core.Style {
					s := hoverStyle(client.cx)
					if isActive() {
						s.Background = tints.Accent()
						s.BorderColor = ui.Alpha(colors.Accent(), 0.28)
						s.BorderWidth = 1
					}
					return s
				},
				OnPress: func(core.PressEvent) {
					client.jumpTo(row.Index(), 0)
				},
				OnContextMenu: func(event core.ContextMenuEvent) {
					batch := getBatch()
					if len(batch) > 0 {
						client.openItemContextMenu(batch[0], row.Index(), event.PagePosition)
					}
				},
				Children: []core.Node{
					thumbNode,
					box(fill.Merge(core.Style{Gap: 3}), nameText, subText),
					favDot,
				},
			}
		},
	}
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// dialogs renders adaptive native ui.Dialog modals (centered glass modal on desktop, native-proportioned bottom sheet on mobile).
func (client *app) dialogs() core.Node {
	colors := ui.ColorsOf(client.cx)
	return ui.Dialog{
		Open: func() bool { return client.panelSig.Get() != "" },
		OnOpenChange: func(open bool, _ nsbase.Reason) {
			if !open {
				client.show("")
			}
		},
		TitleFunc: func() string {
			labels := map[string]string{
				"sources": "媒体源",
				"folders": "文件夹",
				"smb":     "连接 SMB 服务器",
				"drama":   "短剧目录订阅",
				"help":    "键盘与手势指南",
				"queue":   "播放队列",
				"sort":    "播放与文件夹设置",
			}
			return labels[client.panelSig.Get()]
		},
		Trailing: []core.Node{
			pillIcon(client.cx, "关闭  Esc", lucide.X, nil, colors.Muted, func() { client.show("") }),
		},
		StyleFunc: func() core.Style {
			if client.compact.Get() {
				return core.Style{}
			}
			return client.glassPanelStyle(24).Merge(core.Style{
				MaxWidth: core.Pt(476),
			})
		},
		Children: []core.Node{
			core.Dynamic(func(*core.Scope) core.Node {
				switch client.panelSig.Get() {
				case "sort":
					return client.sortDialogBody()
				case "sources":
					return client.sourcesDialogBody()
				case "folders":
					return client.foldersDialogBody()
				case "smb":
					return client.smbDialogBody()
				case "drama":
					return client.dramaDialogBody()
				case "help":
					return client.helpDialogBody()
				case "queue":
					return box(
						core.Style{Height: core.Pt(420), Gap: 8},
						ui.Input{
							Placeholder: "筛选当前列表…",
							Value:       client.searchSig.Get,
							OnChange: func(v string) {
								client.searchSig.Set(v)
								client.rebuild()
							},
						},
						client.virtualQueueList(nil),
					)
				default:
					return nil
				}
			}),
		},
	}
}

func (client *app) sortDialogBody() core.Node {
	var sections []core.Node

	if client.store != nil {
		prefSig := core.NewSignal(client.cx, client.pref())
		commit := func(next rule, rescan bool) {
			next.Last = ""
			client.prefs.Folders[client.directoryKey()] = next
			prefSig.Set(next)
			client.persist()
			if rescan {
				client.scan(client.store, client.dir)
				return
			}
			client.rebuild()
			if next.Order == 3 {
				client.ensureEXIFTaken()
			}
		}

		var orderOpts []ui.Option[int]
		for i, name := range orders {
			orderOpts = append(orderOpts, ui.Option[int]{Value: i, Label: name})
		}

		sections = append(sections, ui.FormSection{
			Title: "目录排序 · " + client.folderName(),
			Children: []core.Node{
				ui.FormRow{
					Title: "排序依据",
					Control: ui.Select[int]{
						Options: orderOpts,
						Value:   func() int { return prefSig.Get().Order },
						OnChange: func(v int) {
							p := prefSig.GetUntracked()
							p.Order = v
							if v == 5 {
								client.seed = maphash.MakeSeed()
							}
							commit(p, false)
						},
						Style: core.Style{Width: core.Pt(148)},
					},
				},
				ui.FormRow{
					Title: "顺序方向",
					Control: appSegmented(client.cx, "顺序方向", []ui.Option[bool]{
						{Value: false, Label: "升序"},
						{Value: true, Label: "降序"},
					}, func() bool { return prefSig.Get().Descending }, func(desc bool) {
						p := prefSig.GetUntracked()
						p.Descending = desc
						commit(p, false)
					}, false, true),
				},
				ui.FormRow{
					Title:  "连续图片合并成组",
					Detail: "左右翻看相邻照片",
					Control: ui.Switch{
						Label:   "连续图片合并成组",
						Checked: func() bool { return !prefSig.Get().Separate },
						OnChange: func(on bool) {
							p := prefSig.GetUntracked()
							p.Separate = !on
							commit(p, false)
						},
					},
				},
				ui.FormRow{
					Title:  "包含子文件夹",
					Detail: "递归扫描下级目录",
					Control: ui.Switch{
						Label:   "包含子文件夹",
						Checked: func() bool { return prefSig.Get().Recursive },
						OnChange: func(on bool) {
							p := prefSig.GetUntracked()
							p.Recursive = on
							commit(p, true)
						},
					},
				},
			},
		})
	}

	sleepChoice := core.NewSignal(client.cx, 0)
	if client.sleepAfterItem {
		sleepChoice.Set(-1)
	}

	sections = append(sections, ui.FormSection{
		Title: "播放体验与画质",
		Children: []core.Node{
			ui.FormRow{
				Title:  "悬浮自动隐藏控制条",
				Detail: "播放视频 2.6 秒无操作后淡出，悬停即现",
				Control: ui.Switch{
					Label:    "悬浮自动隐藏控制条",
					Checked:  client.autoHide.Get,
					OnChange: client.setAutoHide,
				},
			},
			ui.FormRow{
				Title: "单条循环播放",
				Control: ui.Switch{
					Label:   "单条循环播放",
					Checked: client.engine.loop.Get,
					OnChange: func(on bool) {
						client.engine.loop.Set(on)
						client.engine.apply()
						client.prefs.Loop = boolPtr(on)
						client.persist()
					},
				},
			},
			ui.FormRow{
				Title:  "充满画布 (Cover)",
				Detail: "也支持双指捏合实时切换",
				Control: ui.Switch{
					Label:   "充满画布",
					Checked: client.engine.fitCover.Get,
					OnChange: func(on bool) {
						client.engine.fitCover.Set(on)
						client.prefs.FitCover = on
						client.persist()
					},
				},
			},
			ui.FormRow{
				Title: "GPU 画质增强",
				Control: appSegmented(client.cx, "GPU 画质增强", []ui.Option[int]{
					{Value: 0, Label: "关闭"},
					{Value: 1, Label: "标准"},
					{Value: 2, Label: "鲜明"},
				}, client.engine.enhance.Get, client.setEnhance, false, true),
			},
			ui.FormRow{
				Title: "定时关闭",
				Control: ui.Select[int]{
					Value: sleepChoice.Get,
					OnChange: func(v int) {
						sleepChoice.Set(v)
						if v == -1 {
							client.setSleepTimer(0, true)
						} else {
							client.setSleepTimer(v, false)
						}
					},
					Options: []ui.Option[int]{
						{Value: 0, Label: "关闭"},
						{Value: -1, Label: "播完当前视频"},
						{Value: 15, Label: "15 分钟"},
						{Value: 30, Label: "30 分钟"},
						{Value: 60, Label: "60 分钟"},
					},
					Style: core.Style{Width: core.Pt(148)},
				},
			},
		},
	})

	if cur := client.engine.shownUntracked(); cur != nil && cur.kind == source.Video {
		audioTracks, subTracks := cur.video.tracks()
		var trackRows []core.Node
		if len(audioTracks) > 0 {
			var opts []ui.Option[int]
			for _, tr := range audioTracks {
				opts = append(opts, ui.Option[int]{Value: tr.ID, Label: tr.Label})
			}
			trackRows = append(trackRows, ui.FormRow{
				Title: "音轨",
				Control: ui.Select[int]{
					Options: opts,
					Value:   cur.video.audioTrack,
					OnChange: func(id int) {
						if err := cur.video.selectAudio(id); err != nil {
							client.toast(ui.ToastError, "切换音轨失败", err.Error())
						}
					},
					Style: core.Style{Width: core.Pt(164)},
				},
			})
		}
		subOpts := []ui.Option[int]{{Value: -1, Label: "关闭字幕"}}
		for _, tr := range subTracks {
			subOpts = append(subOpts, ui.Option[int]{Value: tr.ID, Label: tr.Label})
		}
		trackRows = append(trackRows,
			ui.FormRow{
				Title: "字幕轨",
				Control: ui.Select[int]{
					Options: subOpts,
					Value:   cur.video.subtitleTrack,
					OnChange: func(id int) {
						if err := cur.video.selectSubtitle(id); err != nil {
							client.toast(ui.ToastError, "切换字幕失败", err.Error())
						}
					},
					Style: core.Style{Width: core.Pt(164)},
				},
			},
			ui.FormRow{
				Icon:    lucide.FolderOpen,
				Title:   "载入外挂字幕 (.srt / .vtt / .ass)",
				Variant: ui.FormRowAccent,
				OnPress: client.pickSubtitle,
			},
		)
		sections = append(sections, ui.FormSection{Title: "音轨与字幕", Children: trackRows})
	}

	if mobile.IsAvailable(client.cx) {
		return core.View{Style: core.Style{Gap: 14}, Children: sections}
	}
	return core.Scroll{
		Style:    core.Style{MaxHeight: core.Pt(500), Gap: 14},
		Children: sections,
	}
}

func (client *app) sourcesPageSections() core.Node {
	return core.Dynamic(func(*core.Scope) core.Node {
		_ = client.sourceRev.Get()
		addRows := []core.Node{
			ui.FormRow{Icon: lucide.FolderOpen, Title: "打开本地文件夹", OnPress: client.pickDirectory},
			ui.FormRow{Icon: lucide.Film, Title: "选择视频和图片", OnPress: func() { client.pickFiles(false) }},
			ui.FormRow{Icon: lucide.Images, Title: "系统相册 · 选择照片", OnPress: client.album},
			ui.FormRow{Icon: lucide.HardDrive, Title: "连接 SMB 服务器", OnPress: func() { client.show("smb") }},
			ui.FormRow{Icon: lucide.Clapperboard, Title: "短剧目录订阅与导入", OnPress: func() { client.show("drama") }},
		}

		sections := []core.Node{ui.FormSection{Title: "添加来源", Children: addRows}}

		if client.store != nil {
			var browseRows []core.Node
			if client.dir != "." {
				browseRows = append(browseRows, ui.FormRow{
					Icon:  lucide.ArrowLeft,
					Title: "返回上一级 · " + path.Base(path.Dir(client.dir)),
					OnPress: func() {
						client.scan(client.store, path.Dir(client.dir))
					},
				})
			}
			for _, folder := range client.folders {
				f := folder
				browseRows = append(browseRows, ui.FormRow{
					Icon:  lucide.Folder,
					Title: f.Name,
					OnPress: func() {
						client.scan(client.store, f.ID)
					},
				})
			}
			if len(browseRows) > 0 {
				sections = append(sections, ui.FormSection{Title: "子目录 · " + client.folderName(), Children: browseRows})
			}
		}

		if len(client.sources) > 0 || len(client.prefs.Local) > 0 {
			var openRows []core.Node
			for _, store := range client.sources {
				s := store
				detail := ""
				if client.store == s {
					detail = "当前活动"
				}
				openRows = append(openRows, ui.FormRow{
					Icon:   lucide.Folder,
					Title:  s.Title(),
					Detail: detail,
					OnPress: func() {
						client.scan(s, ".")
					},
				})
			}
			for _, name := range client.prefs.Local {
				p := name
				openRows = append(openRows, ui.FormRow{
					Icon:   lucide.Clock,
					Title:  filepath.Base(p),
					Detail: p,
					OnPress: func() {
						client.openPath(p)
					},
				})
			}
			sections = append(sections, ui.FormSection{Title: "已打开与最近", Children: openRows})
		}

		return core.View{Style: core.Style{Gap: 14}, Children: sections}
	})
}

func (client *app) sourcesDialogBody() core.Node {
	return core.Scroll{
		Style:    core.Style{MaxHeight: core.Pt(460), Gap: 12},
		Children: []core.Node{client.sourcesPageSections()},
	}
}

func (client *app) foldersDialogBody() core.Node {
	var rows []core.Node
	rows = append(rows,
		ui.FormRow{Icon: lucide.RefreshCw, Title: "刷新当前目录", OnPress: func() { client.scan(client.store, client.dir) }},
		ui.FormRow{Icon: lucide.HardDrive, Title: "切换媒体源", OnPress: func() { client.show("sources") }},
	)
	var dirRows []core.Node
	if client.dir != "." {
		dirRows = append(dirRows, ui.FormRow{
			Icon:  lucide.ArrowLeft,
			Title: "返回上一级",
			OnPress: func() {
				client.scan(client.store, path.Dir(client.dir))
			},
		})
	}
	for _, folder := range client.folders {
		f := folder
		dirRows = append(dirRows, ui.FormRow{
			Icon:  lucide.Folder,
			Title: f.Name,
			OnPress: func() {
				client.scan(client.store, f.ID)
			},
		})
	}
	sections := []core.Node{ui.FormSection{Children: rows}}
	if len(dirRows) > 0 {
		sections = append(sections, ui.FormSection{Title: "子目录", Children: dirRows})
	}
	if mobile.IsAvailable(client.cx) {
		return core.View{Style: core.Style{Gap: 12}, Children: sections}
	}
	return core.Scroll{
		Style:    core.Style{MaxHeight: core.Pt(440), Gap: 12},
		Children: sections,
	}
}

func (client *app) smbDialogBody() core.Node {
	fields := []string{"主机或主机:端口", "共享名称 / 子目录", "用户名", "密码", "域（可选）"}
	var inputs []core.Node
	for i, label := range fields {
		idx := i
		inputs = append(inputs, ui.Input{
			Placeholder:  label,
			DefaultValue: client.form[idx],
			Masked:       idx == 3,
			OnChange:     func(v string) { client.form[idx] = v },
			Style:        core.Style{Height: core.Pt(38)},
		})
	}
	return box(
		core.Style{Gap: 10},
		append(inputs,
			ui.Button{
				Text:    "连接 SMB",
				Icon:    lucide.HardDrive,
				Variant: ui.ButtonPrimary,
				Style:   core.Style{Width: core.Pct(100), Margin: core.Edges{Top: 4}},
				OnPress: func() {
					values := client.form
					client.form[3] = ""
					client.connect(func(ctx context.Context) (source.Source, error) {
						return source.Connect(ctx, source.SMBOptions{
							Address:  values[0],
							Share:    values[1],
							User:     values[2],
							Password: values[3],
							Domain:   values[4],
						})
					})
				},
			},
		)...,
	)
}

func (client *app) dramaDialogBody() core.Node {
	providers := source.Providers()
	provSig := core.NewSignal(client.cx, client.provider)
	var opts []ui.Option[int]
	for i, p := range providers {
		opts = append(opts, ui.Option[int]{Value: i, Label: p.Name})
	}
	return box(
		core.Style{Gap: 12},
		core.Show{
			When: func() bool { return len(providers) > 1 },
			Then: func(*core.Scope) core.Node {
				return ui.Select[int]{
					Options: opts,
					Value:   provSig.Get,
					OnChange: func(v int) {
						client.provider = v
						client.subscription = ""
						provSig.Set(v)
					},
					Style: core.Style{Width: core.Pct(100)},
				}
			},
		},
		ui.Input{
			Placeholder:  providers[provSig.Get()].Prompt,
			DefaultValue: client.subscription,
			OnChange:     func(v string) { client.subscription = v },
			Style:        core.Style{Height: core.Pt(38)},
		},
		box(
			core.Style{Direction: core.Row, Gap: 8},
			ui.Button{
				Text:    "载入订阅",
				Icon:    lucide.Clapperboard,
				Variant: ui.ButtonPrimary,
				Flex:    1,
				OnPress: func() {
					p := providers[provSig.GetUntracked()]
					address := strings.TrimSpace(client.subscription)
					client.connect(func(ctx context.Context) (source.Source, error) {
						return p.Open(ctx, address)
					})
				},
			},
			ui.Button{
				Text:    "导入本地 JSON",
				Icon:    lucide.FolderOpen,
				Variant: ui.ButtonSecondary,
				OnPress: func() { client.pickFiles(true) },
			},
		),
	)
}

func (client *app) helpDialogBody() core.Node {
	colors := ui.ColorsOf(client.cx)
	shortcuts := [][2]string{
		{"↑ / ↓ / 滚轮 / 上下滑", "切换视频与图片组"},
		{"← / → / 左右滑", "图片组内左右翻页"},
		{"空格 / 单击", "播放或暂停（静置自动隐藏控制条）"},
		{"长按画面", "临时 2× 倍速快进，松手恢复"},
		{"双击左/中/右", "快退 5s / 点赞收藏 / 快进 5s"},
		{"双指捏合 / C", "切换充满画布 / 完整画面"},
		{"J / K  与  , / .", "进退 5 秒  /  逐帧步进"},
		{"M / V / R", "静音 / 倍速记忆 / 循环或连播"},
		{"B / Q / F / G", "边栏 / 播放队列 / 沉浸模式 / 瀑布流网格"},
		{"O / S / H", "打开目录 / 播放与字幕设置 / 指南"},
		{"右键画面", "音轨、字幕、画质增强、定时关闭与复制文件"},
	}
	var rows []core.Node
	for _, pair := range shortcuts {
		keycap := core.View{
			Style: core.Style{
				Padding:      core.Symmetric(3, 8),
				CornerRadius: 7,
				BorderWidth:  1,
			},
			StyleFunc: func() core.Style {
				return core.Style{
					Background:  colors.Raised(),
					BorderColor: colors.Border(),
				}
			},
			Children: []core.Node{
				ui.Text(pair[0], 11.5, ui.Medium, colors.Accent),
			},
		}
		rows = append(rows, ui.FormRow{Title: pair[1], Control: keycap})
	}
	if mobile.IsAvailable(client.cx) {
		return ui.FormSection{Children: rows}
	}
	return core.Scroll{
		Style:    core.Style{MaxHeight: core.Pt(460)},
		Children: []core.Node{ui.FormSection{Children: rows}},
	}
}
