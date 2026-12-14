package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mcxen/AGP/src/plugin"
	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// sideInspector renders the native right-hand inspector drawer on Desktop with 3 switchable tabs:
// 0 = 列表 (Playlist & categories), 1 = 详情 (Current post metadata, attachments & live plugin params), 2 = 首页 (Home subscriptions & sources).
func (client *app) sideInspector() core.Node {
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
				Padding:    core.Edges{Left: 10, Right: rightPad},
				Gap:        6,
			}
		},
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Children: []core.Node{
			appSegmented(client.cx, "侧边栏切换", []ui.Option[int]{
				{Value: 0, Label: "列表"},
				{Value: 1, Label: "详情"},
				{Value: 2, Label: "首页"},
			}, client.inspectorTabSig.Get, client.inspectorTabSig.Set, true, true),
			box(fill),
			pillIcon(client.cx, "收起侧栏  Q", lucide.X, nil, colors.Muted, client.toggleQueue),
		},
	}

	body := core.Dynamic(func(*core.Scope) core.Node {
		switch client.inspectorTabSig.Get() {
		case 1:
			return client.inspectorDetailTab()
		case 2:
			return client.inspectorHomeTab()
		default:
			return client.inspectorPlaylistTab()
		}
	})

	return core.View{
		TestID: "side-inspector",
		Style: core.Style{
			Width:   core.Pt(304),
			Borders: core.Edges{Left: 1},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:   colors.Surface(),
				BorderColors: core.EdgeColors{Left: colors.Line()},
			}
		},
		Children: []core.Node{header, body},
	}
}

// inspectorPlaylistTab renders category/page chips, search bar, and virtualized playlist.
func (client *app) inspectorPlaylistTab() core.Node {
	colors := ui.ColorsOf(client.cx)

	catStrip := core.Dynamic(func(*core.Scope) core.Node {
		_ = client.sourceRev.Get()
		if client.store == nil || (len(client.folders) == 0 && client.dir == ".") {
			return nil
		}
		var chips []core.Node
		if client.dir != "." {
			chips = append(chips, pillActionChip(client.cx, "返回全部", false, func() {
				client.scan(client.store, ".")
			}))
		}
		maxShown := min(len(client.folders), 12)
		for i := 0; i < maxShown; i++ {
			f := client.folders[i]
			chips = append(chips, pillActionChip(client.cx, f.Name, client.dir == f.ID, func() {
				client.scan(client.store, f.ID)
			}))
		}
		return core.Scroll{
			Horizontal: true,
			Style: core.Style{
				Height:  core.Pt(34),
				Padding: core.Edges{Left: 10, Right: 10, Top: 2, Bottom: 4},
			},
			Children: []core.Node{
				box(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, chips...),
			},
		}
	})

	searchBox := box(
		core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Edges{Top: 4, Bottom: 4, Left: 10, Right: 10}},
		ui.Input{
			Placeholder: "筛选当前列表…",
			Value:       client.searchSig.Get,
			OnChange: func(v string) {
				client.searchSig.Set(v)
				client.rebuild()
			},
			Style: fill.Merge(core.Style{
				Height:       core.Pt(32),
				CornerRadius: 16,
			}),
		},
		pillIcon(client.cx, "排序与设置  S", lucide.ListFilter, nil, colors.Muted, func() { client.show("sort") }),
	)

	return box(fill, searchBox, catStrip, client.virtualQueueList(&client.queueRef))
}

