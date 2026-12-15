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

func (client *app) localHomeCards() []homeSourceSnapshot {
	cards := make([]homeSourceSnapshot, 0, len(client.prefs.Local))
	byKey := make(map[string]homeSourceSnapshot, len(client.homeCards))
	for _, card := range client.homeCards {
		if card.Kind == "local" {
			byKey[card.SourceKey] = card
		}
	}
	for _, target := range client.prefs.Local {
		key := localSourceKey(target)
		card := byKey[key]
		card.SourceKey = key
		card.Target = target
		card.Kind = "local"
		if card.Title == "" {
			card.Title = filepath.Base(target)
		}
		if latest, ok := client.prefs.latestProgress(key); ok {
			card.Last = latest
		}
		cards = append(cards, card)
	}
	return cards
}

func formatProgressDuration(seconds float64) string {
	total := int(seconds)
	if total < 0 {
		total = 0
	}
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}

func progressSummary(progress MediaProgress) string {
	if progress.Key == "" {
		return "尚未播放"
	}
	if progress.Kind == string(source.Video) && progress.Duration > 0 {
		percent := int(progress.Position / progress.Duration * 100)
		if percent < 0 {
			percent = 0
		} else if percent > 100 {
			percent = 100
		}
		return fmt.Sprintf("%s · %d%% · %s / %s", progress.Name, percent,
			formatProgressDuration(progress.Position), formatProgressDuration(progress.Duration))
	}
	return progress.Name + " · 已浏览"
}

func (client *app) homeProgressBar(progress MediaProgress) core.Node {
	percent := 0.0
	if progress.Duration > 0 {
		percent = max(0, min(1, progress.Position/progress.Duration))
	} else if progress.Key != "" {
		percent = 1
	}
	return core.View{
		Style: core.Style{Height: core.Pt(4), Width: core.Pct(100), CornerRadius: 2},
		StyleFunc: func() core.Style {
			return core.Style{Background: ui.ColorsOf(client.cx).Inset()}
		},
		Children: []core.Node{core.View{
			Style:     core.Style{Height: core.Pt(4), Width: core.Pct(float32(percent * 100)), CornerRadius: 2},
			StyleFunc: ui.Filled(ui.ColorsOf(client.cx).Accent),
		}},
	}
}

