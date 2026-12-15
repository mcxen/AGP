package app

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
)

type seriesFile struct {
	Path     string
	Size     int64
	Modified int64
}

type localSeries struct {
	Dir      string
	Poster   seriesFile
	Episodes []seriesFile
}

type seriesShelf struct {
	root    *source.Directory
	shows   []localSeries
	loading bool
	message string
}

type episodeSource struct {
	*source.Collection
	shelf *seriesShelf
}

func (show localSeries) title(root string) string {
	if show.Dir == "." {
		return root
	}
	return show.Dir
}

func (show localSeries) key(root string) string {
	return "series:" + root + "/" + show.Dir
}

func posterPriority(name, dir string) int {
	stem := strings.TrimSuffix(path.Base(name), path.Ext(name))
	switch strings.ToLower(stem) {
	case "cover", "封面":
		return 0
	case "poster", "海报":
		return 1
	case "folder", "thumb":
		return 2
	}
	if strings.EqualFold(stem, dir) {
		return 3
	}
	return 4
}

func scanSeries(ctx context.Context, root fs.FS) ([]localSeries, error) {
	byDir := make(map[string]*localSeries)
	var skipped error
	err := fs.WalkDir(root, ".", func(name string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if name == "." {
				return err
			}
			skipped = err
			return nil
		}
		if name == "." {
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") || strings.Contains(entry.Name(), `\`) || entry.Type()&fs.ModeSymlink != 0 {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		dir, _, nested := strings.Cut(name, "/")
		if !nested {
			dir = "."
		}
		kind := source.Type(name)
		if kind != source.Video && !(kind == source.Image && path.Dir(name) == dir) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			skipped = err
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		show := byDir[dir]
		if show == nil {
			show = &localSeries{Dir: dir}
			byDir[dir] = show
		}
		file := seriesFile{Path: name, Size: info.Size(), Modified: info.ModTime().UnixNano()}
		if kind == source.Video {
			show.Episodes = append(show.Episodes, file)
		} else if show.Poster.Path == "" || posterPriority(name, dir) < posterPriority(show.Poster.Path, dir) {
			show.Poster = file
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var shows []localSeries
	for _, show := range byDir {
		if len(show.Episodes) == 0 {
			continue
		}
		slices.SortFunc(show.Episodes, func(left, right seriesFile) int {
			return naturalCompare(left.Path, right.Path)
		})
		shows = append(shows, *show)
	}
	slices.SortFunc(shows, func(left, right localSeries) int {
		return naturalCompare(left.Dir, right.Dir)
	})
	return shows, skipped
}

func (client *app) pickSeriesRoot() {
	client.show("")
	client.cx.PickDirectories(core.PickDirectoriesOptions{Title: "选择短剧根目录，每个子文件夹为一部剧"}, func(dirs []core.Directory, err error) {
		if err != nil {
			client.toast(ui.ToastError, "无法打开短剧目录", err.Error())
			return
		}
		if len(dirs) == 0 {
			return
		}
		dir := dirs[0]
		if dir.Path != "" {
			client.openSeriesRoot(dir.Path)
			return
		}
		client.showShelf(&seriesShelf{root: &source.Directory{
			ID: "tree:" + dir.Token + dir.Name, Name: dir.Name, FS: dir, Location: dir.MediaURI,
		}})
	})
}

func (client *app) openSeriesRoot(target string) {
	absolute, err := filepath.Abs(target)
	if err != nil {
		client.toast(ui.ToastError, "无法打开短剧目录", err.Error())
		return
	}
	client.showShelf(&seriesShelf{root: &source.Directory{ID: localSourceKey(absolute), Name: filepath.Base(absolute)}})
}

func (client *app) localMode() {
	if episodes, ok := client.store.(*episodeSource); ok {
		client.showShelf(episodes.shelf)
	} else if client.shelf != nil || len(client.prefs.SeriesRoots) == 0 {
		client.pickSeriesRoot()
	} else {
		client.openSeriesRoot(client.prefs.SeriesRoots[0])
	}
}

func (client *app) sourceNavigation() {
	if episodes, ok := client.store.(*episodeSource); ok {
		client.showShelf(episodes.shelf)
	} else if client.shelf != nil {
		client.goHome()
	} else if client.store == nil {
		client.show("sources")
	} else {
		client.show("folders")
	}
}

func (client *app) showShelf(shelf *seriesShelf) {
	client.goHome()
	client.show("")
	if mobile.IsAvailable(client.cx) {
		client.mobileNav.PopToRoot()
		client.mobileTab.Set(0)
	}
	client.shelf = shelf
	shelf.loading = true
	shelf.message = ""
	client.bumpSource()
	ctx, request := client.begin()
	root := shelf.root
	cold := len(shelf.shows) == 0
	go func() {
		local := strings.HasPrefix(root.ID, "local:")
		target := strings.TrimPrefix(root.ID, "local:")
		if local && cold {
			if cached := client.cache.readSeries(ctx, root.ID); len(cached) > 0 {
				client.cx.Post(func() {
					if client.scanID == request {
						shelf.shows = cached
						client.bumpSource()
					}
				})
			}
		}
		var shows []localSeries
		var err error
		if local {
			root, err = source.Local(target)
		}
		if err == nil {
			shows, err = scanSeries(ctx, root.FS)
		}
		if ctx.Err() != nil {
			return
		}
		client.cx.Post(func() {
			if client.scanID != request {
				return
			}
			shelf.loading = false
			if err != nil {
				shelf.message = "部分目录无法读取，请检查路径或权限"
				if len(shows) == 0 {
					client.bumpSource()
					return
				}
			}
			shelf.root = root
			shelf.shows = shows
			if local {
				if len(shows) > 0 {
					client.updateBookCover("shelf:"+target, seriesCover(target, shows[0]))
				}
				client.prefs.SeriesRoots = recent(client.prefs.SeriesRoots, target, 32)
				client.persist()
				if err == nil {
					client.cache.async(func() { client.cache.writeSeries(root.ID, shows) })
				}
			}
			client.bumpSource()
		})
	}()
}

func (shelf *seriesShelf) episodes(ctx context.Context, show localSeries) (*episodeSource, error) {
	root := shelf.root
	if root.FS == nil {
		var err error
		root, err = source.Local(strings.TrimPrefix(root.ID, "local:"))
		if err != nil {
			return nil, err
		}
	}
	items := make([]source.Item, 0, len(show.Episodes))
	for _, file := range show.Episodes {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		uri, err := root.Location(file.Path)
		if err != nil {
			return nil, err
		}
		items = append(items, source.Item{
			ID: file.Path, Name: strings.TrimPrefix(file.Path, show.Dir+"/"), URI: uri,
			Kind: source.Video, Size: file.Size, Modified: time.Unix(0, file.Modified),
		})
	}
	if len(items) == 0 {
		return nil, errors.New("该短剧没有可播放的分集")
	}
	return &episodeSource{Collection: &source.Collection{
		ID: show.key(root.ID), Name: show.title(root.Name), Entries: map[string][]source.Item{".": items},
	}, shelf: shelf}, nil
}

func (client *app) playSeries(shelf *seriesShelf, show localSeries) {
	ctx, request := client.begin()
	client.engine.loading.Set(true)
	go func() {
		store, err := shelf.episodes(ctx, show)
		client.cx.Post(func() {
			if request != client.scanID {
				return
			}
			if err != nil {
				client.engine.loading.Set(false)
				client.toast(ui.ToastError, "无法打开短剧", err.Error())
				return
			}
			client.gridMode.Set(false)
			client.inspectorTabSig.Set(0)
			client.scan(store, ".")
		})
	}()
}

func (client *app) seriesStatus(shelf *seriesShelf, show localSeries) string {
	key := show.key(shelf.root.ID)
	last := client.prefs.Folders[key+"\x00."].Last
	if last != "" {
		for _, file := range show.Episodes {
			if file.Path == last {
				name := strings.TrimPrefix(file.Path, show.Dir+"/")
				label := "上次看到 " + strings.TrimSuffix(name, path.Ext(name))
				if seconds := client.prefs.Resume[key+"\x00"+last]; seconds > 0 {
					label += " · " + stamp(time.Duration(seconds*float64(time.Second)))
				}
				return label
			}
		}
	}
	return "未观看"
}
