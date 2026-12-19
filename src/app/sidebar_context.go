package app

import (
	"strings"

	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func (client *app) sidebarContextSection() core.Node {
	return core.Dynamic(func(*core.Scope) core.Node {
		_ = client.sourceRev.Get()
		_ = client.homeRev.Get()
		_ = client.browseLoading.Get()
		profile := client.activeSourceProfile()
		expanded := client.sidebarExpanded.Get()
		if profile.Kind == SourceHome {
			return client.sidebarHomeContext(expanded)
		}
		return client.sidebarSourceContext(profile, expanded)
	})
}

func (client *app) sidebarHomeContext(expanded bool) core.Node {
	var actions []core.Node
	actions = append(actions,
		sidebarAction(client.cx, "本地短剧", lucide.Clapperboard, false, expanded, client.localMode),
		sidebarAction(client.cx, "打开本地文件夹", lucide.FolderOpen, false, expanded, client.pickDirectory),
		sidebarAction(client.cx, "添加系统相册", lucide.Images, false, expanded, client.album),
	)
	if expanded {
		if pins := client.prefs.HomePins; len(pins) > 0 {
			actions = append(actions, core.View{
				Style: core.Style{Padding: core.Edges{Top: 8, Left: 12, Right: 12}},
				Children: []core.Node{
					core.Text{Content: "已置顶", Style: core.Style{FontSize: 11, FontWeight: ui.Semibold}, StyleFunc: ui.Colored(ui.ColorsOf(client.cx).Muted)},
				},
			})
			for _, pin := range pins[:min(3, len(pins))] {
				p := pin
				icon := lucide.Sparkles
				if p.Kind == "local" {
					icon = lucide.FolderOpen
				}
				actions = append(actions, sidebarAction(client.cx, p.Title, icon, false, true, func() { client.openHomePin(p) }))
			}
		}
	}
	return core.View{TestID: "sidebar-home-context", Style: core.Style{Gap: 4}, Children: actions}
}

func (client *app) sidebarSourceContext(profile SourceProfile, expanded bool) core.Node {
	colors := ui.ColorsOf(client.cx)
	var actions []core.Node
	if expanded {
		actions = append(actions, core.View{
			Style: core.Style{Padding: core.Edges{Top: 6, Left: 12, Right: 12, Bottom: 2}},
			Children: []core.Node{core.Text{
				Content:       profile.Title,
				MaxLines:      1,
				EllipsizeMode: core.EllipsizeMiddle,
				Style:         core.Style{FontSize: 11, FontWeight: ui.Semibold},
				StyleFunc:     ui.Colored(colors.Muted),
			}},
		})
	}
	if profile.Capabilities.FeedHome {
		actions = append(actions, sidebarAction(client.cx, "推荐首页", lucide.House, client.browseMode == "home", expanded, client.browseHome))
	}
	if profile.Capabilities.SeriesShelf {
		actions = append(actions, sidebarAction(client.cx, "剧集书架", lucide.Clapperboard, client.shelf != nil, expanded, client.localMode))
	}
	if profile.Capabilities.PlayFeed {
		actions = append(actions, sidebarAction(client.cx, "播放  G", lucide.Play, !client.gridMode.Get() && client.filterSig.Get() == "", expanded, func() {
			client.filterSig.Set("")
			client.refreshQueue()
			client.setGridMode(false)
		}))
	}
	if profile.Capabilities.MasonryGrid {
		actions = append(actions, sidebarAction(client.cx, "瀑布流探索  G", lucide.LayoutGrid, client.gridMode.Get(), expanded, func() {
			client.filterSig.Set("")
			client.refreshQueue()
			client.setGridMode(true)
		}))
	}
	if profile.Capabilities.FileTree {
		actions = append(actions, sidebarAction(client.cx, "目录文件树", lucide.FolderTree, client.treeActive, expanded, func() {
			if !client.sidebarExpanded.GetUntracked() {
				client.toggleSidebarExpanded()
			}
			client.treeActive = true
			client.loadTreeDirectory(".")
		}))
	}
	if profile.Capabilities.Categories {
		actions = append(actions, sidebarAction(client.cx, "分类频道", lucide.ListTree, client.browseMode == "category", expanded, func() {
			if !client.sidebarExpanded.GetUntracked() {
				client.toggleSidebarExpanded()
			}
		}))
	}
	if profile.Capabilities.RemoteSearch {
		actions = append(actions, sidebarAction(client.cx, "站内搜索  ⌘K", lucide.Search, client.browseMode == "search", expanded, client.focusSourceSearch))
	}
	actions = append(actions,
		sidebarAction(client.cx, "当前源收藏", lucide.Heart, client.filterSig.GetUntracked() == "收藏", expanded, func() { client.setFilter("收藏") }),
		sidebarAction(client.cx, "当前源历史", lucide.Clock, client.filterSig.GetUntracked() == "历史", expanded, func() { client.setFilter("历史") }),
	)
	if profile.Capabilities.RefreshSource {
		actions = append(actions, sidebarAction(client.cx, "重新扫描", lucide.RefreshCw, false, expanded, func() {
			if client.store != nil {
				client.scan(client.store, client.dir)
			}
		}))
	}
	if expanded && profile.Capabilities.FileTree {
		actions = append(actions, client.directoryTreeList())
	}
	if expanded && profile.Capabilities.Categories {
		actions = append(actions, client.sidebarCategoryList())
	}
	if expanded && profile.Capabilities.RemoteSearch {
		actions = append(actions, box(
			core.Style{Padding: core.Edges{Left: 10, Right: 10, Top: 4}, Gap: 6},
			client.sourceSearchInput(),
			client.sidebarRecentSearches(),
		))
	}
	return core.View{TestID: "sidebar-source-context", Style: core.Style{Gap: 4}, Children: actions}
}

func (client *app) sidebarCategoryList() core.Node {
	browser, ok := client.store.(source.CategoryBrowser)
	if !ok {
		return nil
	}
	categories := browser.Categories()
	if len(categories) == 0 {
		return nil
	}
	var rows []core.Node
	for _, category := range categories {
		item := category
		rows = append(rows, sidebarAction(client.cx, item.Name, lucide.ListTree, client.sourceState().CategoryID == item.ID, true, func() {
			client.browseCategory(item.ID)
		}))
	}
	return core.View{TestID: "sidebar-categories", Style: core.Style{Gap: 2}, Children: rows}
}

func (client *app) sidebarRecentSearches() core.Node {
	state := client.sourceState()
	if len(state.RecentSearch) == 0 {
		return nil
	}
	var rows []core.Node
	for _, value := range state.RecentSearch[:min(3, len(state.RecentSearch))] {
		text := strings.TrimSpace(value)
		rows = append(rows, sidebarAction(client.cx, text, lucide.Clock, false, true, func() {
			client.browseSearch(text)
		}))
	}
	return core.View{TestID: "source-recent-searches", Style: core.Style{Gap: 2}, Children: rows}
}