func (client *app) localSourceRow(card homeSourceSnapshot) core.Node {
	colors := ui.ColorsOf(client.cx)
	return core.View{
		Role:  core.RoleButton,
		Label: card.Title,
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Padding:      core.Symmetric(8, 10),
			Gap:          10,
			CornerRadius: 10,
		},
		StyleFunc: func() core.Style { return hoverStyle(client.cx) },
		OnPress:   func(core.PressEvent) { client.openLocalBook(card.Target, card.Last) },
		Children: []core.Node{
			ui.Icon(lucide.HardDrive, 15, colors.Muted),
			box(
				fill.Merge(core.Style{Gap: 3}),
				core.Text{Content: card.Title, MaxLines: 1, EllipsizeMode: core.EllipsizeTail, Style: core.Style{FontSize: 13, FontWeight: ui.Medium}, StyleFunc: ui.Colored(colors.Text)},
				core.Text{Content: progressSummary(card.Last), MaxLines: 1, EllipsizeMode: core.EllipsizeMiddle, Style: core.Style{FontSize: 11, FontVariant: core.FontTabularNums}, StyleFunc: ui.Colored(colors.Muted)},
				client.homeProgressBar(card.Last),
			),
		},
	}
}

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
			}, client.inspectorTabSig.Get, client.inspectorTabSig.Set, true, true, core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}),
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
				client.refreshQueue()
			},
			Style: fill.Merge(core.Style{
				Height:       core.Pt(32),
				CornerRadius: 16,
			}),
		},
		pillIcon(client.cx, "目录排序", lucide.ListFilter, nil, colors.Muted, func() { client.show("librarySettings") }),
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
						attNodes = append(attNodes, core.Text{Content: fmt.Sprintf("本组媒体 (%d)", len(batch)), Style: core.Style{FontSize: 12, FontWeight: ui.Semibold, FontVariant: core.FontTabularNums}, StyleFunc: ui.Colored(colors.Muted)})
						for i, sub := range batch {
							colIdx := i
							sItem := sub
							isCur := colIdx == client.pos.Column
							icon := lucide.Image
							if sItem.Kind == source.Video {
								icon = lucide.Play
							}
							attNodes = append(attNodes, core.View{
								Role:  core.RoleButton,
								Label: sItem.Name,
								Style: core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Padding:      core.Symmetric(6, 8),
									Gap:          8,
									CornerRadius: 8,
								},
								StyleFunc: func() core.Style {
									s := hoverStyle(client.cx)
									if isCur {
										s.Background = ui.TintsOf(client.cx).Accent()
									}
									return s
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
											return core.Style{FontSize: 12.5, Color: c, FlexShrink: core.Shrink(1), FontVariant: core.FontTabularNums}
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
						core.Text{Content: "选择媒体后显示简介、分辨率与附件", Style: core.Style{FontSize: 12, LineHeight: 18}, StyleFunc: ui.Colored(colors.Muted)},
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
								client.openFeed(m.ID, client.paramsForPlugin(m.ID), true)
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

				if roots := client.seriesRootRows(); len(roots) > 0 {
					nodes = append(nodes, inspectorCard(client.cx, append([]core.Node{ui.Text("本地短剧", 12, ui.Semibold, colors.Muted)}, roots...)...))
				}

				// Pinned Home items
				if len(client.prefs.HomePins) > 0 {
					pinChildren := []core.Node{
						core.Text{Content: fmt.Sprintf("首页订阅与置顶 (%d)", len(client.prefs.HomePins)), Style: core.Style{FontSize: 12, FontWeight: ui.Semibold, FontVariant: core.FontTabularNums}, StyleFunc: ui.Colored(colors.Muted)},
					}
					for _, p := range client.prefs.HomePins {
						pin := p
						pinChildren = append(pinChildren, core.View{
							Role:  core.RoleButton,
							Label: pin.Title,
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
						ui.Button{Text: "本地短剧", Icon: lucide.Clapperboard, Variant: ui.ButtonSecondary, Flex: 1, OnPress: client.pickSeriesRoot},
					),
					box(
						core.Style{Direction: core.Row, Gap: 8},
						ui.Button{Text: "系统相册", Icon: lucide.Images, Variant: ui.ButtonSecondary, Flex: 1, OnPress: client.album},
						ui.Button{Text: "全部媒体源", Icon: lucide.FolderKanban, Variant: ui.ButtonSecondary, Flex: 1, OnPress: func() { client.show("sources") }},
					),
				}
				sourceKeys := make(map[string]bool, len(client.sources))
				for _, s := range client.sources {
					st := s
					sourceKeys[st.Key()] = true
					active := client.store == st
					srcChildren = append(srcChildren, core.View{
						Role:  core.RoleButton,
						Label: st.Title(),
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Padding:      core.Symmetric(7, 8),
							Gap:          8,
							CornerRadius: 8,
						},
						StyleFunc: func() core.Style {
							s := hoverStyle(client.cx)
							if active {
								s.Background = ui.TintsOf(client.cx).Accent()
							}
							return s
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
				for _, card := range client.localHomeCards() {
					if sourceKeys[card.SourceKey] {
						continue
					}
					srcChildren = append(srcChildren, client.localSourceRow(card))
				}
				nodes = append(nodes, inspectorCard(client.cx, srcChildren...))

				return core.View{Style: core.Style{Gap: 10}, Children: nodes}
			}),
		},
	}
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
				Content:  text,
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
		Role:  core.RoleButton,
		Label: text,
		Style: core.Style{
			Padding:      core.Symmetric(4, 10),
			CornerRadius: 13,
			BorderWidth:  1,
		},
		StyleFunc: func() core.Style {
			s := hoverStyle(cx)
			if active {
				return core.Style{Background: tints.Accent(), BorderColor: colors.Accent(), FocusVisible: s.FocusVisible}
			}
			return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}.Merge(s)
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
