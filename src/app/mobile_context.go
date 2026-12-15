package app

import (
	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func (client *app) mobileExploreBody(stageSize *core.Signal[core.Size], scroll *core.Ref) core.Node {
	return core.View{
		Style: fill,
		OnLayout: func(bounds core.Bounds) {
			stageSize.Set(bounds.Size)
		},
		Children: []core.Node{
			core.Dynamic(func(*core.Scope) core.Node {
				_ = client.sourceRev.Get()
				return client.mobileExploreHeader()
			}),
			core.Dynamic(func(*core.Scope) core.Node {
				_ = client.listRev.Get()
				_ = client.sourceRev.Get()
				if client.shelf != nil {
					return client.seriesView(client.shelf)
				}
				if client.store == nil {
					return client.homeWelcomeView()
				}
				if len(client.groups) == 0 {
					return client.emptyState()
				}
				return client.masonryView(stageSize, scroll)
			}),
		},
	}
}

func (client *app) mobileExploreHeader() core.Node {
	profile := client.activeSourceProfile()
	colors := ui.ColorsOf(client.cx)
	var rows []core.Node
	if profile.Capabilities.FileTree {
		rows = append(rows, core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Top: 8, Left: 12, Right: 12}},
			Children: []core.Node{
				core.Text{
					Content:       client.navigationTitle(),
					MaxLines:      1,
					EllipsizeMode: core.EllipsizeMiddle,
					Style:         core.Style{FontSize: 14, FontWeight: ui.Semibold, FlexShrink: core.Shrink(1)},
					StyleFunc:     ui.Colored(colors.Text),
				},
				core.View{Style: fill},
			},
		})
	}
	if profile.Capabilities.FileTree {
		rows = append(rows, box(
			core.Style{Direction: core.Row, Gap: 8, Padding: core.Edges{Left: 12, Right: 12}},
			ui.Button{Text: "子目录", Icon: lucide.FolderTree, Variant: ui.ButtonSecondary, Flex: 1, OnPress: func() { client.show("folders") }},
			ui.Button{Text: "刷新", Icon: lucide.RefreshCw, Variant: ui.ButtonSecondary, OnPress: func() { client.scan(client.store, client.dir) }},
		))
	}
	if profile.Capabilities.AppendItems {
		rows = append(rows, box(
			core.Style{Direction: core.Row, Gap: 8, Padding: core.Edges{Left: 12, Right: 12}},
			ui.Button{Text: "追加照片/文件", Icon: lucide.Plus, Variant: ui.ButtonSecondary, Flex: 1, OnPress: func() {
				if profile.Kind == SourcePhotos {
					client.album()
				} else {
					client.pickFiles(false)
				}
			}},
		))
	}
	if profile.Capabilities.RemoteSearch {
		rows = append(rows, box(
			core.Style{Padding: core.Edges{Left: 12, Right: 12, Top: 4}, Gap: 6},
			client.sourceSearchInput(),
		))
	}
	if profile.Capabilities.Categories {
		if browser, ok := client.store.(source.CategoryBrowser); ok {
			categories := browser.Categories()
			if len(categories) > 0 {
				var chips []core.Node
				for _, category := range categories {
					item := category
					chips = append(chips, pillActionChip(client.cx, item.Name, client.sourceState().CategoryID == item.ID, func() {
						client.browseCategory(item.ID)
					}))
				}
				rows = append(rows, core.Scroll{
					Horizontal: true,
					Style:      core.Style{Height: core.Pt(36), Padding: core.Edges{Left: 12, Right: 12}},
					Children:   []core.Node{box(core.Style{Direction: core.Row, Gap: 6}, chips...)},
				})
			}
		}
	}
	if profile.Capabilities.SeriesShelf {
		rows = append(rows, box(
			core.Style{Direction: core.Row, Gap: 8, Padding: core.Edges{Left: 12, Right: 12}},
			ui.Button{Text: "选择短剧目录", Icon: lucide.FolderOpen, Variant: ui.ButtonSecondary, Flex: 1, OnPress: client.pickSeriesRoot},
		))
	}
	if len(rows) == 0 {
		return nil
	}
	return core.View{TestID: "mobile-explore-header", Style: core.Style{Gap: 6}, Children: rows}
}
