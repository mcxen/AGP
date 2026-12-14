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

func railIcon(cx *core.Scope, tip string, icon func() *core.SVG, active bool, press func()) core.Node {
	colors := ui.ColorsOf(cx)
	tints := ui.TintsOf(cx)
	fg := colors.Muted
	if active {
		fg = colors.Accent
	}
	var children []core.Node
	if active {
		children = append(children, core.View{
			PointerEvents: core.PointerEventsNone,
			Style: core.Style{
				Position:     core.Absolute,
				Left:         core.Pt(-8),
				Top:          core.Pt(10),
				Width:        core.Pt(3.5),
				Height:       core.Pt(20),
				CornerRadius: 2,
			},
			StyleFunc: ui.Filled(colors.Accent),
		})
	}
	children = append(children, ui.Icon(icon, 19, fg))

	btn := core.View{
		Label:   tip,
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		Style: core.Style{
			Width:          core.Pt(40),
			Height:         core.Pt(40),
			CornerRadius:   12,
			BorderCurve:    core.BorderCurveContinuous,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		StyleFunc: func() core.Style {
			s := hoverStyle(cx)
			if active {
				s.Background = tints.Accent()
			}
			return s
		},
		Children: children,
		OnPress:  func(core.PressEvent) { press() },
	}
	if tip == "" || !cx.Env().Desktop() {
		return btn
	}
	return ui.Tooltip{Text: tip, Trigger: btn}
}

// feedCardRect computes the centered desktop media card geometry, adapting automatically
// between classic 9:16 vertical feed cards and 16:9 widescreen cinema canvases.
func feedCardRect(stage core.Size, aspect float64, focused bool) (w, h core.Points, landscape bool) {
	landscape = aspect > 1.08
	if focused || stage.Width <= 0 || stage.Height <= 0 {
		return stage.Width, stage.Height, landscape
	}
	const (
		topPad       core.Points = 54
		bottomPad    core.Points = 20
		sidePad      core.Points = 20
		stepperSpace core.Points = 52
	)
	availW := max(core.Points(220), stage.Width-sidePad*2-stepperSpace)
	availH := max(core.Points(240), stage.Height-topPad-bottomPad)

	if landscape {
		r := max(1.30, min(2.35, aspect))
		w = availW
		h = w / core.Points(r)
		if h > availH {
			h = availH
			w = h * core.Points(r)
		}
		return w, h, true
	}

	r := 9.0 / 16.0
	if aspect > 0 {
		r = max(0.50, min(0.95, aspect))
	}
	h = availH
	w = h * core.Points(r)
	if w > availW {
		w = availW
		h = w / core.Points(r)
	}
	return w, h, false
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
			ui.IconOf(icon, 16, func() core.Color {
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

func (client *app) headerMetrics() (headerH, topBarTop, trafficLeft, trafficRight core.Points) {
	tb := desktop.TitleBar(client.cx)
	const barH core.Points = 36
	if tb.Top > 0 {
		headerH = tb.Top
		topBarTop = max(6, (tb.Top-barH)/2)
	} else {
		headerH = 48
		topBarTop = 8
	}
	return headerH, topBarTop, tb.Left, tb.Right
}

// feedStage renders the adaptive TikTok media canvas (9:16 vertical feed card,
// 16:9 widescreen cinema canvas, or full-bleed mobile/immersive surface), gesture layer,
// pure-icon action rail, minimal caption, N-line photo progress bars / hairline video scrubber.
func (client *app) feedStage(stageSize *core.Signal[core.Size]) core.Node {
	onMobile := mobile.IsAvailable(client.cx)
	cardSize := stageSize
	if !onMobile {
		cardSize = core.NewSignal(client.cx, core.Size{})
	}

	feedLayers := client.engine.surfaces(cardSize)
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
			client.handleStagePress(event, cardSize.GetUntracked().Width)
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

	cardChildren := append(
		feedLayers,
		client.fadeScrim(false),
		client.pauseGlyph(),
		client.subtitleOverlay(),
		client.boostBanner(),
		client.whisperBar(),
		client.tiktokActionRail(),
		client.tiktokCaptionOverlay(),
		client.tiktokBottomBar(),
	)

	if onMobile {
		cardChildren = append(cardChildren, client.mobileLandscapeRotateBtn(stageSize))
		return core.View{
			StyleFunc: func() core.Style {
				s := layer()
				s.Background = core.RGB(0x060608)
				return s
			},
			Children: cardChildren,
		}
	}

	mediaCard := core.View{
		TestID: "media-card",
		OnLayout: func(bounds core.Bounds) {
			cardSize.Set(bounds.Size)
		},
		StyleFunc: func() core.Style {
			_ = client.listRev.Get()
			_ = client.rowSig.Get()
			focused := client.focus.Get()
			if client.selected().ID == "" {
				return core.Style{Visibility: core.VisibilityHidden, Width: core.Pt(0), Height: core.Pt(0)}
			}
			w, h, _ := feedCardRect(stageSize.Get(), client.engine.mediaAspect.Get(), focused)
			s := core.Style{
				Width:      core.Pt(w),
				Height:     core.Pt(h),
				Background: core.RGB(0x0b0d12),
				Overflow:   core.Hidden,
			}
			if !focused {
				s.CornerRadius = 16
				s.BorderCurve = core.BorderCurveContinuous
				s.ShadowColor = core.RGBA(0x000000, .24)
				s.ShadowOffset = core.Point{Y: 12}
				s.ShadowRadius = 30
			}
			return s
		},
		Children: cardChildren,
	}

	return core.View{
		StyleFunc: func() core.Style {
			s := layer().Merge(core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            14,
			})
			if !client.focus.Get() {
				s.Padding = core.Edges{Top: 46, Bottom: 16, Left: 16, Right: 16}
			}
			if client.gridMode.Get() {
				s.Visibility = core.VisibilityHidden
			}
			return s
		},
		Children: []core.Node{
			mediaCard,
			client.tiktokFeedSteppers(),
		},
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
			client.backdrop(),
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
				Background: colors.Background(),
				Color:      colors.Text(),
			}
		},
		Children: []core.Node{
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

// mobileLayout builds the native iOS / Android TikTok shell using ui.TabShell (UITabBar / M3 Bar)
// and base.Nav + ui.NavPage (UINavigationBar / M3 Toolbar).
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
		Title: "发现",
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
		Title:            "播放列表",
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
			Text:       "首页",
			SystemIcon: "play.rectangle.fill",
			Icon:       lucide.Play,
			Content:    func(*core.Scope) core.Node { return playTab },
		},
		{
			Text:       "发现",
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
			Text:       "列表",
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
			"plugins": "MoeJS 插件",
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
		case "plugins":
			body = client.pluginsDialogBody()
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
						Height:     core.Pt(36),
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        8,
					}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return !client.focus.Get() },
						Then: func(*core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Height:     core.Pt(34),
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Padding:    core.Symmetric(0, 12),
									Gap:        6,
									MaxWidth:   core.Pt(200),
								},
								StyleFunc: func() core.Style { return client.frostedPillStyle(17) },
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
									ui.Icon(lucide.ChevronDown, 13, colors.Muted),
								},
							}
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
								StyleFunc: func() core.Style { return client.frostedPillStyle(17) },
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
							return core.View{
								Style: core.Style{
									Width:          core.Pt(34),
									Height:         core.Pt(34),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
								},
								StyleFunc: func() core.Style { return client.frostedPillStyle(17) },
								OnPress:   func(core.PressEvent) { client.command("f") },
								Children:  []core.Node{ui.Icon(lucide.Minimize2, 16, colors.Text)},
							}
						},
						Else: func(*core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Width:          core.Pt(34),
									Height:         core.Pt(34),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
								},
								StyleFunc: func() core.Style { return client.frostedPillStyle(17) },
								OnPress:   func(core.PressEvent) { client.command("f") },
								Children:  []core.Node{ui.Icon(lucide.Maximize2, 16, colors.Text)},
							}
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
		Height:     core.Pt(210),
		Bottom:     core.Pt(0),
		Transition: core.Transition{Duration: 200 * time.Millisecond, Easing: core.EaseOut},
	}
	angle := float32(180)
	if top {
		style.Height = core.Pt(80)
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
			return core.Style{
				Opacity: core.Alpha(1),
				Gradients: []core.Gradient{
					core.LinearGradient(angle, core.RGBA(0x000000, 0), core.RGBA(0x000000, .18), core.RGBA(0x000000, .64)),
				},
			}
		},
	}
}

