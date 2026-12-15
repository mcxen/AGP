package app

import (
	"context"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/mcxen/AGP/src/source"
)

func TestScanSeries(t *testing.T) {
	files := fstest.MapFS{
		"剧10/正片.mp4":       {},
		"剧2/第10集.mp4":      {},
		"剧2/第2集.mkv":       {},
		"剧2/第3季/01.mov":    {},
		"剧2/第3季/cover.jpg": {},
		"剧2/海报.png":        {},
		"剧2/cover.JPG":     {},
		"剧2/.hidden.mp4":   {},
		"剧2/外链.mp4":        {Mode: fs.ModeSymlink, Data: []byte("第10集.mp4")},
		"仅图片/cover.jpg":    {},
		".hidden/01.mp4":   {},
	}
	shows, err := scanSeries(t.Context(), files)
	if err != nil || len(shows) != 2 || shows[0].Dir != "剧2" || shows[1].Dir != "剧10" {
		t.Fatalf("unexpected series: %+v, %v", shows, err)
	}
	if shows[0].Poster.Path != "剧2/cover.JPG" || shows[1].Poster.Path != "" || len(shows[0].Episodes) != 3 || shows[0].Episodes[0].Path != "剧2/第2集.mkv" {
		t.Fatalf("unexpected cover or episode order: %+v", shows)
	}
	files["第1集.mp4"] = &fstest.MapFile{}
	shows, err = scanSeries(t.Context(), files)
	if err != nil || len(shows) != 3 || shows[0].Dir != "." || len(shows[0].Episodes) != 1 {
		t.Fatalf("root-level episodes: %+v, %v", shows, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := scanSeries(ctx, files); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled scan returned %v", err)
	}
}

func TestSeriesCacheReopenAndRefresh(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "春天")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	video := filepath.Join(folder, "01.mp4")
	if err := os.WriteFile(video, nil, 0600); err != nil {
		t.Fatal(err)
	}
	art := filepath.Join(folder, "poster.png")
	output, err := os.Create(art)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(output, image.NewRGBA(image.Rect(0, 0, 600, 900))); err != nil {
		t.Fatal(err)
	}
	if err := output.Close(); err != nil {
		t.Fatal(err)
	}
	root, err := source.Local(dir)
	if err != nil {
		t.Fatal(err)
	}
	shows, err := scanSeries(t.Context(), root.FS)
	if err != nil || len(shows) != 1 {
		t.Fatalf("scan: %+v, %v", shows, err)
	}
	dbPath := filepath.Join(t.TempDir(), "history.sqlite3")
	cache := openHistoryCache(dbPath)
	cache.writeSeries(root.ID, shows)
	job := thumbJob{path: art, fingerprint: "original"}
	thumb := (&thumbPool{cache: cache}).loadLocal(job)
	if thumb == nil || thumb.Bounds().Dy() != 420 {
		t.Fatal("poster not scaled")
	}
	cache.close()
	if err := os.Remove(art); err != nil {
		t.Fatal(err)
	}
	reopened := openHistoryCache(dbPath)
	defer reopened.close()
	cached := reopened.readSeries(t.Context(), root.ID)
	if len(cached) != 1 || cached[0].Poster.Path != "春天/poster.png" {
		t.Fatalf("missing warm index: %+v", cached)
	}
	if hit := (&thumbPool{cache: reopened}).loadLocal(job); hit == nil || hit.Bounds() != thumb.Bounds() {
		t.Fatal("expected a disk hit without reopening the poster")
	}
	if reopened.thumbnail(art, "changed") != nil {
		t.Fatal("thumbnail reused despite a different fingerprint")
	}
	shelf := &seriesShelf{root: root}
	store, err := shelf.episodes(t.Context(), cached[0])
	if err != nil {
		t.Fatal(err)
	}
	items, err := store.List(t.Context(), ".")
	if err != nil || len(items) != 1 || items[0].URI != video || items[0].Kind != source.Video {
		t.Fatalf("episode playback list: %+v, %v", items, err)
	}
	if err := os.Remove(video); err != nil {
		t.Fatal(err)
	}
	fresh, err := scanSeries(t.Context(), root.FS)
	if err != nil || len(fresh) != 0 {
		t.Fatalf("stale episode: %+v, %v", fresh, err)
	}
	reopened.writeSeries(root.ID, fresh)
	if len(reopened.readSeries(t.Context(), root.ID)) != 0 {
		t.Fatal("deleted series still in index")
	}
}
