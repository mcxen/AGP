package app

import (
	"hash/maphash"
	"path/filepath"
	"strings"

	"github.com/mcxen/AGP/src/plugin"
	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
)

func (client *app) currentSourceSettings() core.Node {
	profile := client.activeSourceProfile()
	var sections []core.Node
	caps := profile.Capabilities
	if caps.LocalSort || caps.ImageGrouping || caps.RecursiveScan {
		sections = append(sections, client.localSortSettings(profile))
	}
	if caps.SeriesRoots {
		sections = append(sections, client.seriesSettings(profile))
	}
	if caps.PluginParams {
		sections = append(sections, client.pluginSourceSettings(profile))
	}
	if caps.SMBConnection {
		sections = append(sections, client.smbSourceSettings(profile))
	}
	if caps.AppendItems || caps.ClearItems {
		sections = append(sections, client.appendItemsSettings(profile))
	}
	if profile.Kind == SourceHome {
		sections = append(sections, ui.FormSection{
			Title: "媒体库快捷入口",
			Children: []core.Node{
				ui.FormRow{Title: "打开本地文件夹", Icon: lucide.FolderOpen, OnPress: client.pickDirectory},
				ui.FormRow{Title: "添加短剧目录", Icon: lucide.Clapperboard, OnPress: client.pickSeriesRoot},
				ui.FormRow{Title: "添加系统相册", Icon: lucide.Images, OnPress: client.album},
			},
		})
	}
	return core.View{TestID: "settings-library", Style: core.Style{Gap: 18}, Children: sections}
}