// inspectorDetailTab displays full post metadata, caption text, resolution/maximize metrics,
// clickable list of all photos/videos in the active group, and live customizable plugin parameters.
func (client *app) inspectorDetailTab() core.Node {
	colors := ui.ColorsOf(client.cx)
	return core.Scroll{
		Style: fill.Merge(core.Style{Padding: core.Edges{Top: 8, Left: 12, Right: 12, Bottom: 18}}),
		Children: []core.Node{
			core.Dynamic(func(*core.Scope) core.Node {
				_ = client.listRev.Get()
				_ = client.rowSig.Get()
				_ = client.colSig.Get()
				_ = client.sourceRev.Get()
				_ = client.favRev.Get()
				aspect := client.engine.mediaAspect.Get()

				var nodes []core.Node
				item := client.selected()

				if item.ID != "" {
					rowIdx := client.pos.Row
					var batch group
					if rowIdx >= 0 && rowIdx < len(client.groups) {
						batch = client.groups[rowIdx]
					}
					dimLabel := "自适应"
					if aspect > 1.08 {
						dimLabel = fmt.Sprintf("横屏 %.2f:1 · 最大化", aspect)
					} else if aspect > 0 {
						dimLabel = fmt.Sprintf("竖屏 1:%.2f · 无裁剪最大化", 1.0/aspect)
					}
					if buf := client.engine.shown(); buf != nil {
						if buf.kind == source.Image && buf.frame.GetUntracked() != nil {
							b := buf.frame.GetUntracked().Bounds()
							if b.Dx() > 0 && b.Dy() > 0 {
								dimLabel = fmt.Sprintf("%d × %d · %s", b.Dx(), b.Dy(), dimLabel)
							}
						} else if buf.kind == source.Video {
							if vw, vh := buf.video.resolution(); vw > 0 && vh > 0 {
								dimLabel = fmt.Sprintf("%d × %d · 视频", vw, vh)
							}
						}
					}

					var badgeNodes []core.Node
					badgeNodes = append(badgeNodes, infoPill(client.cx, dimLabel, true))
					if item.Author != "" {
						badgeNodes = append(badgeNodes, infoPill(client.cx, item.Author, false))
					}
					if len(batch) > 1 {
						badgeNodes = append(badgeNodes, infoPill(client.cx, fmt.Sprintf("第 %d/%d 项", client.pos.Column+1, len(batch)), false))
					}
					for _, t := range item.Tags {
						if len(badgeNodes) >= 6 {
							break
						}
						if strings.TrimSpace(t) != "" {
							badgeNodes = append(badgeNodes, infoPill(client.cx, "#"+t, false))
						}
					}

					metaChildren := []core.Node{
						core.Text{
							Content:   item.Name,
							Style:     core.Style{FontSize: 15, FontWeight: ui.Semibold, LineHeight: 21},
							StyleFunc: ui.Colored(colors.Text),
						},
						core.View{
							Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
							Children: badgeNodes,
						},
					}
					if strings.TrimSpace(item.Desc) != "" {
						metaChildren = append(metaChildren, core.Text{
							Content:   strings.TrimSpace(item.Desc),
							Style:     core.Style{FontSize: 12.5, LineHeight: 19},
							StyleFunc: ui.Colored(colors.Muted),
						})
					}
					nodes = append(nodes, inspectorCard(client.cx, metaChildren...))

					// Interactive attachments / group items list
					if len(batch) > 1 {
						var attNodes []core.Node
						attNodes = append(attNodes, ui.Text(fmt.Sprintf("本组媒体 (%d)", len(batch)), 12, ui.Semibold, colors.Muted))
						for i, sub := range batch {
							colIdx := i
							sItem := sub
							isCur := colIdx == client.pos.Column
							icon := lucide.Image
							if sItem.Kind == source.Video {
								icon = lucide.Play
							}
							attNodes = append(attNodes, core.View{
								Style: core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Padding:      core.Symmetric(6, 8),
									Gap:          8,
									CornerRadius: 8,
								},
								StyleFunc: func() core.Style {
									if isCur {
										return core.Style{Background: ui.TintsOf(client.cx).Accent()}
									}
									return hoverStyle(client.cx)
								},
								OnPress: func(core.PressEvent) {
									client.jumpTo(rowIdx, colIdx)
								},
								Children: []core.Node{
									ui.Icon(icon, 13, func() core.Color {
										if isCur {
											return colors.Accent()
										}
										return colors.Muted()
									}),
									core.Text{
										Content:       fmt.Sprintf("%02d  %s", colIdx+1, sItem.Name),
										MaxLines:      1,
										EllipsizeMode: core.EllipsizeMiddle,
										StyleFunc: func() core.Style {
											c := colors.Text()
											if isCur {
												c = colors.Accent()
											}
											return core.Style{FontSize: 12.5, Color: c, FlexShrink: core.Shrink(1)}
										},
									},
								},
							})
						}
						nodes = append(nodes, inspectorCard(client.cx, attNodes...))
					}
				} else {
					nodes = append(nodes, inspectorCard(client.cx,
						ui.Text("暂未选择媒体", 13.5, ui.Semibold, colors.Text),
						core.Text{Content: "打开本地文件夹或从首页选择预置订阅，即可在这里查看正文说明、原图分辨率与多图/视频附件。", Style: core.Style{FontSize: 12, LineHeight: 18}, StyleFunc: ui.Colored(colors.Muted)},
					))
				}

				// Customizable parameters section when active source is an afp1 plugin
				if afpSrc, ok := client.store.(*plugin.AFPMediaSource); ok {
					m := afpSrc.Manifest()
					activeParams := afpSrc.ActiveParams()
					for k, v := range activeParams {
						if client.pluginParamDrafts[m.ID] == nil {
							client.pluginParamDrafts[m.ID] = map[string]string{}
						}
						if _, exists := client.pluginParamDrafts[m.ID][k]; !exists {
							client.pluginParamDrafts[m.ID][k] = v
						}
					}
					specs := m.Inputs
					if len(specs) == 0 {
						specs = []plugin.InputSpec{{Name: "query", Label: "搜索关键词（可选）"}}
					}
					paramNodes := []core.Node{
						ui.Text("参数定制 · "+m.Name, 12.5, ui.Semibold, colors.Text),
					}
					for _, sp := range specs {
						field := sp
						curVal := client.paramsForPlugin(m.ID)[field.Name]
						paramNodes = append(paramNodes, ui.Input{
							Placeholder:  field.Label,
							DefaultValue: curVal,
							OnChange:     func(v string) { client.setPluginParamDraft(m.ID, field.Name, v) },
							Style:        core.Style{Height: core.Pt(34)},
						})
					}
					paramNodes = append(paramNodes, box(
						core.Style{Direction: core.Row, Gap: 8},
						ui.Button{
							Text:    "应用参数并刷新",
							Icon:    lucide.RefreshCw,
							Variant: ui.ButtonPrimary,
							Flex:    1,
							OnPress: func() {
								client.openPluginWithParams(m.ID, client.paramsForPlugin(m.ID))
							},
						},
						ui.Button{
							Text:    "置顶首页",
							Variant: ui.ButtonSecondary,
							OnPress: func() {
								client.pinHomePlugin(m.ID, client.paramsForPlugin(m.ID))
							},
						},
					))
					nodes = append(nodes, inspectorCard(client.cx, paramNodes...))
				}

				return core.View{Style: core.Style{Gap: 10}, Children: nodes}
			}),
		},
	}
}