// sidebar renders the ultra-clean icon-only slim left rail (no redundant text beside icons).
func (client *app) sidebar() core.Node {
	colors := ui.ColorsOf(client.cx)

	topSpacer := core.View{
		StyleFunc: func() core.Style {
			headerH, _, _, _ := client.headerMetrics()
			return core.Style{Height: core.Pt(headerH), Width: core.Pct(100)}
		},
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
	}

	brandMark := core.View{
		Style: core.Style{
			Width:          core.Pt(32),
			Height:         core.Pt(32),
			CornerRadius:   10,
			BorderCurve:    core.BorderCurveContinuous,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Margin:         core.Edges{Bottom: 8},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Gradients: []core.Gradient{
					core.LinearGradient(135, tiktokCyan(client.cx), roseColor(client.cx)),
				},
			}
		},
		Desktop:  core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Children: []core.Node{glyph(lucide.Flower(), 17, core.RGB(0xffffff))},
	}

	navButtons := core.Dynamic(func(*core.Scope) core.Node {
		isGrid := client.gridMode.Get()
		filter := client.filterSig.Get()
		return box(
			core.Style{AlignItems: core.AlignCenter, Gap: 6},
			railIcon(client.cx, "推荐刷播  G", lucide.Play, !isGrid && filter == "", func() {
				if filter != "" {
					client.filterSig.Set("")
					client.rebuild()
				}
				client.setGridMode(false)
			}),
			railIcon(client.cx, "瀑布流探索  G", lucide.LayoutGrid, isGrid, func() {
				if filter != "" {
					client.filterSig.Set("")
					client.rebuild()
				}
				client.setGridMode(true)
			}),
			railIcon(client.cx, "我的收藏", lucide.Heart, filter == "收藏", func() {
				client.filterSig.Set("收藏")
				client.rebuild()
			}),
			railIcon(client.cx, "最近浏览", lucide.Clock, filter == "历史", func() {
				client.filterSig.Set("历史")
				client.rebuild()
			}),
		)
	})

	sep := core.View{
		Style:     core.Style{Width: core.Pt(24), Height: core.Pt(1), Margin: core.Symmetric(6, 0)},
		StyleFunc: ui.Filled(colors.Line),
	}

	addSourceMenu := ui.Tooltip{
		Text: "添加媒体源或插件  ⌘O",
		Trigger: ui.Menu{
			Label: "添加媒体源",
			Face: core.View{
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
				Style: core.Style{
					Width:          core.Pt(40),
					Height:         core.Pt(40),
					CornerRadius:   12,
					BorderCurve:    core.BorderCurveContinuous,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				StyleFunc: func() core.Style { return hoverStyle(client.cx) },
				Children:  []core.Node{ui.Icon(lucide.Plus, 19, colors.Muted)},
			},
			Children: []core.Node{
				ui.MenuItem{Text: "打开本地文件夹…", Icon: lucide.FolderOpen, Shortcut: "mod+o", OnSelect: client.pickDirectory},
				ui.MenuItem{Text: "选择视频和图片…", Icon: lucide.Film, OnSelect: func() { client.pickFiles(false) }},
				ui.MenuItem{Text: "从系统相册选择照片…", Icon: lucide.Images, OnSelect: client.album},
				ui.MenuSeparator{},
				ui.MenuItem{Text: "连接 SMB 服务器…", Icon: lucide.HardDrive, OnSelect: func() { client.show("smb") }},
				ui.MenuItem{Text: "短剧目录订阅 / JSON…", Icon: lucide.Clapperboard, OnSelect: func() { client.show("drama") }},
				ui.MenuItem{Text: "MoeJS 媒体插件 (.bar / .mjs)…", Icon: lucide.Sparkles, OnSelect: func() { client.show("plugins") }},
			},
		},
	}

	sourceBtn := railIcon(client.cx, "切换媒体源 / 文件夹", lucide.FolderOpen, false, func() {
		if client.store == nil {
			client.show("sources")
		} else {
			client.show("folders")
		}
	})

	pluginsBtn := core.Dynamic(func(*core.Scope) core.Node {
		_ = client.pluginRev.Get()
		count := len(client.plugins.List())
		tip := "MoeJS 插件管理（支持 .bar / .mjs / index.json）"
		if count > 0 {
			tip = fmt.Sprintf("MoeJS 插件（已安装 %d 个）", count)
		}
		return railIcon(client.cx, tip, lucide.Sparkles, client.panelSig.Get() == "plugins", func() {
			client.show("plugins")
		})
	})

	footer := box(
		core.Style{AlignItems: core.AlignCenter, Gap: 6, Padding: core.Edges{Bottom: 12}},
		railIcon(client.cx, "播放与排序设置  S", lucide.SlidersHorizontal, false, func() { client.show("sort") }),
		railIcon(client.cx, "快捷键与手势指南  H", lucide.Keyboard, false, func() { client.show("help") }),
	)

	return core.View{
		Style: core.Style{
			Width:      core.Pt(64),
			AlignItems: core.AlignCenter,
			Borders:    core.Edges{Right: 1},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:   colors.Surface(),
				BorderColors: core.EdgeColors{Right: colors.Line()},
			}
		},
		Children: []core.Node{
			topSpacer,
			brandMark,
			navButtons,
			sep,
			sourceBtn,
			pluginsBtn,
			addSourceMenu,
			box(fill),
			footer,
		},
	}
}