func (client *app) localSortSettings(profile SourceProfile) core.Node {
	prefSig := core.NewSignal(client.cx, client.pref())
	commit := func(next rule, rescan bool) {
		next.Last = client.pref().Last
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
	titleText := "目录排序 · " + profile.Title
	titleFn := func() string {
		if mobile.IsAvailable(client.cx) {
			return ""
		}
		return titleText
	}
	rows := []core.Node{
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
	}
	if profile.Capabilities.LocalSort {
		rows = append(rows, ui.FormRow{
			Title: "顺序方向",
			Control: appSegmented(client.cx, "顺序方向", []ui.Option[bool]{
				{Value: false, Label: "升序"},
				{Value: true, Label: "降序"},
			}, func() bool { return prefSig.Get().Descending }, func(desc bool) {
				p := prefSig.GetUntracked()
				p.Descending = desc
				commit(p, false)
			}, false, true),
		})
	}
	if profile.Capabilities.ImageGrouping {
		rows = append(rows, ui.FormRow{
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
		})
	}
	if profile.Capabilities.RecursiveScan {
		rows = append(rows, ui.FormRow{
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
		})
	}
	return ui.FormSection{TitleFunc: titleFn, Children: rows}
}

func (client *app) seriesSettings(profile SourceProfile) core.Node {
	rows := []core.Node{
		ui.FormRow{Title: "添加短剧目录", Detail: "每个子文件夹显示为一部剧", Icon: lucide.FolderPlus, OnPress: client.pickSeriesRoot},
	}
	rows = append(rows, client.seriesRootRows()...)
	if profile.Capabilities.RefreshSource {
		rows = append(rows, ui.FormRow{Title: "重新扫描剧库", Icon: lucide.RefreshCw, OnPress: func() {
			if client.shelf != nil {
				client.showShelf(client.shelf)
			} else {
				client.localMode()
			}
		}})
	}
	if profile.Capabilities.SeriesAutoNext {
		rows = append(rows, ui.FormRow{
			Title:  "自动连播下一集",
			Detail: "当前剧集播放完毕后继续",
			Control: ui.Switch{
				Label:   "自动连播下一集",
				Checked: client.seriesAutoNext.Get,
				OnChange: func(on bool) {
					client.seriesAutoNext.Set(on)
					client.prefs.SeriesAutoNext = boolPtr(on)
					client.persist()
				},
			},
		})
	}
	return ui.FormSection{TitleFunc: func() string {
		if mobile.IsAvailable(client.cx) {
			return ""
		}
		return "本地短剧"
	}, Children: rows}
}

func (client *app) pluginSourceSettings(profile SourceProfile) core.Node {
	id := profile.PluginID
	if id == "" {
		return nil
	}
	specs := profile.PluginInputs
	if len(specs) == 0 {
		specs = []plugin.InputSpec{{Name: "query", Label: "搜索关键词（可选）"}}
	}
	inputs := make([]core.Node, 0, len(specs)+1)
	for _, spec := range specs {
		field := spec
		inputs = append(inputs, ui.Input{
			Placeholder:  field.Label,
			DefaultValue: client.paramsForPlugin(id)[field.Name],
			OnChange:     func(value string) { client.setPluginParamDraft(id, field.Name, value) },
			Style:        core.Style{Height: core.Pt(36)},
		})
	}
	inputs = append(inputs,
		box(
			core.Style{Direction: core.Row, Gap: 8},
			ui.Button{
				Text:    "应用并刷新",
				Icon:    lucide.RefreshCw,
				Variant: ui.ButtonPrimary,
				Flex:    1,
				OnPress: func() { client.openFeed(id, client.paramsForPlugin(id), true) },
			},
			ui.Button{
				Text:    "置顶首页",
				Variant: ui.ButtonSecondary,
				OnPress: func() { client.pinHomePlugin(id, client.paramsForPlugin(id)) },
			},
		),
	)
	rows := []core.Node{
		core.View{
			Style:    core.Style{Padding: core.All(12), Gap: 8},
			Children: inputs,
		},
		ui.FormRow{
			Title: "清理该源预览缓存",
			Icon:  lucide.Eraser,
			OnPress: func() {
				client.clearSourcePreviewCache()
				client.toast(ui.ToastSuccess, "已清理预览缓存", profile.Title)
			},
		},
	}
	return ui.FormSection{TitleFunc: func() string {
		if mobile.IsAvailable(client.cx) {
			return ""
		}
		return "插件参数 · " + profile.Title
	}, Children: rows}
}

func (client *app) smbSourceSettings(profile SourceProfile) core.Node {
	return ui.FormSection{
		TitleFunc: func() string {
			if mobile.IsAvailable(client.cx) {
				return ""
			}
			return "SMB 连接"
		},
		Children: []core.Node{
			ui.FormRow{Title: profile.Title, Detail: "局域网共享连接", Icon: lucide.HardDrive},
			ui.FormRow{Title: "重新连接", Icon: lucide.RefreshCw, OnPress: func() { client.show("smb") }},
			ui.FormRow{Title: "断开并移除", Icon: lucide.Unplug, Variant: ui.FormRowDanger, OnPress: func() {
				if client.store != nil {
					client.removeSource(client.store.Key())
				}
			}},
		},
	}
}

func (client *app) appendItemsSettings(profile SourceProfile) core.Node {
	rows := []core.Node{}
	if profile.Capabilities.AppendItems {
		titleText := "继续添加照片/文件"
		if profile.Kind == SourcePicked {
			titleText = "继续添加文件"
		}
		rows = append(rows, ui.FormRow{Title: titleText, Icon: lucide.Plus, OnPress: func() {
			if profile.Kind == SourcePhotos {
				client.album()
			} else {
				client.pickFiles(false)
			}
		}})
	}
	if profile.Capabilities.ClearItems {
		rows = append(rows, ui.FormRow{Title: "清空本次列表", Icon: lucide.Trash, Variant: ui.FormRowDanger, OnPress: func() {
			if client.store != nil {
				client.removeSource(client.store.Key())
			}
		}})
	}
	return ui.FormSection{TitleFunc: func() string {
		if mobile.IsAvailable(client.cx) {
			return ""
		}
		return "当前源"
	}, Children: rows}
}

func (client *app) sourceSettingsTitle() string {
	profile := client.activeSourceProfile()
	if profile.Kind == SourceHome {
		return "媒体库"
	}
	return "当前源"
}

func (client *app) clearSourcePreviewCache() {
	client.thumbs.clearRemote()
}

func (client *app) ensurePluginDraft(id string, specs []plugin.InputSpec) {
	if client.pluginParamDrafts[id] == nil {
		client.pluginParamDrafts[id] = map[string]string{}
	}
	for _, spec := range specs {
		if _, exists := client.pluginParamDrafts[id][spec.Name]; !exists {
			client.pluginParamDrafts[id][spec.Name] = client.paramsForPlugin(id)[spec.Name]
		}
	}
}

func (client *app) pluginQuickActions(id string) core.Node {
	return box(
		core.Style{Direction: core.Row, Gap: 8},
		ui.Button{
			Text:    "应用并刷新",
			Icon:    lucide.RefreshCw,
			Variant: ui.ButtonPrimary,
			Flex:    1,
			OnPress: func() { client.openFeed(id, client.paramsForPlugin(id), true) },
		},
		ui.Button{
			Text:    "置顶首页",
			Variant: ui.ButtonSecondary,
			OnPress: func() { client.pinHomePlugin(id, client.paramsForPlugin(id)) },
		},
	)
}

func (client *app) sourceContainsFolder(name string) bool {
	for _, folder := range client.folders {
		if strings.EqualFold(folder.Name, name) {
			return true
		}
	}
	return false
}

func (client *app) sourceLocationName() string {
	if client.store == nil {
		return ""
	}
	if directory, ok := client.store.(*source.Directory); ok {
		if directory.Location != nil {
			if location, err := directory.Location("."); err == nil {
				return filepath.Clean(location)
			}
		}
	}
	return client.store.Title()
}
