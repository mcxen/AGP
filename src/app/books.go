package app

import (
	"context"
	"encoding/json"
	"image"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mcxen/AGP/src/plugin"
	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
)

type bookCover struct {
	File     seriesFile
	Fallback string
	Remote   string
}

type shelfBook struct {
	id, name, kind, path string
	last                 MediaProgress
	pin                  HomePin
}

type bookPreview struct {
	busy  bool
	err   string
	store source.Source
	items []source.Item
	shelf *seriesShelf
}

type feedSession struct {
	store  source.Source
	opened time.Time
}

func feedKey(id string, params map[string]string) string {
	if len(params) == 0 {
		return id
	}
	data, _ := json.Marshal(params)
	return id + ":" + plugin.SHA256Hex(data)
}

func (client *app) loadFeed(ctx context.Context, id string, params map[string]string) (source.Source, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-client.pluginsReady:
		return client.plugins.OpenWithParams(ctx, id, params, plugin.OpenOptions{})
	}
}

func (client *app) forgetFeed(store source.Source) {
	for key, session := range client.feeds {
		if session.store == store {
			delete(client.feeds, key)
		}
	}
}

func (client *app) warmFeed(key string) source.Source {
	session := client.feeds[key]
	if time.Since(session.opened) >= 3*time.Minute {
		delete(client.feeds, key)
		return nil
	}
	return session.store
}

func localCover(item source.Item) bookCover {
	return bookCover{File: seriesFile{Path: item.URI, Size: item.Size, Modified: item.Modified.UnixNano()}}
}

func seriesCover(target string, show localSeries) bookCover {
	file := show.Poster
	fallback := ""
	if file.Path == "" {
		file = show.Episodes[0]
	} else {
		fallback = filepath.Join(target, filepath.FromSlash(show.Episodes[0].Path))
	}
	file.Path = filepath.Join(target, filepath.FromSlash(file.Path))
	return bookCover{File: file, Fallback: fallback}
}

func (client *app) updateBookCover(key string, cover bookCover) {
	if client.bookArt[key] == cover {
		return
	}
	client.bookArt[key] = cover
	updated := time.Now().UnixNano()
	client.cache.async(func() {
		if client.cache.available() {
			data, _ := json.Marshal(cover)
			_, _ = client.cache.db.Exec(`INSERT INTO book_covers VALUES (?,?,?) ON CONFLICT(id)
				DO UPDATE SET cover=excluded.cover,updated=excluded.updated WHERE excluded.updated>=book_covers.updated`, key, data, updated)
		}
	})
}

func (client *app) homeBooks() []shelfBook {
	var books []shelfBook
	for _, target := range client.prefs.SeriesRoots {
		book := shelfBook{id: "shelf:" + target, name: filepath.Base(target), kind: "短剧", path: target}
		prefix := "series:" + localSourceKey(target) + "/"
		for _, card := range client.homeCards {
			if card.Kind == "series" && strings.HasPrefix(card.SourceKey, prefix) && !strings.Contains(strings.TrimPrefix(card.SourceKey, prefix), "/") {
				book.last = card.Last
				book.last.Name = card.Title + " · " + card.Last.Name
				break
			}
		}
		books = append(books, book)
	}
	for _, card := range client.localHomeCards() {
		books = append(books, shelfBook{id: card.SourceKey, name: card.Title, kind: "文件夹", path: card.Target, last: card.Last})
	}
	for _, pin := range client.prefs.HomePins {
		book := shelfBook{id: feedKey(pin.Target, pin.Params), name: pin.Title, kind: "订阅", pin: pin}
		if pin.Kind == "local" {
			book.id, book.path, book.kind = localSourceKey(pin.Target), pin.Target, "文件夹"
		}
		books = append(books, book)
	}
	return books
}

func (client *app) collapseBook() {
	client.scanID++
	if client.scanCancel != nil {
		client.scanCancel()
	}
	client.expandedBook = ""
	client.preview = bookPreview{}
	client.engine.loading.Set(false)
	client.bumpHome()
}