// topBar renders the whisper-light floating desktop top controls:
// Left: Source switcher pill; Right: pure-icon Queue drawer & Fullscreen buttons.
func (client *app) topBar() core.Node {
	colors := ui.ColorsOf(client.cx)

	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		OnMouseEnter:  func(core.MouseEvent) { client.setHUDHover(true) },
		OnMouseLeave:  func(core.MouseEvent) { client.setHUDHover(false) },
		StyleFunc: func() core.Style {
			_, topBarTop, tbLeft, tbRight := client.headerMetrics()
			left := core.Points(16)
			if !client.libraryVisible() && tbLeft > 0 {
				left = tbLeft + 8
			}
			right := core.Points(16)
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
					return core.View{
						Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
						Style: core.Style{
							Height:     core.Pt(32),
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Padding:    core.Symmetric(0, 4),
							Gap:        2,
						},
						StyleFunc: func() core.Style { return client.frostedPillStyle(16) },
						Children: []core.Node{
							core.Show{
								When: func() bool { return !client.libraryVisible() },
								Then: func(*core.Scope) core.Node {
									if client.compact.Get() {
										return pillIcon(client.cx, "媒体源", lucide.PanelsTopLeft, nil, nil, func() { client.show("sources") })
									}
									return pillIcon(client.cx, "展开导航  B", lucide.PanelLeft, nil, nil, client.toggleLibrary)
								},
							},
							core.View{
								Style: core.Style{
									Height:       core.Pt(24),
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Padding:      core.Symmetric(0, 10),
									Gap:          5,
									CornerRadius: 12,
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
										Style:         core.Style{FontSize: 12.5, FontWeight: ui.Semibold, FlexShrink: core.Shrink(1)},
										StyleFunc:     ui.Colored(colors.Text),
										ContentFunc: func() string {
											_ = client.sourceRev.Get()
											return client.folderName()
										},
									},
									ui.Icon(lucide.ChevronDown, 12.5, colors.Muted),
								},
							},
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
							StyleFunc: func() core.Style { return client.frostedPillStyle(16) },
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
					return core.View{
						Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
						Style: core.Style{
							Height:     core.Pt(32),
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Padding:    core.Symmetric(0, 4),
						},
						StyleFunc: func() core.Style { return client.frostedPillStyle(16) },
						Children: []core.Node{
							pillIcon(client.cx, "退出沉浸  F / Esc", lucide.Minimize2, nil, nil, func() { client.command("f") }),
						},
					}
				},
				Else: func(*core.Scope) core.Node {
					return core.Show{
						When: client.hudVisible.Get,
						Then: func(*core.Scope) core.Node {
							return core.Dynamic(func(*core.Scope) core.Node {
								var actions []core.Node
								if !client.libraryVisible() {
									actions = append(actions, pillIcon(client.cx, "设置  S", lucide.SlidersHorizontal, nil, nil, func() { client.show("sort") }))
								}
								if !client.gridMode.Get() {
									qTip := "展开播放列表  Q"
									if client.queueVisible() {
										qTip = "收起播放列表  Q"
									}
									actions = append(actions, pillIcon(client.cx, qTip, lucide.PanelRight, client.queueVisible, nil, client.toggleQueue))
									actions = append(actions, pillIcon(client.cx, "沉浸全屏  F", lucide.Maximize2, nil, nil, func() { client.command("f") }))
								} else {
									actions = append(actions, pillIcon(client.cx, "排序与分组  S", lucide.ListFilter, nil, nil, func() { client.show("sort") }))
								}
								if len(actions) == 0 {
									return nil
								}
								return core.View{
									Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
									Style: core.Style{
										Height:     core.Pt(32),
										Direction:  core.Row,
										AlignItems: core.AlignCenter,
										Padding:    core.Symmetric(0, 4),
										Gap:        2,
									},
									StyleFunc: func() core.Style { return client.frostedPillStyle(16) },
									Children:  actions,
								}
							})
						},
					}
				},
			},
		},
	}
}

// pauseGlyph displays a subtle translucent center play glyph only when video playback is paused.
func (client *app) pauseGlyph() core.Node {
	white := core.RGB(0xffffff)
	return core.Show{
		When: func() bool {
			_ = client.listRev.Get()
			_ = client.rowSig.Get()
			item := client.selected()
			if item.ID == "" || item.Kind != source.Video || client.engine.loading.Get() {
				return false
			}
			buf := client.engine.shown()
			return buf != nil && buf.kind == source.Video && (client.engine.paused.Get() || buf.video.ended())
		},
		Then: func(*core.Scope) core.Node {
			return core.View{
				PointerEvents: core.PointerEventsNone,
				Style:         layer().Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}),
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:          core.Pt(56),
							Height:         core.Pt(56),
							CornerRadius:   28,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Background:     core.RGBA(0x000000, .42),
							BackdropFilters: []core.Filter{core.Blur(10)},
						},
						Children: []core.Node{glyph(lucide.Play(), 24, white)},
					},
				},
			}
		},
	}
}

