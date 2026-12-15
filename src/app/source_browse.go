package app

import (
	"context"
	"errors"
	"path"
	"strings"

	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func (client *app) beginBrowse() (context.Context, uint64) {
	if client.browseCancel != nil {
		client.browseCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	client.browseCancel = cancel
	client.browseID++
	client.browseLoading.Set(true)
	return ctx, client.browseID
}

func (client *app) finishBrowse(id uint64) {
	if id != client.browseID {
		return
	}
	client.browseLoading.Set(false)
}

func (client *app) browseHome() {
	store := client.store
	if store == nil {
		client.goHome()
		return
	}
	client.updateSourceState(func(state *sourceViewState) {
		state.CategoryID = ""
		state.Search = ""
	})
	ctx, id := client.beginBrowse()
	go func() {
		page, err := store.List(ctx, ".")
		client.cx.Post(func() {
			if id != client.browseID || store != client.store {
				return
			}
			client.finishBrowse(id)
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					client.toast(ui.ToastError, "无法载入推荐首页", err.Error())
				}
				return
			}
			items := make([]source.Item, 0, len(page))
			for _, item := range page {
				if item.Kind != source.Folder {
					items = append(items, item)
				}
			}
			client.applyBrowseItems(items, false)
			client.browseMode = "home"
			client.browseKey = ""
			client.browsePage = 1
			client.browseHasMore = false
		})
	}()
}

func (client *app) browseCategory(categoryID string) {
	browser, ok := client.store.(source.CategoryBrowser)
	if !ok {
		return
	}
	categoryID = strings.TrimSpace(categoryID)
	if categoryID == "" {
		client.browseHome()
		return
	}
	client.updateSourceState(func(state *sourceViewState) {
		state.CategoryID = categoryID
		state.Search = ""
	})
	store := client.store
	ctx, id := client.beginBrowse()
	go func() {
		page, err := browser.LoadCategory(ctx, categoryID, 1)
		client.cx.Post(func() {
			if id != client.browseID || store != client.store {
				return
			}
			client.finishBrowse(id)
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					client.toast(ui.ToastError, "分类加载失败", err.Error())
				}
				if client.browseAutoplay {
					client.browseAutoplay = false
					client.play()
				}
				return
			}
			client.applyBrowseItems(page.Items, false)
			client.browseMode = "category"
			client.browseKey = categoryID
			client.browsePage = 1
			client.browseHasMore = page.HasMore
		})
	}()
}

func (client *app) browseSearch(keyword string) {
	searcher, ok := client.store.(source.Searcher)
	if !ok {
		return
	}
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		client.browseHome()
		return
	}
	client.updateSourceState(func(state *sourceViewState) {
		state.Search = keyword
		state.RecentSearch = recent(state.RecentSearch, keyword, 8)
	})
	store := client.store
	ctx, id := client.beginBrowse()
	go func() {
		page, err := searcher.Search(ctx, keyword, 1)
		client.cx.Post(func() {
			if id != client.browseID || store != client.store {
				return
			}
			client.finishBrowse(id)
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					client.toast(ui.ToastError, "站内搜索失败", err.Error())
				}
				if client.browseAutoplay {
					client.browseAutoplay = false
					client.play()
				}
				return
			}
			client.applyBrowseItems(page.Items, false)
			client.browseMode = "search"
			client.browseKey = keyword
			client.browsePage = 1
			client.browseHasMore = page.HasMore
		})
	}()
}

func (client *app) browseMore() {
	if !client.browseHasMore {
		return
	}
	nextPage := client.browsePage + 1
	switch client.browseMode {
	case "category":
		browser, ok := client.store.(source.CategoryBrowser)
		if !ok {
			return
		}
		store := client.store
		ctx, id := client.beginBrowse()
		go func() {
			page, err := browser.LoadCategory(ctx, client.browseKey, nextPage)
			client.cx.Post(func() {
				if id != client.browseID || store != client.store {
					return
				}
				client.finishBrowse(id)
				if err == nil {
					client.applyBrowseItems(page.Items, true)
					client.browsePage = nextPage
					client.browseHasMore = page.HasMore
				}
			})
		}()
	case "search":
		searcher, ok := client.store.(source.Searcher)
		if !ok {
			return
		}
		store := client.store
		ctx, id := client.beginBrowse()
		go func() {
			page, err := searcher.Search(ctx, client.browseKey, nextPage)
			client.cx.Post(func() {
				if id != client.browseID || store != client.store {
					return
				}
				client.finishBrowse(id)
				if err == nil {
					client.applyBrowseItems(page.Items, true)
					client.browsePage = nextPage
					client.browseHasMore = page.HasMore
				}
			})
		}()
	}
}

