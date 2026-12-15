package app

import (
	"strings"

	"github.com/mcxen/AGP/src/plugin"
	"github.com/mcxen/AGP/src/source"
)

type SourceKind string

const (
	SourceHome    SourceKind = "home"
	SourceLocal   SourceKind = "local"
	SourceSMB     SourceKind = "smb"
	SourceSeries  SourceKind = "series"
	SourceDrama   SourceKind = "drama"
	SourcePlugin  SourceKind = "plugin"
	SourcePhotos  SourceKind = "photos"
	SourcePicked  SourceKind = "picked"
	SourceUnknown SourceKind = "unknown"
)

type SourceProfile struct {
	Kind         SourceKind
	Title        string
	Capabilities source.Capabilities
	PluginID     string
	PluginInputs []plugin.InputSpec
}

type afpManifestSource interface {
	Manifest() plugin.AFPManifest
}

type legacyManifestSource interface {
	Manifest() plugin.Manifest
}

func (client *app) activeSourceProfile() SourceProfile {
	profile := SourceProfile{Kind: SourceHome, Title: "媒体库"}
	if client.store == nil && client.shelf == nil {
		profile.Capabilities = source.Capabilities{
			FeedHome:      true,
			MasonryGrid:   true,
			SeriesRoots:   true,
			RefreshSource: true,
		}
		return profile
	}

	if client.shelf != nil {
		profile.Kind = SourceSeries
		profile.Title = client.shelf.root.Name
		profile.Capabilities = source.Capabilities{
			SeriesShelf:    true,
			PlayFeed:       true,
			MasonryGrid:    true,
			SeriesRoots:    true,
			SeriesAutoNext: true,
			RefreshSource:  true,
		}
		return profile
	}

	profile.Title = client.store.Title()
	if _, ok := client.store.(*episodeSource); ok {
		profile.Kind = SourceSeries
		profile.Capabilities = source.Capabilities{
			SeriesShelf:    true,
			PlayFeed:       true,
			MasonryGrid:    true,
			SeriesRoots:    true,
			SeriesAutoNext: true,
			RefreshSource:  true,
		}
		return profile
	}

	if provider, ok := client.store.(source.CapabilityProvider); ok {
		profile.Kind = SourcePlugin
		profile.Capabilities = provider.SourceCapabilities()
		profile.Capabilities.PlayFeed = true
		profile.Capabilities.MasonryGrid = true
		if _, ok := client.store.(source.CategoryBrowser); ok {
			profile.Capabilities.Categories = true
		}
		if _, ok := client.store.(source.Searcher); ok {
			profile.Capabilities.RemoteSearch = true
		}
		if feed, ok := client.store.(afpManifestSource); ok {
			manifest := feed.Manifest()
			profile.PluginID = manifest.ID
			profile.PluginInputs = manifest.Inputs
		} else if feed, ok := client.store.(legacyManifestSource); ok {
			manifest := feed.Manifest()
			profile.PluginID = manifest.ID
			profile.PluginInputs = manifest.Inputs
		}
		return profile
	}

	switch store := client.store.(type) {
	case *source.Directory:
		profile.Capabilities = source.Capabilities{
			FileTree:      true,
			PlayFeed:      true,
			MasonryGrid:   true,
			LocalSort:     true,
			ImageGrouping: true,
			RecursiveScan: true,
			RefreshSource: true,
			SMBConnection: strings.HasPrefix(store.Key(), "smb:"),
		}
		if strings.HasPrefix(store.Key(), "local:") {
			profile.Kind = SourceLocal
		} else if strings.HasPrefix(store.Key(), "smb:") {
			profile.Kind = SourceSMB
		} else {
			profile.Kind = SourceUnknown
		}
	case *source.Collection:
		switch {
		case strings.HasPrefix(store.Key(), "drama:"):
			profile.Kind = SourceDrama
			profile.Capabilities = source.Capabilities{
				SeriesShelf:    true,
				PlayFeed:       true,
				MasonryGrid:    true,
				LocalSort:      true,
				SeriesAutoNext: true,
				RefreshSource:  true,
			}
		case store.ID == "photos":
			profile.Kind = SourcePhotos
			profile.Capabilities = source.Capabilities{
				AppendItems:   true,
				PlayFeed:      true,
				MasonryGrid:   true,
				LocalSort:     true,
				ImageGrouping: true,
				ClearItems:    true,
				RefreshSource: true,
			}
		case store.ID == "picked":
			profile.Kind = SourcePicked
			profile.Capabilities = source.Capabilities{
				AppendItems:   true,
				PlayFeed:      true,
				MasonryGrid:   true,
				LocalSort:     true,
				ImageGrouping: true,
				ClearItems:    true,
				RefreshSource: true,
			}
		default:
			profile.Kind = SourceDrama
			profile.Capabilities = source.Capabilities{
				PlayFeed:      true,
				MasonryGrid:   true,
				LocalSort:     true,
				ImageGrouping: true,
				RefreshSource: true,
			}
		}
	default:
		profile.Capabilities = source.Capabilities{
			PlayFeed:      true,
			MasonryGrid:   true,
			RefreshSource: true,
		}
	}
	return profile
}

type sourceViewState struct {
	Dir          string
	CategoryID   string
	Search       string
	RecentSearch []string
	TreeExpanded map[string]bool
	TreeChildren map[string][]source.Item
	TreeLoading  map[string]bool
	TreeErrors   map[string]string
	TreeCursor   int
}

func newSourceViewState() sourceViewState {
	return sourceViewState{
		Dir:          ".",
		TreeExpanded: map[string]bool{},
		TreeChildren: map[string][]source.Item{},
		TreeLoading:  map[string]bool{},
		TreeErrors:   map[string]string{},
	}
}

func (client *app) sourceState() sourceViewState {
	key := ""
	if client.store != nil {
		key = client.store.Key()
	}
	if state, ok := client.sourceStates[key]; ok {
		return state
	}
	state := newSourceViewState()
	client.sourceStates[key] = state
	return state
}

func (client *app) updateSourceState(update func(*sourceViewState)) {
	state := client.sourceState()
	update(&state)
	key := ""
	if client.store != nil {
		key = client.store.Key()
	}
	client.sourceStates[key] = state
	client.bumpSource()
}
