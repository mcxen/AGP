package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/draw"
	"image/jpeg"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mcxen/AGP/src/source"
	_ "modernc.org/sqlite"
)

type homeSourceSnapshot struct {
	SourceKey string
	Target    string
	Title     string
	Kind      string
	Last      MediaProgress
	Updated   time.Time
}

type historyCache struct {
	db     *sql.DB
	ready  chan struct{}
	wg     sync.WaitGroup
	mu     sync.Mutex
	closed bool
}

func openHistoryCache(path string) *historyCache {
	cache := &historyCache{ready: make(chan struct{})}
	go func() {
		cache.db = initHistoryDB(path)
		close(cache.ready)
	}()
	return cache
}

func initHistoryDB(path string) *sql.DB {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`
		PRAGMA busy_timeout = 5000;
		PRAGMA journal_mode = WAL;
		CREATE TABLE IF NOT EXISTS source_history (
			source_key TEXT PRIMARY KEY,
			target TEXT NOT NULL,
			title TEXT NOT NULL,
			kind TEXT NOT NULL,
			last_key TEXT NOT NULL DEFAULT '',
			last_item_id TEXT NOT NULL DEFAULT '',
			last_name TEXT NOT NULL DEFAULT '',
			last_uri TEXT NOT NULL DEFAULT '',
			last_kind TEXT NOT NULL DEFAULT '',
			last_position REAL NOT NULL DEFAULT 0,
			last_duration REAL NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE IF NOT EXISTS media_progress (
			key TEXT PRIMARY KEY,
			source_key TEXT NOT NULL,
			item_id TEXT NOT NULL,
			name TEXT NOT NULL,
			uri TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT '',
			position REAL NOT NULL DEFAULT 0,
			duration REAL NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL DEFAULT 0
		);
		CREATE INDEX IF NOT EXISTS media_progress_source_updated
			ON media_progress(source_key, updated_at DESC);
		CREATE TABLE IF NOT EXISTS series_index (
			root TEXT PRIMARY KEY, data BLOB NOT NULL, updated INTEGER NOT NULL
		);
		CREATE TABLE IF NOT EXISTS local_thumbnails (
			path TEXT PRIMARY KEY, fingerprint TEXT NOT NULL, jpeg BLOB NOT NULL, touched INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS thumbnail_recency ON local_thumbnails(touched);
		CREATE TABLE IF NOT EXISTS book_covers (
			id TEXT PRIMARY KEY, cover BLOB NOT NULL, updated INTEGER NOT NULL
		);
		CREATE TABLE IF NOT EXISTS market_index (
			id TEXT PRIMARY KEY, data BLOB NOT NULL, updated INTEGER NOT NULL
		);
	`); err != nil {
		_ = db.Close()
		return nil
	}
	return db
}

func (cache *historyCache) available() bool {
	if cache == nil {
		return false
	}
	<-cache.ready
	return cache.db != nil
}

func (c *historyCache) async(fn func()) {
	if c == nil || fn == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.wg.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.wg.Done()
		fn()
	}()
}

func (c *historyCache) close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.mu.Unlock()
	c.wg.Wait()
	if c.available() {
		_ = c.db.Close()
	}
}

func (c *historyCache) saveProgress(progress MediaProgress) error {
	if !c.available() || progress.Key == "" {
		return nil
	}
	if progress.Updated.IsZero() {
		progress.Updated = time.Now()
	}
	_, err := c.db.Exec(`
		INSERT INTO media_progress
			(key, source_key, item_id, name, uri, kind, position, duration, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET
			source_key=excluded.source_key,
			item_id=excluded.item_id,
			name=excluded.name,
			uri=excluded.uri,
			kind=excluded.kind,
			position=excluded.position,
			duration=excluded.duration,
			updated_at=excluded.updated_at
		WHERE excluded.updated_at >= media_progress.updated_at
	`, progress.Key, progress.SourceKey, progress.ItemID, progress.Name, progress.URI,
		progress.Kind, progress.Position, progress.Duration, progress.Updated.UnixNano())
	return err
}

func (c *historyCache) saveHomeSource(snapshot homeSourceSnapshot) error {
	if !c.available() || snapshot.SourceKey == "" {
		return nil
	}
	if snapshot.Updated.IsZero() {
		snapshot.Updated = time.Now()
	}
	last := snapshot.Last
	_, err := c.db.Exec(`
		INSERT INTO source_history
			(source_key, target, title, kind, last_key, last_item_id, last_name,
			 last_uri, last_kind, last_position, last_duration, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(source_key) DO UPDATE SET
			target=excluded.target,
			title=excluded.title,
			kind=excluded.kind,
			last_key=excluded.last_key,
			last_item_id=excluded.last_item_id,
			last_name=excluded.last_name,
			last_uri=excluded.last_uri,
			last_kind=excluded.last_kind,
			last_position=excluded.last_position,
			last_duration=excluded.last_duration,
			updated_at=excluded.updated_at
		WHERE excluded.updated_at >= source_history.updated_at
	`, snapshot.SourceKey, snapshot.Target, snapshot.Title, snapshot.Kind, last.Key,
		last.ItemID, last.Name, last.URI, last.Kind, last.Position, last.Duration,
		snapshot.Updated.UnixNano())
	return err
}