func (client *app) applyBrowseItems(items []source.Item, appendPage bool) {
	if appendPage {
		seen := make(map[string]bool, len(client.items)+len(items))
		merged := make([]source.Item, 0, len(client.items)+len(items))
		for _, item := range append(append([]source.Item(nil), client.items...), items...) {
			if seen[item.ID] {
				continue
			}
			seen[item.ID] = true
			merged = append(merged, item)
		}
		items = merged
	}
	client.items = items
	pref := client.pref()
	pref.Last = client.playing.ID
	client.groups, client.pos = arrange(client.items, pref, client.seed)
	client.filterSig.Set("")
	client.searchSig.Set("")
	client.refreshQueue()
	client.bumpSource()
	if client.browseAutoplay {
		client.browseAutoplay = false
		client.play()
	}
}

func (client *app) focusSourceSearch() {
	profile := client.activeSourceProfile()
	if !profile.Capabilities.RemoteSearch {
		return
	}
	if !client.sidebarExpanded.GetUntracked() && !mobileLayoutActive(client.cx) {
		client.sidebarExpanded.Set(true)
		client.prefs.SidebarExpanded = true
		client.persist()
	}
	client.treeActive = false
	client.sourceSearchRef.Focus()
}

func mobileLayoutActive(cx *core.Scope) bool {
	return !cx.Env().Desktop()
}

type directoryTreeRow struct {
	ID       string
	Name     string
	Depth    int
	Expanded bool
	Loading  bool
	Error    string
	Current  bool
}

func (client *app) directoryTreeRows() []directoryTreeRow {
	state := client.sourceState()
	var rows []directoryTreeRow
	var appendDir func(id, name string, depth int)
	appendDir = func(id, name string, depth int) {
		expanded := state.TreeExpanded[id]
		rows = append(rows, directoryTreeRow{
			ID:       id,
			Name:     name,
			Depth:    depth,
			Expanded: expanded,
			Loading:  state.TreeLoading[id],
			Error:    state.TreeErrors[id],
			Current:  client.dir == id,
		})
		if !expanded {
			return
		}
		children := state.TreeChildren[id]
		if id == "." && children == nil {
			children = client.folders
		}
		for _, child := range children {
			if child.Kind == source.Folder {
				appendDir(child.ID, child.Name, depth+1)
			}
		}
	}
	rootName := client.store.Title()
	if rootName == "" {
		rootName = "根目录"
	}
	appendDir(".", rootName, 0)
	return rows
}

func (client *app) toggleTreeRow(index int, forceOpen bool) {
	rows := client.directoryTreeRows()
	if index < 0 || index >= len(rows) {
		return
	}
	row := rows[index]
	client.updateSourceState(func(state *sourceViewState) {
		state.TreeCursor = index
		if forceOpen {
			state.TreeExpanded[row.ID] = true
		} else {
			state.TreeExpanded[row.ID] = !state.TreeExpanded[row.ID]
		}
	})
	if client.sourceState().TreeExpanded[row.ID] {
		client.loadTreeDirectory(row.ID)
	}
}

func (client *app) loadTreeDirectory(dir string) {
	store := client.store
	if store == nil {
		return
	}
	state := client.sourceState()
	if _, loaded := state.TreeChildren[dir]; loaded || state.TreeLoading[dir] {
		return
	}
	client.updateSourceState(func(next *sourceViewState) {
		next.TreeLoading[dir] = true
		delete(next.TreeErrors, dir)
	})
	ctx, id := client.beginBrowse()
	go func() {
		items, err := store.List(ctx, dir)
		client.cx.Post(func() {
			if id != client.browseID || store != client.store {
				return
			}
			client.finishBrowse(id)
			client.updateSourceState(func(next *sourceViewState) {
				delete(next.TreeLoading, dir)
				if err != nil {
					next.TreeErrors[dir] = "加载失败"
					return
				}
				folders := make([]source.Item, 0, len(items))
				for _, item := range items {
					if item.Kind == source.Folder {
						folders = append(folders, item)
					}
				}
				next.TreeChildren[dir] = folders
			})
		})
	}()
}

func (client *app) moveTreeCursor(delta int) {
	rows := client.directoryTreeRows()
	if len(rows) == 0 {
		return
	}
	client.updateSourceState(func(state *sourceViewState) {
		state.TreeCursor = max(0, min(len(rows)-1, state.TreeCursor+delta))
	})
}

func (client *app) openTreeSelection() {
	rows := client.directoryTreeRows()
	state := client.sourceState()
	if state.TreeCursor < 0 || state.TreeCursor >= len(rows) {
		return
	}
	row := rows[state.TreeCursor]
	if row.ID != "." {
		client.scan(client.store, row.ID)
	}
}