// mobileLandscapeRotateBtn places a pure-icon fullscreen toggle pill right below a centered 16:9 video
// on portrait mobile devices, keeping the landscape video uncropped and completely unobstructed.
func (client *app) mobileLandscapeRotateBtn(stageSize *core.Signal[core.Size]) core.Node {
	white := core.RGB(0xffffff)
	return core.Show{
		When: func() bool {
			_ = client.listRev.Get()
			_ = client.rowSig.Get()
			item := client.selected()
			if item.ID == "" || item.Kind != source.Video || client.focus.Get() || !client.hudVisible.Get() {
				return false
			}
			sz := stageSize.Get()
			return client.engine.isLandscape() && sz.Width > 0 && sz.Height > sz.Width
		},
		Then: func(*core.Scope) core.Node {
			return core.View{
				PointerEvents: core.PointerEventsBoxNone,
				StyleFunc: func() core.Style {
					sz := stageSize.Get()
					aspect := max(1.30, client.engine.mediaAspect.Get())
					videoH := sz.Width / core.Points(aspect)
					top := (sz.Height+videoH)/2 + 14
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
						Label: "横屏全屏",
						Style: core.Style{
							Width:          core.Pt(40),
							Height:         core.Pt(30),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						},
						StyleFunc: func() core.Style { return mediaPlateStyle(15, false, 0) },
						OnPress:   func(core.PressEvent) { client.command("f") },
						Children:  []core.Node{glyph(lucide.Maximize2(), 15, white)},
					},
				},
			}
		},
	}
}

// tiktokActionRail renders the pure icon-only floating action rail (ZERO text labels below icons).
// In portrait/mobile it sits vertically on the right edge; in desktop 16:9 landscape it folds cleanly
// into a horizontal bottom-right row above the progress line so the widescreen frame stays unobstructed.
func (client *app) tiktokActionRail() core.Node {
	onMobile := mobile.IsAvailable(client.cx)
	white := core.RGB(0xffffff)

	actionBtn := func(tip string, size core.Points, active func() bool, accentTint func() core.Color, content func() core.Node, press func()) core.Node {
		circle := core.View{
			Label: tip,
			Style: core.Style{
				Width:          core.Pt(size),
				Height:         core.Pt(size),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			StyleFunc: func() core.Style {
				isOn := active != nil && active()
				c := roseColor(client.cx)
				if accentTint != nil {
					c = accentTint()
				}
				return mediaPlateStyle(size/2, isOn, c)
			},
			OnMouseEnter: func(core.MouseEvent) { client.setHUDHover(true) },
			OnMouseLeave: func(core.MouseEvent) { client.setHUDHover(false) },
			OnPress:      func(core.PressEvent) { press() },
			Children: []core.Node{
				core.Dynamic(func(*core.Scope) core.Node {
					return content()
				}),
			},
		}
		if tip == "" || onMobile {
			return circle
		}
		return ui.Tooltip{Text: tip, Trigger: circle}
	}

	return core.Show{
		When: func() bool {
			_ = client.listRev.Get()
			_ = client.rowSig.Get()
			return client.selected().ID != "" && !client.focus.Get() && client.hudVisible.Get()
		},
		Then: func(*core.Scope) core.Node {
			return core.Dynamic(func(*core.Scope) core.Node {
				_ = client.listRev.Get()
				_ = client.rowSig.Get()
				_ = client.favRev.Get()
				item := client.selected()
				if item.ID == "" {
					return nil
				}
				eng := client.engine
				isVideo := item.Kind == source.Video
				liked := client.prefs.Favorites[client.key(item)]
				desktopLand := !onMobile && eng.isLandscape()

				btnSize := core.Points(38)
				iconSize := core.Points(17)
				if desktopLand {
					btnSize = 34
					iconSize = 15
				} else if onMobile {
					btnSize = 40
					iconSize = 18
				}

				likeTip := "收藏  L"
				if liked {
					likeTip = "取消收藏  L"
				}
				fitTip := "完整画面 · 点击充满画布  C"
				if eng.fitCover.Get() {
					fitTip = "已充满画布 · 点击恢复完整画面  C"
				}

				items := []core.Node{
					actionBtn(likeTip, btnSize,
						func() bool { return liked },
						func() core.Color { return roseColor(client.cx) },
						func() core.Node { return glyph(lucide.Heart(), iconSize, white) },
						client.favorite,
					),
					actionBtn(fitTip, btnSize,
						eng.fitCover.Get,
						func() core.Color { return core.RGBA(0xffffff, .26) },
						func() core.Node {
							if eng.fitCover.Get() {
								return glyph(lucide.Crop(), iconSize-1, white)
							}
							return glyph(lucide.Scan(), iconSize-1, white)
						},
						client.toggleFit,
					),
				}

				if isVideo {
					loopTip := "顺序连播 · 点击切单条循环  R"
					if eng.loop.Get() {
						loopTip = "单条循环中 · 点击切顺序连播  R"
					}
					muteTip := "静音  M"
					if eng.muted.Get() || eng.volume.Get() == 0 {
						muteTip = "已静音 · 点击恢复声音  M"
					}
					speedTip := fmt.Sprintf("倍速 %.2g× · 点击切换  V（长按画面临时 2×）", eng.rate.Get())
					items = append(items,
						actionBtn(loopTip, btnSize,
							eng.loop.Get,
							func() core.Color { return core.RGBA(0xffffff, .26) },
							func() core.Node {
								if eng.loop.Get() {
									return glyph(lucide.Repeat1(), iconSize-1, white)
								}
								return glyph(lucide.Repeat(), iconSize-1, white)
							},
							func() { client.command("r") },
						),
						actionBtn(speedTip, btnSize,
							func() bool { return eng.rate.Get() != 1.0 },
							func() core.Color { return core.RGBA(0xffffff, .26) },
							func() core.Node {
								return core.Text{
									Content: fmt.Sprintf("%.2g×", eng.rate.Get()),
									Style:   core.Style{FontSize: 11.5, FontWeight: ui.Bold, Color: white, FontVariant: core.FontTabularNums},
								}
							},
							func() { client.command("v") },
						),
						actionBtn(muteTip, btnSize,
							eng.muted.Get,
							func() core.Color { return roseColor(client.cx) },
							func() core.Node {
								if eng.muted.Get() || eng.volume.Get() == 0 {
									return glyph(lucide.VolumeX(), iconSize-1, white)
								}
								return glyph(lucide.Volume2(), iconSize-1, white)
							},
							func() { client.command("m") },
						),
					)
				}

				items = append(items, actionBtn("播放、字幕与画质设置  S", btnSize, nil, nil, func() core.Node {
					return glyph(lucide.Ellipsis(), iconSize, white)
				}, func() { client.show("sort") }))

				return core.View{
					StyleFunc: func() core.Style {
						if desktopLand {
							return core.Style{
								Position:   core.Absolute,
								Right:      core.Pt(12),
								Bottom:     core.Pt(24),
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        7,
							}
						}
						bottom := core.Points(26)
						if onMobile {
							bottom = max(76, ui.TabBarInset(client.cx)+68)
						}
						return core.Style{
							Position:   core.Absolute,
							Right:      core.Pt(12),
							Bottom:     core.Pt(bottom),
							AlignItems: core.AlignCenter,
							Gap:        11,
						}
					},
					Children: items,
				}
			})
		},
	}
}

// tiktokFeedSteppers renders clean floating Up/Down circular icon buttons beside the desktop media card.
func (client *app) tiktokFeedSteppers() core.Node {
	if mobile.IsAvailable(client.cx) {
		return nil
	}
	colors := ui.ColorsOf(client.cx)
	stepBtn := func(tip string, icon func() *core.SVG, press func()) core.Node {
		return ui.Tooltip{
			Text: tip,
			Trigger: core.View{
				Label:   tip,
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
				Style: core.Style{
					Width:          core.Pt(36),
					Height:         core.Pt(36),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				StyleFunc: func() core.Style { return client.frostedPillStyle(18) },
				OnPress:   func(core.PressEvent) { press() },
				Children:  []core.Node{ui.Icon(icon, 17, colors.Text)},
			},
		}
	}
	return core.Show{
		When: func() bool {
			_ = client.listRev.Get()
			return len(client.groups) > 1 && !client.focus.Get() && client.hudVisible.Get()
		},
		Then: func(*core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					JustifyContent: core.JustifyCenter,
					AlignItems:     core.AlignCenter,
					Gap:            10,
				},
				Children: []core.Node{
					stepBtn("上一条  ↑", lucide.ChevronUp, func() { client.move(-1, 0) }),
					stepBtn("下一条  ↓", lucide.ChevronDown, func() { client.move(1, 0) }),
				},
			}
		},
	}
}