func (client *app) expandBook(book shelfBook) {
	if client.expandedBook == book.id {
		client.collapseBook()
		return
	}
	ctx, request := client.begin()
	client.expandedBook = book.id
	client.preview = bookPreview{busy: true}
	client.bumpHome()
	store := client.warmFeed(book.id)
	recursive := client.prefs.Folders[book.id+"\x00."].Recursive
	go func() {
		preview := bookPreview{store: store}
		var err error
		if book.kind == "短剧" {
			shows := client.cache.readSeries(ctx, localSourceKey(book.path))
			root := &source.Directory{ID: localSourceKey(book.path), Name: book.name}
			if len(shows) == 0 {
				root, err = source.Local(book.path)
				if err == nil {
					shows, err = scanSeries(ctx, root.FS)
				}
			}
			preview.shelf = &seriesShelf{root: root, shows: shows}
		} else {
			if book.kind == "文件夹" {
				preview.store, err = source.Local(book.path)
			} else if store == nil {
				preview.store, err = client.loadFeed(ctx, book.pin.Target, book.pin.Params)
			}
			if err == nil {
				var folders []source.Item
				folders, preview.items, err = source.Scan(ctx, preview.store, ".", recursive)
				if book.kind == "文件夹" {
					slices.SortFunc(preview.items, func(left, right source.Item) int { return naturalCompare(left.Name, right.Name) })
					preview.items = append(preview.items, folders...)
				}
				preview.items = slices.Clone(preview.items[:min(6, len(preview.items))])
			}
		}
		client.cx.Post(func() {
			if client.scanID != request || err != nil {
				if store == nil && preview.store != nil && book.kind == "订阅" {
					go preview.store.Close()
				}
				if client.scanID == request {
					client.preview = bookPreview{err: err.Error()}
					client.bumpHome()
				}
				return
			}
			if book.kind == "订阅" && store == nil {
				client.rememberStore(preview.store)
				client.feeds[book.id] = feedSession{preview.store, time.Now()}
			}
			client.preview = preview
			if len(preview.items) > 0 {
				first := preview.items[0]
				if book.kind == "订阅" && first.Read != nil {
					client.updateBookCover(book.id, bookCover{Remote: remoteThumbKey(book.id, first.URI)})
				} else if filepath.IsAbs(first.URI) {
					client.updateBookCover(book.id, localCover(first))
				}
			} else if preview.shelf != nil && len(preview.shelf.shows) > 0 {
				client.updateBookCover(book.id, seriesCover(book.path, preview.shelf.shows[0]))
			}
			client.bumpHome()
		})
	}()
}

func (client *app) openBook(book shelfBook, item source.Item) {
	if book.kind == "短剧" {
		client.openSeriesRoot(book.path)
		return
	}
	if item.ID == "" {
		if book.kind == "文件夹" {
			client.openLocalBook(book.path, book.last)
		} else {
			client.openHomePin(book.pin)
		}
		return
	}
	store := client.preview.store
	if store == nil {
		return
	}
	if item.Kind == source.Folder {
		client.scanSource(store, item.ID, scanOptions{register: true})
		return
	}
	client.scanSource(store, ".", scanOptions{register: true, target: item.ID})
}

func remoteThumbKey(scope, uri string) string {
	return "web:" + plugin.SHA256Hex([]byte(scope+"\x00"+uri))
}

func (pool *thumbPool) webThumbnail(key string, read func(context.Context) ([]byte, error)) *core.Signal[core.ImageSource] {
	memoryKey := key
	if read == nil {
		memoryKey += ":offline"
	}
	return pool.getWithJob(memoryKey, thumbJob{key: memoryKey, render: func() *image.RGBA {
		if pixels := pool.cache.thumbnail(key, "web"); pixels != nil || read == nil {
			return pixels
		}
		pixels := decodeRemoteThumb(read)
		pool.cache.storeThumbnail(key, "web", pixels)
		return pixels
	}})
}