func (client *app) treeMoveHorizontal(right bool) {
	rows := client.directoryTreeRows()
	state := client.sourceState()
	if state.TreeCursor < 0 || state.TreeCursor >= len(rows) {
		return
	}
	row := rows[state.TreeCursor]
	if right {
		client.toggleTreeRow(state.TreeCursor, true)
		return
	}
	if row.Expanded {
		client.toggleTreeRow(state.TreeCursor, false)
		return
	}
	parent := path.Dir(row.ID)
	if row.ID == "." || parent == row.ID {
		return
	}
	for i, candidate := range rows {
		if candidate.ID == parent {
			client.updateSourceState(func(next *sourceViewState) { next.TreeCursor = i })
			return
		}
	}
}

func (client *app) directoryTreeList() core.Node {
	colors := ui.ColorsOf(client.cx)
	return core.List{
		TestID:        "source-directory-tree",
		Style:         core.Style{Height: core.Pt(252), Padding: core.Edges{Left: 4, Right: 4}},
		EstimatedSize: 30,
		MaxCells:      32,
		Gap:           2,
		Count:         func() int { return len(client.directoryTreeRows()) },
		Key: func(index int) any {
			rows := client.directoryTreeRows()
			if index < 0 || index >= len(rows) {
				return index
			}
			return rows[index].ID
		},
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			rows := client.directoryTreeRows()
			if row.Index() < 0 || row.Index() >= len(rows) {
				return nil
			}
			entry := rows[row.Index()]
			return core.View{
				Role:               core.RoleTreeItem,
				Label:              entry.Name,
				AccessibilityLevel: func() int { return entry.Depth + 1 },
				Expandable:         func() bool { return true },
				Expanded:           func() bool { return entry.Expanded },
				Selected:           func() bool { return entry.Current },
				Style: core.Style{
					MinHeight:    core.Pt(28),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Padding:      core.Edges{Left: core.Points(4 + 10*entry.Depth), Right: 4},
					Gap:          4,
					CornerRadius: 7,
				},
				StyleFunc: func() core.Style {
					style := hoverStyle(cx)
					if entry.Current {
						style.Background = ui.TintsOf(cx).Accent()
					}
					return style
				},
				OnPress: func(core.PressEvent) {
					client.treeActive = true
					client.updateSourceState(func(state *sourceViewState) { state.TreeCursor = row.Index() })
					if entry.ID != "." {
						client.scan(client.store, entry.ID)
					}
				},
				Children: []core.Node{
					ui.Icon(func() *core.SVG {
						if entry.Expanded {
							return lucide.ChevronDown()
						}
						return lucide.ChevronRight()
					}, 12, colors.Muted),
					ui.Icon(lucide.Folder, 13, func() core.Color {
						if entry.Current {
							return colors.Accent()
						}
						return colors.Muted()
					}),
					core.Text{
						Content:       entry.Name,
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeMiddle,
						Style:         core.Style{FontSize: 11.5, FlexShrink: core.Shrink(1)},
						StyleFunc: func() core.Style {
							color := colors.Text()
							if entry.Current {
								color = colors.Accent()
							}
							return core.Style{Color: color}
						},
					},
					core.Show{
						When: func() bool { return entry.Loading },
						Then: func(*core.Scope) core.Node {
							return appSpinner(cx, "目录加载中", true)
						},
					},
					core.Show{
						When: func() bool { return entry.Error != "" },
						Then: func(*core.Scope) core.Node {
							return ui.IconButton{
								Icon:    lucide.RefreshCw,
								Label:   "重试目录",
								Variant: ui.IconButtonGhost,
								Size:    22,
								OnPress: func() {
									client.updateSourceState(func(state *sourceViewState) {
										delete(state.TreeErrors, entry.ID)
										delete(state.TreeChildren, entry.ID)
									})
									client.loadTreeDirectory(entry.ID)
								},
							}
						},
					},
				},
			}
		},
	}
}

func (client *app) sourceSearchInput() core.Node {
	return ui.Input{
		TestID:         "source-search",
		Label:          "站内搜索",
		Role:           core.RoleSearchField,
		Ref:            &client.sourceSearchRef,
		Value:          func() string { return client.sourceState().Search },
		Placeholder:    "搜索当前插件源…",
		ReturnKeyType:  core.ReturnKeySearch,
		SubmitBehavior: core.SubmitBehaviorSubmit,
		OnSubmit:       client.browseSearch,
		Style:          core.Style{Height: core.Pt(32)},
	}
}

func (client *app) sourceSearchShortcutNode() core.Node {
	return ui.Button{
		Text:    "站内搜索  ⌘K",
		Icon:    lucide.Search,
		Variant: ui.ButtonSecondary,
		OnPress: client.focusSourceSearch,
	}
}