// tiktokCaptionOverlay renders minimal bottom-left @source and 1-line title (no noisy badge clutter).
func (client *app) tiktokCaptionOverlay() core.Node {
	onMobile := mobile.IsAvailable(client.cx)
	white := core.RGB(0xffffff)

	return core.Show{
		When: func() bool {
			_ = client.listRev.Get()
			_ = client.rowSig.Get()
			return client.selected().ID != "" && !client.focus.Get() && client.hudVisible.Get()
		},
		Then: func(*core.Scope) core.Node {
			return core.View{
				PointerEvents: core.PointerEventsNone,
				StyleFunc: func() core.Style {
					desktopLand := !onMobile && client.engine.isLandscape()
					bottom := core.Points(24)
					right := core.Points(62)
					if onMobile {
						bottom = max(74, ui.TabBarInset(client.cx)+66)
						right = 64
					} else if desktopLand {
						right = 264
					}
					return core.Style{
						Position: core.Absolute,
						Left:     core.Pt(14),
						Right:    core.Pt(right),
						Bottom:   core.Pt(bottom),
					}
				},
				Children: []core.Node{
					core.Dynamic(func(*core.Scope) core.Node {
						_ = client.listRev.Get()
						_ = client.rowSig.Get()
						_ = client.colSig.Get()
						item := client.selected()
						if item.ID == "" {
							return nil
						}

						handle := core.Text{
							Content:  "@" + client.folderName(),
							MaxLines: 1,
							Style: core.Style{
								FontSize:     13.5,
								FontWeight:   ui.Bold,
								Color:        white,
								ShadowColor:  core.RGBA(0x000000, .70),
								ShadowOffset: core.Point{Y: 1},
								ShadowRadius: 4,
							},
						}

						titleLine := core.Text{
							Content:       item.Name,
							MaxLines:      1,
							EllipsizeMode: core.EllipsizeMiddle,
							Style: core.Style{
								FontSize:     12,
								Color:        core.RGBA(0xffffff, .90),
								LineHeight:   17,
								ShadowColor:  core.RGBA(0x000000, .72),
								ShadowOffset: core.Point{Y: 1},
								ShadowRadius: 4,
							},
						}

						return core.View{
							PointerEvents: core.PointerEventsNone,
							Style:         core.Style{Gap: 2},
							Children:      []core.Node{handle, titleLine},
						}
					}),
				},
			}
		},
	}
}