// inspectorHomeTab renders Home subscriptions, custom creator/plugin management, and source switching inside the side drawer.
func (client *app) inspectorHomeTab() core.Node {
	colors := ui.ColorsOf(client.cx)
	return core.Scroll{
		Style: fill.Merge(core.Style{Padding: core.Edges{Top: 8, Left: 12, Right: 12, Bottom: 18}}),
		Children: []core.Node{
			core.Dynamic(func(*core.Scope) core.Node {
				_ = client.homeRev.Get()
				_ = client.pluginRev.Get()
				_ = client.sourceRev.Get()

				var nodes []core.Node

				// Quick custom cum.st / plugin creator input card
				cumDraft := client.paramsForPlugin(plugin.BuiltinCumPluginID)["creator_url"]
				nodes = append(nodes, inspectorCard(client.cx,
					ui.Text("快速订阅 cum.st 创作者", 12.5, ui.Semibold, colors.Text),
					ui.Input{
						Placeholder:  "https://cum.st/creators/patreon/6255090",
						DefaultValue: cumDraft,
						OnChange:     func(v string) { client.setPluginParamDraft(plugin.BuiltinCumPluginID, "creator_url", v) },
						Style:        core.Style{Height: core.Pt(34)},
					},
					box(
						core.Style{Direction: core.Row, Gap: 8},
						ui.Button{
							Text:    "立即打开",
							Icon:    lucide.Play,
							Variant: ui.ButtonPrimary,
							Flex:    1,
							OnPress: func() {
								client.openPluginWithParams(plugin.BuiltinCumPluginID, client.paramsForPlugin(plugin.BuiltinCumPluginID))
							},
						},
						ui.Button{
							Text:    "添加到首页",
							Icon:    lucide.Plus,
							Variant: ui.ButtonSecondary,
							OnPress: func() {
								client.pinHomePlugin(plugin.BuiltinCumPluginID, client.paramsForPlugin(plugin.BuiltinCumPluginID))
							},
						},
					),
				))

				// Pinned Home items
				if len(client.prefs.HomePins) > 0 {
					pinChildren := []core.Node{
						ui.Text(fmt.Sprintf("首页订阅与置顶 (%d)", len(client.prefs.HomePins)), 12, ui.Semibold, colors.Muted),
					}
					for _, p := range client.prefs.HomePins {
						pin := p
						pinChildren = append(pinChildren, core.View{
							Style: core.Style{
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Padding:      core.Symmetric(8, 8),
								Gap:          8,
								CornerRadius: 10,
							},
							StyleFunc: func() core.Style { return hoverStyle(client.cx) },
							OnPress:   func(core.PressEvent) { client.openHomePin(pin) },
							Children: []core.Node{
								ui.Icon(lucide.Sparkles, 14, colors.Accent),
								box(
									fill.Merge(core.Style{Gap: 2}),
									core.Text{Content: pin.Title, MaxLines: 1, EllipsizeMode: core.EllipsizeTail, Style: core.Style{FontSize: 13, FontWeight: ui.Medium}, StyleFunc: ui.Colored(colors.Text)},
									core.Text{Content: pin.Sub, MaxLines: 1, EllipsizeMode: core.EllipsizeMiddle, Style: core.Style{FontSize: 11}, StyleFunc: ui.Colored(colors.Muted)},
								),
								pillIcon(client.cx, "移除置顶", lucide.X, nil, colors.Muted, func() { client.removeHomePin(pin.ID) }),
							},
						})
					}
					nodes = append(nodes, inspectorCard(client.cx, pinChildren...))
				}

				// Active & recent sources
				srcChildren := []core.Node{
					ui.Text("媒体源与快速工具", 12, ui.Semibold, colors.Muted),
					box(
						core.Style{Direction: core.Row, Gap: 8},
						ui.Button{Text: "本地文件夹", Icon: lucide.FolderOpen, Variant: ui.ButtonSecondary, Flex: 1, OnPress: client.pickDirectory},
						ui.Button{Text: "插件市场", Icon: lucide.Sparkles, Variant: ui.ButtonSecondary, Flex: 1, OnPress: func() { client.show("plugins") }},
					),
				}
				for _, s := range client.sources {
					st := s
					active := client.store == st
					srcChildren = append(srcChildren, core.View{
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Padding:      core.Symmetric(7, 8),
							Gap:          8,
							CornerRadius: 8,
						},
						StyleFunc: func() core.Style {
							if active {
								return core.Style{Background: ui.TintsOf(client.cx).Accent()}
							}
							return hoverStyle(client.cx)
						},
						OnPress: func(core.PressEvent) { client.scan(st, ".") },
						Children: []core.Node{
							ui.Icon(lucide.Folder, 14, func() core.Color {
								if active {
									return colors.Accent()
								}
								return colors.Muted()
							}),
							core.Text{
								Content:       st.Title(),
								MaxLines:      1,
								EllipsizeMode: core.EllipsizeMiddle,
								StyleFunc: func() core.Style {
									c := colors.Text()
									if active {
										c = colors.Accent()
									}
									return core.Style{FontSize: 12.5, Color: c, FlexShrink: core.Shrink(1)}
								},
							},
						},
					})
				}
				for _, pathStr := range client.prefs.Local {
					lp := pathStr
					srcChildren = append(srcChildren, core.View{
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Padding:      core.Symmetric(6, 8),
							Gap:          8,
							CornerRadius: 8,
						},
						StyleFunc: func() core.Style { return hoverStyle(client.cx) },
						OnPress:   func(core.PressEvent) { client.openPath(lp) },
						Children: []core.Node{
							ui.Icon(lucide.Clock, 13, colors.Muted),
							core.Text{
								Content:       filepath.Base(lp),
								MaxLines:      1,
								EllipsizeMode: core.EllipsizeMiddle,
								Style:         core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)},
								StyleFunc:     ui.Colored(colors.Text),
							},
						},
					})
				}
				nodes = append(nodes, inspectorCard(client.cx, srcChildren...))

				return core.View{Style: core.Style{Gap: 10}, Children: nodes}
			}),
		},
	}
}

