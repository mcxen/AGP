package source

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

type Kind string

const (
	Folder Kind = "folder"
	Image  Kind = "image"
	Video  Kind = "video"
)

type Item struct {
	ID, Name, URI   string
	Kind            Kind
	Group           string   // Optional explicit media group ID (e.g. post/drama group).
	Lazy            bool     // True when this item is a lazy group cover awaiting GroupExpander.
	Desc            string   // Optional post caption / description shown in inspector sidebar.
	Author          string   // Optional creator / author label.
	Tags            []string // Optional tags / badges.
	Size            int64
	Modified, Taken time.Time
	Read            func(context.Context) ([]byte, error)
}

type Source interface {
	Key() string
	Title() string
	List(context.Context, string) ([]Item, error)
	Close() error
}

// Category is one browseable feed section exposed by a remote source.
type Category struct {
	ID     string
	Name   string
	IsHome bool
}

// Page is one immutable browse result. HasMore lets callers append another
// page without replacing a source's cached feed.
type Page struct {
	Items      []Item
	Categories []Category
	HasMore    bool
}

// CategoryBrowser is implemented by sources that can load a category feed.
type CategoryBrowser interface {
	Categories() []Category
	LoadCategory(context.Context, string, int) (Page, error)
}

// Searcher is implemented by sources that can query their catalog remotely.
type Searcher interface {
	Search(context.Context, string, int) (Page, error)
}

// Capabilities describes the context views and settings a source supports.
// It is deliberately data-only so UI code never has to inspect concrete
// source types or key prefixes.
type Capabilities struct {
	FileTree       bool
	SeriesShelf    bool
	FeedHome       bool
	Categories     bool
	RemoteSearch   bool
	AppendItems    bool
	PlayFeed       bool
	MasonryGrid    bool
	LocalSort      bool
	ImageGrouping  bool
	RecursiveScan  bool
	SeriesRoots    bool
	PluginParams   bool
	SMBConnection  bool
	RefreshSource  bool
	SeriesAutoNext bool
	ClearItems     bool
}

// CapabilityProvider lets a source opt into the capability-driven UI.
type CapabilityProvider interface {
	SourceCapabilities() Capabilities
}

// GroupExpander is an optional interface implemented by dynamic/plugin media sources
// whose top-level post groups expand lazily into full media lists on demand.
type GroupExpander interface {
	ExpandGroup(ctx context.Context, groupID string) ([]Item, error)
}

type Collection struct {
	ID, Name string
	Entries  map[string][]Item
}

func (store *Collection) Key() string   { return store.ID }
func (store *Collection) Title() string { return store.Name }
func (store *Collection) Close() error  { return nil }
func (store *Collection) List(ctx context.Context, dir string) ([]Item, error) {
	items, ok := store.Entries[dir]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return items, ctx.Err()
}

func Type(name string) Kind {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".tif", ".tiff":
		return Image
	case ".mp4", ".mov", ".mkv", ".webm", ".m4v", ".avi", ".ts", ".m2ts", ".flv", ".mpg", ".mpeg", ".m3u8", ".wmv":
		return Video
	}
	return ""
}

type Directory struct {
	ID, Name string
	FS       fs.FS
	Location func(string) (string, error)
	Release  func() error
}

func Local(root string) (*Directory, error) {
	full, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(full)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("请选择文件夹")
	}
	return &Directory{ID: "local:" + full, Name: filepath.Base(full), FS: os.DirFS(full),
		Location: func(name string) (string, error) { return filepath.Join(full, filepath.FromSlash(name)), nil }}, nil
}
func (store *Directory) Key() string   { return store.ID }
func (store *Directory) Title() string { return store.Name }
func (store *Directory) Close() error {
	if store.Release != nil {
		return store.Release()
	}
	return nil
}
func (store *Directory) List(ctx context.Context, dir string) ([]Item, error) {
	if !fs.ValidPath(dir) || strings.Contains(dir, `\`) {
		return nil, fs.ErrInvalid
	}
	entries, err := fs.ReadDir(store.FS, dir)
	if err != nil {
		return nil, err
	}
	items := make([]Item, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\`) || entry.Type()&fs.ModeSymlink != 0 {
			continue
		}
		id := path.Join(dir, name)
		if entry.IsDir() {
			items = append(items, Item{ID: id, Name: name, Kind: Folder})
			continue
		}
		kind := Type(name)
		if kind == "" {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		item := Item{ID: id, Name: name, Kind: kind, Size: info.Size(), Modified: info.ModTime()}
		if kind == Image {
			item.Read = func(ctx context.Context) ([]byte, error) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				file, err := store.FS.Open(id)
				if err != nil {
					return nil, err
				}
				defer file.Close()
				return ReadLimit(file, 80<<20)
			}
			if strings.HasPrefix(store.ID, "local:") {
				item.URI, _ = store.Location(id)
			}
		} else {
			item.URI, err = store.Location(id)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
		items = append(items, item)
	}
	return items, nil
}

func Scan(ctx context.Context, store Source, dir string, recursive bool) (folders, media []Item, err error) {
	pending := []string{dir}
	visited := map[string]bool{}
	for len(pending) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		current := pending[0]
		pending = pending[1:]
		if visited[current] {
			continue
		}
		visited[current] = true
		items, err := store.List(ctx, current)
		if err != nil {
			return nil, nil, err
		}
		for _, item := range items {
			if item.Kind == Folder {
				if current == dir {
					folders = append(folders, item)
				}
				if recursive {
					pending = append(pending, item.ID)
				}
			} else if item.Kind == Image || item.Kind == Video {
				media = append(media, item)
			}
		}
	}
	return folders, media, nil
}