// tiktokBottomBar renders:
// - For multi-image photo sets: N equal-width horizontal progress lines (N photos = N bars), clickable to jump.
// - For videos: a single ultra-thin edge progress line with click/drag seek (time pill shown only while dragging).
func (client *app) tiktokBottomBar() core.Node {
	onMobile := mobile.IsAvailable(client.cx)
	white := core.RGB(0xffffff)

	return core.Show{
		When: func() bool {
			_ = client.listRev.Get()
			_ = client.rowSig.Get()
			item := client.selected()
			if item.ID == "" || client.focus.Get() {
				return false
			}
			// Always show segmented horizontal bars on multi-item groups; show video scrubber when HUD visible.
			row := client.rowSig.Get()
			if row >= 0 && row < len(client.groups) && len(client.groups[row]) > 1 {
				return true
			}
			return item.Kind == source.Video && client.hudVisible.Get()
		},
		Then: func(*core.Scope) core.Node {
			return core.View{
				PointerEvents: core.PointerEventsBoxNone,
				StyleFunc: func() core.Style {
					bottom := core.Points(8)
					if onMobile {
						bottom = max(12, ui.TabBarInset(client.cx)+52)
					}
					return core.Style{
						Position: core.Absolute,
						Left:     core.Pt(12),
						Right:    core.Pt(12),
						Bottom:   core.Pt(bottom),
					}
				},
				OnMouseEnter: func(core.MouseEvent) { client.setHUDHover(true) },
				OnMouseLeave: func(core.MouseEvent) { client.setHUDHover(false) },
				Children: []core.Node{
					core.Dynamic(func(*core.Scope) core.Node {
						_ = client.listRev.Get()
						row := client.rowSig.Get()
						col := client.colSig.Get()
						item := client.selected()
						if item.ID == "" {
							return nil
						}

						// Build N horizontal progress lines whenever the group has >1 item (photo sets or MoeJS media groups).
						var groupBars core.Node
						if row >= 0 && row < len(client.groups) && len(client.groups[row]) > 1 {
							batch := client.groups[row]
							total := len(batch)
							const maxBars = 24
							start, end := 0, total
							if total > maxBars {
								start = min(total-maxBars, max(0, col-maxBars/2))
								end = start + maxBars
							}
							segs := make([]core.Node, 0, end-start)
							for i := start; i < end; i++ {
								idx := i
								bg := core.RGBA(0xffffff, .30)
								if idx < col {
									bg = core.RGBA(0xffffff, .76)
								} else if idx == col {
									bg = white
								}
								segBtn := core.View{
									TestID: fmt.Sprintf("photo-bar-%d", idx),
									Label:  fmt.Sprintf("第 %d / %d 项", idx+1, total),
									Style: core.Style{
										Width:          core.Pct(100),
										Height:         core.Pt(16),
										JustifyContent: core.JustifyEnd,
										Padding:        core.Edges{Bottom: 2},
									},
									OnPress: func(core.PressEvent) {
										client.wakeHUD()
										client.move(0, idx-col)
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{
												Height:       core.Pt(3),
												CornerRadius: 2,
												Background:   bg,
												Hover:        &core.Style{Height: core.Pt(4.5), Background: white},
											},
										},
									},
								}
								var segNode core.Node = segBtn
								if !onMobile {
									segNode = ui.Tooltip{Text: fmt.Sprintf("第 %d / %d 项 · 点击直达", idx+1, total), Trigger: segBtn}
								}
								segs = append(segs, core.View{
									Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
									Children: []core.Node{segNode},
								})
							}
							groupBars = core.View{
								TestID: "photo-bars",
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        4,
								},
								Children: segs,
							}
						}

						if item.Kind != source.Video {
							return groupBars
						}
						if !client.hudVisible.Get() {
							return groupBars
						}
						eng := client.engine
						buf := eng.shown()
						if buf == nil || buf.key != eng.target || buf.kind != source.Video {
							return groupBars
						}
						media := buf.video
						var trackWidth core.Points
						scrubbing := core.NewSignal(client.cx, false)
						hovering := core.NewSignal(client.cx, false)
						var lastSeek time.Time

						seekAt := func(x core.Points, exact bool) {
							if trackWidth <= 0 {
								return
							}
							dur := media.duration().Seconds()
							if dur <= 0 {
								return
							}
							ratio := max(0.0, min(1.0, float64(x)/float64(trackWidth)))
							now := time.Now()
							if !exact && now.Sub(lastSeek) < 28*time.Millisecond {
								return
							}
							lastSeek = now
							media.seek(time.Duration(ratio*dur*float64(time.Second)), exact)
						}

						timeToast := core.Show{
							When: func() bool { return scrubbing.Get() || hovering.Get() },
							Then: func(*core.Scope) core.Node {
								return core.View{
									PointerEvents: core.PointerEventsNone,
									Style:         core.Style{AlignItems: core.AlignCenter, Margin: core.Edges{Bottom: 6}},
									Children: []core.Node{
										core.View{
											Style:     core.Style{Padding: core.Symmetric(3, 10)},
											StyleFunc: func() core.Style { return mediaPlateStyle(12, false, 0) },
											Children: []core.Node{
												core.Text{
													MaxLines: 1,
													Style: core.Style{
														FontSize:    12,
														FontWeight:  ui.Semibold,
														Color:       white,
														FontVariant: core.FontTabularNums,
													},
													ContentFunc: func() string {
														return stamp(media.position()) + " / " + stamp(media.duration())
													},
												},
											},
										},
									},
								}
							},
						}

						scrubber := core.View{
							TestID:        "video-scrubber",
							Label:         "播放进度条",
							PanActivation: core.PanActivation{ActiveOffsetX: 1},
							Style: core.Style{
								Height:         core.Pt(18),
								JustifyContent: core.JustifyEnd,
								Padding:        core.Edges{Bottom: 2},
							},
							OnMouseEnter: func(core.MouseEvent) { hovering.Set(true) },
							OnMouseLeave: func(core.MouseEvent) { hovering.Set(false) },
							OnLayout:     func(b core.Bounds) { trackWidth = b.Size.Width },
							OnPress: func(ev core.PressEvent) {
								client.wakeHUD()
								seekAt(ev.Position.X, true)
							},
							OnPan: func(ev core.PanEvent) {
								client.wakeHUD()
								switch ev.Phase {
								case core.GestureBegan:
									scrubbing.Set(true)
									seekAt(ev.Position.X, false)
								case core.GestureChanged:
									seekAt(ev.Position.X, false)
								case core.GestureEnded:
									scrubbing.Set(false)
									seekAt(ev.Position.X, true)
								}
							},
							Children: []core.Node{
								core.View{
									StyleFunc: func() core.Style {
										h := core.Points(3)
										if scrubbing.Get() || hovering.Get() {
											h = 5.5
										}
										return core.Style{
											Height:       core.Pt(h),
											CornerRadius: h / 2,
											Background:   core.RGBA(0xffffff, .28),
											Overflow:     core.Hidden,
										}
									},
									Children: []core.Node{
										core.View{
											StyleFunc: func() core.Style {
												pct := float32(0)
												if d := media.duration().Seconds(); d > 0 {
													pct = float32(min(100, max(0, media.position().Seconds()*100/d)))
												}
												return core.Style{
													Height:     core.Pct(100),
													Width:      core.Pct(pct),
													Background: white,
												}
											},
										},
									},
								},
							},
						}

						if groupBars != nil {
							return box(core.Style{Gap: 2}, timeToast, scrubber, groupBars)
						}
						return box(core.Style{}, timeToast, scrubber)
					}),
				},
			}
		},
	}
}