// homeWelcomeView renders the clean Home Management hub on the stage when no media is active.
func (client *app) homeWelcomeView() core.Node {
	colors := ui.ColorsOf(client.cx)
	_ = client.homeRev.Get()
	_ = client.pluginRev.Get()

	badgeBox := core.View{
		Style: core.Style{
			Width:          core.Pt(52),
			Height:         core.Pt(52),
			CornerRadius:   16,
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
		Children: []core.Node{glyph(lucide.Flower(), 26, core.RGB(0xffffff))},
	}

	var pinRows []core.Node
	for _, p := range client.prefs.HomePins {
		pin := p
		pinRows = append(pinRows, core.View{
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Padding:      core.Symmetric(9, 12),
				Gap:          10,
				CornerRadius: 12,
				BorderWidth:  1,
			},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}.Merge(hoverStyle(client.cx))
			},
			OnPress: func(core.PressEvent) { client.openHomePin(pin) },
			Children: []core.Node{
				ui.Icon(lucide.Sparkles, 16, colors.Accent),
				box(
					fill.Merge(core.Style{Gap: 2}),
					core.Text{Content: pin.Title, MaxLines: 1, EllipsizeMode: core.EllipsizeTail, Style: core.Style{FontSize: 13.5, FontWeight: ui.Semibold}, StyleFunc: ui.Colored(colors.Text)},
					core.Text{Content: pin.Sub, MaxLines: 1, EllipsizeMode: core.EllipsizeMiddle, Style: core.Style{FontSize: 11.5}, StyleFunc: ui.Colored(colors.Muted)},
				),
				ui.Icon(lucide.Play, 15, colors.Accent),
				pillIcon(client.cx, "移除置顶", lucide.X, nil, colors.Muted, func() { client.removeHomePin(pin.ID) }),
			},
		})
	}

	cumDraft := client.paramsForPlugin(plugin.BuiltinCumPluginID)["creator_url"]
	customRow := box(
		core.Style{Direction: core.Row, Gap: 8},
		ui.Input{
			Placeholder:  "输入任意 cum.st 创作者地址（默认 patreon/6255090）",
			DefaultValue: cumDraft,
			OnChange:     func(v string) { client.setPluginParamDraft(plugin.BuiltinCumPluginID, "creator_url", v) },
			Style:        fill.Merge(core.Style{Height: core.Pt(36)}),
		},
		ui.Button{
			Text:    "打开",
			Icon:    lucide.Play,
			Variant: ui.ButtonPrimary,
			OnPress: func() {
				client.openPluginWithParams(plugin.BuiltinCumPluginID, client.paramsForPlugin(plugin.BuiltinCumPluginID))
			},
		},
	)

	actions := box(
		core.Style{Direction: core.Row, Gap: 10},
		ui.Button{Text: "打开文件夹", Icon: lucide.FolderOpen, Variant: ui.ButtonSecondary, Flex: 1, OnPress: client.pickDirectory},
		ui.Button{Text: "通用插件市场", Icon: lucide.Sparkles, Variant: ui.ButtonSecondary, Flex: 1, OnPress: func() { client.show("plugins") }},
	)

	children := []core.Node{
		box(
			core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
			badgeBox,
			box(
				fill.Merge(core.Style{Gap: 3}),
				title(client.cx, "AcayFlower", 20, colors.Text),
				core.Text{
					Content:   "原生全能媒体客户端 · 通用 afp1 插件 · 无裁剪竖/横屏自适应最大化",
					MaxLines:  2,
					Style:     core.Style{FontSize: 12, LineHeight: 17},
					StyleFunc: ui.Colored(colors.Muted),
				},
			),
		),
	}
	if len(pinRows) > 0 {
		children = append(children,
			ui.Text("首页订阅与置顶", 12, ui.Semibold, colors.Muted),
			box(core.Style{Gap: 6}, pinRows...),
		)
	}
	children = append(children, customRow, actions)

	card := core.View{
		Style: core.Style{
			Padding:  core.Symmetric(22, 24),
			Gap:      12,
			Width:    core.Pct(100),
			MaxWidth: core.Pt(460),
		},
		StyleFunc: func() core.Style { return client.modalSurfaceStyle(22) },
		Children:  children,
	}
	return box(layer().Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24)}), card)
}