func (c *historyCache) loadProgress() ([]MediaProgress, error) {
	if !c.available() {
		return nil, nil
	}
	rows, err := c.db.Query(`
		SELECT key, source_key, item_id, name, uri, kind, position, duration, updated_at
		FROM media_progress
		ORDER BY updated_at DESC
		LIMIT 2000
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []MediaProgress
	for rows.Next() {
		var progress MediaProgress
		var updated int64
		if err := rows.Scan(&progress.Key, &progress.SourceKey, &progress.ItemID, &progress.Name,
			&progress.URI, &progress.Kind, &progress.Position, &progress.Duration, &updated); err != nil {
			return nil, err
		}
		progress.Updated = time.Unix(0, updated)
		result = append(result, progress)
	}
	return result, rows.Err()
}

func (c *historyCache) loadHomeSources() ([]homeSourceSnapshot, error) {
	if !c.available() {
		return nil, nil
	}
	rows, err := c.db.Query(`
		SELECT source_key, target, title, kind, last_key, last_item_id, last_name,
		       last_uri, last_kind, last_position, last_duration, updated_at
		FROM source_history
		ORDER BY updated_at DESC
		LIMIT 200
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []homeSourceSnapshot
	for rows.Next() {
		var snapshot homeSourceSnapshot
		var updated int64
		if err := rows.Scan(&snapshot.SourceKey, &snapshot.Target, &snapshot.Title, &snapshot.Kind,
			&snapshot.Last.Key, &snapshot.Last.ItemID, &snapshot.Last.Name, &snapshot.Last.URI,
			&snapshot.Last.Kind, &snapshot.Last.Position, &snapshot.Last.Duration, &updated); err != nil {
			return nil, err
		}
		snapshot.Last.SourceKey = snapshot.SourceKey
		snapshot.Updated = time.Unix(0, updated)
		result = append(result, snapshot)
	}
	return result, rows.Err()
}

func (cache *historyCache) readSeries(ctx context.Context, root string) []localSeries {
	if !cache.available() {
		return nil
	}
	var data []byte
	var shows []localSeries
	if cache.db.QueryRowContext(ctx, `SELECT data FROM series_index WHERE root=?`, root).Scan(&data) != nil || json.Unmarshal(data, &shows) != nil {
		return nil
	}
	for _, show := range shows {
		if len(show.Episodes) == 0 || !fs.ValidPath(show.Dir) || strings.ContainsAny(show.Dir, `/\`) {
			return nil
		}
		if name := show.Poster.Path; name != "" && (!fs.ValidPath(name) || strings.Contains(name, `\`) || path.Dir(name) != show.Dir || source.Type(name) != source.Image) {
			return nil
		}
		for _, file := range show.Episodes {
			if !fs.ValidPath(file.Path) || strings.Contains(file.Path, `\`) || source.Type(file.Path) != source.Video ||
				(show.Dir == "." && path.Dir(file.Path) != ".") || (show.Dir != "." && !strings.HasPrefix(file.Path, show.Dir+"/")) {
				return nil
			}
		}
	}
	return shows
}

func (cache *historyCache) writeSeries(root string, shows []localSeries) {
	if !cache.available() {
		return
	}
	data, err := json.Marshal(shows)
	if err != nil {
		return
	}
	_, err = cache.db.Exec(`INSERT INTO series_index VALUES (?, ?, ?)
		ON CONFLICT(root) DO UPDATE SET data=excluded.data, updated=excluded.updated
		WHERE series_index.data != excluded.data`, root, data, time.Now().UnixNano())
	if err == nil {
		_, _ = cache.db.Exec(`DELETE FROM series_index WHERE root IN (SELECT root FROM series_index ORDER BY updated DESC LIMIT -1 OFFSET 32)`)
	}
}

func (cache *historyCache) thumbnail(key, fingerprint string) *image.RGBA {
	if !cache.available() {
		return nil
	}
	var data []byte
	var touched int64
	if cache.db.QueryRow(`SELECT jpeg, touched FROM local_thumbnails WHERE path=? AND fingerprint=?`, key, fingerprint).Scan(&data, &touched) != nil {
		return nil
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width > 480 || config.Height > 480 {
		return nil
	}
	decoded, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	if time.Since(time.Unix(0, touched)) > time.Hour {
		_, _ = cache.db.Exec(`UPDATE local_thumbnails SET touched=? WHERE path=? AND fingerprint=?`, time.Now().UnixNano(), key, fingerprint)
	}
	result := image.NewRGBA(decoded.Bounds())
	draw.Draw(result, result.Bounds(), decoded, decoded.Bounds().Min, draw.Src)
	return result
}

func (cache *historyCache) clearRemoteThumbnails() {
	if cache.available() {
		_, _ = cache.db.Exec(`DELETE FROM local_thumbnails WHERE path LIKE 'web:%'`)
	}
}

func (cache *historyCache) storeThumbnail(key, fingerprint string, pixels *image.RGBA) {
	if pixels == nil || !cache.available() {
		return
	}
	var data bytes.Buffer
	if jpeg.Encode(&data, pixels, &jpeg.Options{Quality: 84}) != nil || data.Len() > 256<<10 {
		return
	}
	_, err := cache.db.Exec(`INSERT OR REPLACE INTO local_thumbnails VALUES (?, ?, ?, ?)`, key, fingerprint, data.Bytes(), time.Now().UnixNano())
	if err == nil {
		_, _ = cache.db.Exec(`DELETE FROM local_thumbnails WHERE path IN
			(SELECT path FROM local_thumbnails ORDER BY touched DESC LIMIT -1 OFFSET 2048)`)
	}
}

func (cache *historyCache) readBookCovers() map[string]bookCover {
	if !cache.available() {
		return nil
	}
	rows, err := cache.db.Query(`SELECT id,cover FROM book_covers ORDER BY updated DESC LIMIT 128`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	result := make(map[string]bookCover)
	for rows.Next() {
		var key string
		var data []byte
		var cover bookCover
		if rows.Scan(&key, &data) == nil && json.Unmarshal(data, &cover) == nil {
			result[key] = cover
		}
	}
	return result
}