// boostBanner shows a sleek top-center pill while long-pressing for temporary 2x/3x speed boost.
func (client *app) boostBanner() core.Node {
	white := core.RGB(0xffffff)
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
						StyleFunc: func() core.Style { return mediaPlateStyle(18, true, roseColor(client.cx)) },
						Children: []core.Node{
							glyph(lucide.Play(), 13, white),
							core.Text{
								Style: core.Style{FontSize: 12.5, FontWeight: ui.Semibold, Color: white, FontVariant: core.FontTabularNums},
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
			bottom := core.Points(24)
			if onMobile {
				bottom = max(24, ui.TabBarInset(client.cx)+58)
			}
			if client.hudVisible.Get() && !client.focus.Get() {
				bottom += 62
			}
			return core.Style{
				Position:   core.Absolute,
				Left:       core.Pt(18),
				Right:      core.Pt(64),
				Bottom:     core.Pt(bottom),
				AlignItems: core.AlignCenter,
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

// whisperBar draws an unobtrusive 3pt TikTok progress hairline at the bottom edge when HUD hides.
func (client *app) whisperBar() core.Node {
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
					bottom := core.Points(8)
					if onMobile {
						bottom = max(12, ui.TabBarInset(client.cx)+52)
					}
					return core.Style{
						Position:       core.Absolute,
						Left:           core.Pt(12),
						Right:          core.Pt(12),
						Bottom:         core.Pt(bottom),
						Height:         core.Pt(16),
						JustifyContent: core.JustifyEnd,
						Padding:        core.Edges{Bottom: 2},
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Height:       core.Pt(3),
							CornerRadius: 2,
							Background:   core.RGBA(0xffffff, .24),
							Overflow:     core.Hidden,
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
										Background:   core.RGB(0xffffff),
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
						StyleFunc: func() core.Style { return client.frostedPillStyle(18) },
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
					StyleFunc: func() core.Style { return client.frostedPillStyle(20) },
					Children:  parts,
				}
			}),
		},
	}
}