func inspectorCard(cx *core.Scope, children ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{
			Padding:      core.All(12),
			CornerRadius: 12,
			BorderCurve:  core.BorderCurveContinuous,
			BorderWidth:  1,
			Gap:          8,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Raised(), BorderColor: colors.Border()}
		},
		Children: children,
	}
}

func infoPill(cx *core.Scope, text string, accent bool) core.Node {
	colors := ui.ColorsOf(cx)
	tints := ui.TintsOf(cx)
	return core.View{
		Style: core.Style{
			Padding:      core.Symmetric(3, 8),
			CornerRadius: 8,
		},
		StyleFunc: func() core.Style {
			if accent {
				return core.Style{Background: tints.Accent()}
			}
			return core.Style{Background: colors.Inset()}
		},
		Children: []core.Node{
			core.Text{
				Content: text,
				MaxLines: 1,
				StyleFunc: func() core.Style {
					c := colors.Muted()
					if accent {
						c = colors.Accent()
					}
					return core.Style{FontSize: 11, FontWeight: ui.Medium, Color: c}
				},
			},
		},
	}
}

func pillActionChip(cx *core.Scope, text string, active bool, press func()) core.Node {
	colors := ui.ColorsOf(cx)
	tints := ui.TintsOf(cx)
	return core.View{
		Style: core.Style{
			Padding:      core.Symmetric(4, 10),
			CornerRadius: 13,
			BorderWidth:  1,
		},
		StyleFunc: func() core.Style {
			if active {
				return core.Style{Background: tints.Accent(), BorderColor: colors.Accent()}
			}
			return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}.Merge(hoverStyle(cx))
		},
		OnPress: func(core.PressEvent) { press() },
		Children: []core.Node{
			core.Text{
				Content:  text,
				MaxLines: 1,
				StyleFunc: func() core.Style {
					c := colors.Text()
					if active {
						c = colors.Accent()
					}
					return core.Style{FontSize: 11.5, FontWeight: ui.Medium, Color: c}
				},
			},
		},
	}
}