// emptyState renders the clean welcome card when no media is loaded or current filter is empty.
func (client *app) emptyState() core.Node {
	colors := ui.ColorsOf(client.cx)
	return core.Dynamic(func(*core.Scope) core.Node {
		_ = client.listRev.Get()
		_ = client.rowSig.Get()
		if client.selected().ID != "" {
			return nil
		}
		filter := client.filterSig.Get()
		query := strings.TrimSpace(client.searchSig.Get())
		heading := "AcayFlower"
		sub := "拖入文件夹、媒体文件，或 .bar / .mjs / index.json 插件即刻开始刷播"
		if mobile.IsAvailable(client.cx) {
			sub = "从本地文件、系统相册、SMB 或 MoeJS 插件导入媒体"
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
				ui.Button{Text: "MoeJS 插件", Icon: lucide.Sparkles, Variant: ui.ButtonSecondary, OnPress: func() { client.show("plugins") }},
			)
		} else {
			actions = append(actions,
				ui.Button{Text: "打开文件夹", Icon: lucide.FolderOpen, Variant: ui.ButtonPrimary, OnPress: client.pickDirectory},
				ui.Button{Text: "MoeJS 插件", Icon: lucide.Sparkles, Variant: ui.ButtonSecondary, OnPress: func() { client.show("plugins") }},
			)
		}

		badgeBox := core.View{
			Style: core.Style{
				Width:          core.Pt(58),
				Height:         core.Pt(58),
				CornerRadius:   18,
				BorderCurve:    core.BorderCurveContinuous,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			StyleFunc: func() core.Style {
				return core.Style{
					Gradients: []core.Gradient{
						core.LinearGradient(135, tiktokCyan(client.cx), roseColor(client.cx)),
					},
				}
			},
			Children: []core.Node{glyph(lucide.Flower(), 30, core.RGB(0xffffff))},
		}

		subText := core.Text{
			Content:   sub,
			Style:     core.Style{FontSize: 13.5, TextAlign: core.TextAlignCenter, LineHeight: 20},
			StyleFunc: ui.Colored(colors.Muted),
		}

		card := core.View{
			Style: core.Style{
				AlignItems: core.AlignCenter,
				Padding:    core.Symmetric(30, 32),
				Gap:        12,
				MaxWidth:   core.Pt(380),
			},
			StyleFunc: func() core.Style { return client.modalSurfaceStyle(22) },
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

// queueInspector renders the sleek TikTok Desktop right playlist drawer.
func (client *app) queueInspector() core.Node {
	colors := ui.ColorsOf(client.cx)
	header := core.View{
		StyleFunc: func() core.Style {
			headerH, _, _, tbRight := client.headerMetrics()
			rightPad := core.Points(10)
			if tbRight > 0 {
				rightPad = max(10, tbRight)
			}
			return core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Height:     core.Pt(headerH),
				Padding:    core.Edges{Left: 14, Right: rightPad},
				Gap:        6,
			}
		},
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Children: []core.Node{
			title(client.cx, "播放列表", 15, colors.Text),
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
			pillIcon(client.cx, "收起列表  Q", lucide.X, nil, colors.Muted, client.toggleQueue),
		},
	}

	searchBox := box(
		core.Style{Padding: core.Edges{Top: 4, Bottom: 4, Left: 10, Right: 10}},
		ui.Input{
			Placeholder: "筛选当前列表…",
			Value:       client.searchSig.Get,
			OnChange: func(v string) {
				client.searchSig.Set(v)
				client.rebuild()
			},
			Style: core.Style{
				Height:       core.Pt(32),
				CornerRadius: 16,
			},
		},
	)

	return core.View{
		Style: core.Style{
			Width:   core.Pt(276),
			Borders: core.Edges{Left: 1},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:   colors.Surface(),
				BorderColors: core.EdgeColors{Left: colors.Line()},
			}
		},
		Children: []core.Node{header, searchBox, client.virtualQueueList(&client.queueRef)},
	}
}

// virtualQueueList uses NSGo's native cell-recycling core.List for O(1) memory and 120fps scrolling on 10,000+ items.
func (client *app) virtualQueueList(ref *core.Ref) core.Node {
	colors := ui.ColorsOf(client.cx)
	tints := ui.TintsOf(client.cx)
	onMobile := mobile.IsAvailable(client.cx)
	return core.List{
		Ref:   ref,
		Style: fill,
		StyleFunc: func() core.Style {
			bottom := core.Points(8)
			if onMobile {
				bottom = 12 + ui.TabBarInset(client.cx)
			}
			return core.Style{Padding: core.Edges{Top: 4, Left: 8, Right: 8, Bottom: bottom}}
		},
		EstimatedSize: 64,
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
					Width:          core.Pt(58),
					Height:         core.Pt(46),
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
								glyph(lucide.Play(), 9, core.RGB(0xffffff)),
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
						w = ui.Semibold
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

			activeBar := core.View{
				StyleFunc: func() core.Style {
					bg := core.Color(0)
					if isActive() {
						bg = colors.Accent()
					}
					return core.Style{
						Width:        core.Pt(3),
						Height:       core.Pt(24),
						CornerRadius: 2,
						Background:   bg,
						FlexShrink:   core.NoShrink,
					}
				},
			}

			return core.View{
				Style: core.Style{
					MinHeight:    core.Pt(58),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Padding:      core.Symmetric(6, 8),
					Gap:          9,
					CornerRadius: 10,
					BorderCurve:  core.BorderCurveContinuous,
				},
				StyleFunc: func() core.Style {
					s := hoverStyle(client.cx)
					if isActive() {
						s.Background = tints.Accent()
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
					activeBar,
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

// dialogs renders adaptive native ui.Dialog modals (centered modal on desktop, bottom sheet on mobile).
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
				"plugins": "MoeJS 插件",
				"help":    "键盘与手势指南",
				"queue":   "播放列表",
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
			return client.modalSurfaceStyle(18).Merge(core.Style{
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
				case "plugins":
					return client.pluginsDialogBody()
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
			ui.FormRow{Icon: lucide.Sparkles, Title: "MoeJS 媒体插件 (.bar / .mjs / index.json)", OnPress: func() { client.show("plugins") }},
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

func (client *app) pluginsDialogBody() core.Node {
	colors := ui.ColorsOf(client.cx)

	installBox := box(
		core.Style{Gap: 10},
		ui.Input{
			Placeholder:  "粘贴 .bar / .mjs / index.json 的 HTTPS 地址或本地路径",
			DefaultValue: client.pluginInstallInput,
			OnChange:     func(v string) { client.pluginInstallInput = v },
			Style:        core.Style{Height: core.Pt(38)},
		},
		box(
			core.Style{Direction: core.Row, Gap: 8},
			ui.Button{
				Text:    "安装插件",
				Icon:    lucide.Sparkles,
				Variant: ui.ButtonPrimary,
				Flex:    1,
				OnPress: func() { client.installPluginLocation(client.pluginInstallInput) },
			},
			ui.Button{
				Text:    "导入本地文件",
				Icon:    lucide.FolderOpen,
				Variant: ui.ButtonSecondary,
				OnPress: client.pickPluginFile,
			},
		),
	)

	listNode := core.Dynamic(func(*core.Scope) core.Node {
		_ = client.pluginRev.Get()
		installed := client.plugins.List()
		if len(installed) == 0 {
			return core.View{
				Style: core.Style{
					Padding:      core.Symmetric(18, 14),
					CornerRadius: 12,
					BorderWidth:  1,
					AlignItems:   core.AlignCenter,
					Gap:          6,
				},
				StyleFunc: func() core.Style {
					return core.Style{
						Background:  colors.Inset(),
						BorderColor: colors.Line(),
					}
				},
				Children: []core.Node{
					ui.Text("尚未安装 MoeJS 媒体插件", 13.5, ui.Semibold, colors.Text),
					core.Text{
						Content:   "支持直接拖入或导入 widget.bar、.mjs / .ts 适配器，以及 moejs-media-plugins 的 index.json / sources.json。",
						Style:     core.Style{FontSize: 12, TextAlign: core.TextAlignCenter, LineHeight: 18},
						StyleFunc: ui.Colored(colors.Muted),
					},
				},
			}
		}

		var cards []core.Node
		for _, item := range installed {
			p := item
			inputSpec := p.DefaultInput()
			initial := client.pluginCreatorInputs[p.ID]
			if initial == "" {
				initial = inputSpec.Default
				client.pluginCreatorInputs[p.ID] = initial
			}

			metaParts := []string{}
			if p.Version != "" {
				metaParts = append(metaParts, "v"+p.Version)
			}
			if len(p.Origins) > 0 {
				metaParts = append(metaParts, strings.Join(p.Origins, ", "))
			}

			var cardRows []core.Node
			cardRows = append(cardRows, box(
				core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				ui.Icon(lucide.Sparkles, 16, colors.Accent),
				title(client.cx, p.Name, 14.5, colors.Text),
				box(fill),
				pillIcon(client.cx, "卸载插件", lucide.X, nil, colors.Muted, func() { client.removePlugin(p.ID) }),
			))
			if len(metaParts) > 0 {
				cardRows = append(cardRows, core.Text{
					Content:       strings.Join(metaParts, " · "),
					MaxLines:      1,
					EllipsizeMode: core.EllipsizeTail,
					Style:         core.Style{FontSize: 11.5},
					StyleFunc:     ui.Colored(colors.Muted),
				})
			}
			if p.Description != "" {
				cardRows = append(cardRows, core.Text{
					Content:   p.Description,
					MaxLines:  2,
					Style:     core.Style{FontSize: 12, LineHeight: 17},
					StyleFunc: ui.Colored(colors.Muted),
				})
			}
			cardRows = append(cardRows,
				ui.Input{
					Placeholder:  inputSpec.Label,
					DefaultValue: initial,
					OnChange:     func(v string) { client.pluginCreatorInputs[p.ID] = v },
					Style:        core.Style{Height: core.Pt(36)},
				},
				ui.Button{
					Text:    "打开刷播",
					Icon:    lucide.Play,
					Variant: ui.ButtonPrimary,
					Style:   core.Style{Width: core.Pct(100)},
					OnPress: func() {
						client.openPlugin(p.ID, client.pluginCreatorInputs[p.ID])
					},
				},
			)

			cards = append(cards, core.View{
				TestID: "plugin-card-" + p.ID,
				Style: core.Style{
					Padding:      core.All(12),
					CornerRadius: 12,
					BorderCurve:  core.BorderCurveContinuous,
					BorderWidth:  1,
					Gap:          8,
				},
				StyleFunc: func() core.Style {
					return core.Style{
						Background:  colors.Raised(),
						BorderColor: colors.Border(),
					}
				},
				Children: cardRows,
			})
		}
		return core.View{Style: core.Style{Gap: 10}, Children: cards}
	})

	content := core.View{
		Style: core.Style{Gap: 14},
		Children: []core.Node{
			installBox,
			listNode,
		},
	}
	if mobile.IsAvailable(client.cx) {
		return content
	}
	return core.Scroll{
		Style:    core.Style{MaxHeight: core.Pt(480)},
		Children: []core.Node{content},
	}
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
		{"B / Q / F / G", "导航栏 / 播放列表 / 沉浸模式 / 瀑布流"},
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
