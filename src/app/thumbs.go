package app

import (
	"bytes"
	"container/list"
	"context"
	"fmt"
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	xdraw "golang.org/x/image/draw"
)

// cachedImage holds a decoded, orientation-corrected image and its 16x16 ambient map.
type cachedImage struct {
	pixels  *image.RGBA
	ambient *image.RGBA
	bytes   int64
}

// imageLRU is a bounded thread-safe LRU cache for decoded full-resolution images.
type imageLRU struct {
	mu       sync.Mutex
	maxCount int
	maxBytes int64
	curBytes int64
	order    *list.List
	entries  map[string]*list.Element
}

type imageLRUItem struct {
	key string
	val cachedImage
}

func newImageLRU(maxCount int, maxBytes int64) *imageLRU {
	return &imageLRU{
		maxCount: maxCount,
		maxBytes: maxBytes,
		order:    list.New(),
		entries:  make(map[string]*list.Element, maxCount),
	}
}

func (c *imageLRU) Get(key string) (cachedImage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[key]; ok {
		c.order.MoveToFront(elem)
		return elem.Value.(*imageLRUItem).val, true
	}
	return cachedImage{}, false
}

func (c *imageLRU) Put(key string, pixels, ambient *image.RGBA) {
	if pixels == nil {
		return
	}
	size := int64(len(pixels.Pix))
	if ambient != nil {
		size += int64(len(ambient.Pix))
	}
	if size > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[key]; ok {
		item := elem.Value.(*imageLRUItem)
		c.curBytes -= item.val.bytes
		item.val = cachedImage{pixels: pixels, ambient: ambient, bytes: size}
		c.curBytes += size
		c.order.MoveToFront(elem)
	} else {
		item := &imageLRUItem{key: key, val: cachedImage{pixels: pixels, ambient: ambient, bytes: size}}
		elem := c.order.PushFront(item)
		c.entries[key] = elem
		c.curBytes += size
	}
	for (c.order.Len() > c.maxCount || c.curBytes > c.maxBytes) && c.order.Len() > 1 {
		tail := c.order.Back()
		if tail == nil {
			break
		}
		removed := c.order.Remove(tail).(*imageLRUItem)
		delete(c.entries, removed.key)
		c.curBytes -= removed.val.bytes
	}
}

func (c *imageLRU) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.order.Init()
	clear(c.entries)
	c.curBytes = 0
}

// thumbEntry lives in thumbPool's LRU cache.
type thumbEntry struct {
	key    string
	signal *core.Signal[core.ImageSource]
	loaded bool
}

// thumbPool extracts video posters on a LIFO visible-first worker pool with O(1) LRU eviction.
type thumbPool struct {
	cx       *core.Scope
	cache    *historyCache
	maxCount int
	onAspect func(path string, w, h int)
	mu       sync.Mutex
	order    *list.List
	entries  map[string]*list.Element
	queue    []thumbJob
	queued   map[string]bool
	cond     *sync.Cond
	closed   bool
	gen      uint64
}

type thumbJob struct {
	render      func() *image.RGBA
	key         string
	path        string
	fingerprint string
	fallback    string
	read        func(context.Context) ([]byte, error)
	gen         uint64
}

func newThumbPool(cx *core.Scope, workers, maxCount int, cache *historyCache) *thumbPool {
	p := &thumbPool{
		cx:       cx,
		cache:    cache,
		maxCount: maxCount,
		order:    list.New(),
		entries:  make(map[string]*list.Element, maxCount),
		queued:   make(map[string]bool),
	}
	p.cond = sync.NewCond(&p.mu)
	for i := 0; i < workers; i++ {
		go p.worker()
	}
	cx.Cleanup(p.Close)
	return p
}

func (p *thumbPool) Close() {
	p.mu.Lock()
	p.closed = true
	p.queue = nil
	p.cond.Broadcast()
	p.mu.Unlock()
}

func (p *thumbPool) resetPending() {
	p.mu.Lock()
	p.gen++
	for key, element := range p.entries {
		if !element.Value.(*thumbEntry).loaded {
			p.order.Remove(element)
			delete(p.entries, key)
		}
	}
	clear(p.queued)
	p.queue = p.queue[:0]
	p.mu.Unlock()
}

func (p *thumbPool) clearRemote() {
	p.mu.Lock()
	p.gen++
	for key, element := range p.entries {
		if strings.HasPrefix(key, "web:") {
			p.order.Remove(element)
			delete(p.entries, key)
		}
	}
	p.queue = slices.DeleteFunc(p.queue, func(job thumbJob) bool { return strings.HasPrefix(job.key, "web:") })
	clear(p.queued)
	for _, job := range p.queue {
		p.queued[job.key] = true
	}
	p.mu.Unlock()
	p.cache.clearRemoteThumbnails()
}

func (pool *thumbPool) localThumbnail(name string, size, modified int64, fallback string) *core.Signal[core.ImageSource] {
	fingerprint := fmt.Sprintf("v1:%d:%d", size, modified)
	key := name + "\x00" + fingerprint
	return pool.getWithJob(key, thumbJob{key: key, path: name, fingerprint: fingerprint, fallback: fallback})
}

func (pool *thumbPool) seriesPoster(root *source.Directory, show localSeries) *core.Signal[core.ImageSource] {
	file := show.Poster
	first := show.Episodes[0]
	if file.Path == "" {
		file = first
	}
	if strings.HasPrefix(root.ID, "local:") {
		base := strings.TrimPrefix(root.ID, "local:")
		fallback := ""
		if file.Path != first.Path {
			fallback = filepath.Join(base, filepath.FromSlash(first.Path))
		}
		return pool.localThumbnail(filepath.Join(base, filepath.FromSlash(file.Path)), file.Size, file.Modified, fallback)
	}
	return pool.GetRemote(root.ID+"\x00"+file.Path, func(ctx context.Context) ([]byte, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if file.Path == first.Path {
			return nil, nil
		}
		input, err := root.FS.Open(file.Path)
		if err != nil {
			return nil, err
		}
		defer input.Close()
		return source.ReadLimit(input, 80<<20)
	})
}

func (pool *thumbPool) loadLocal(job thumbJob) *image.RGBA {
	if hit := pool.cache.thumbnail(job.path, job.fingerprint); hit != nil {
		return hit
	}
	var pixels *image.RGBA
	if source.Type(job.path) == source.Image {
		pixels = decodeRemoteThumb(func(context.Context) ([]byte, error) {
			input, err := os.Open(job.path)
			if err != nil {
				return nil, err
			}
			defer input.Close()
			return source.ReadLimit(input, 80<<20)
		})
		if pixels == nil && job.fallback != "" {
			return poster(job.fallback)
		}
	} else {
		pixels = poster(job.path)
	}
	pool.cache.storeThumbnail(job.path, job.fingerprint, pixels)
	return pixels
}

// GetRemote returns a reactive ImageSource signal for a plugin/remote image item using its Read callback.
func (p *thumbPool) GetRemote(key string, read func(context.Context) ([]byte, error)) *core.Signal[core.ImageSource] {
	return p.getWithJob(key, thumbJob{key: key, read: read})
}

func (p *thumbPool) getWithJob(key string, job thumbJob) *core.Signal[core.ImageSource] {
	p.mu.Lock()
	if elem, ok := p.entries[key]; ok {
		p.order.MoveToFront(elem)
		sig := elem.Value.(*thumbEntry).signal
		p.mu.Unlock()
		return sig
	}
	sig := core.NewSignalFunc(p.cx, core.ImageSource{}, nil)
	entry := &thumbEntry{key: key, signal: sig}
	elem := p.order.PushFront(entry)
	p.entries[key] = elem
	for p.order.Len() > p.maxCount {
		tail := p.order.Back()
		if tail == nil {
			break
		}
		removed := p.order.Remove(tail).(*thumbEntry)
		delete(p.entries, removed.key)
	}
	if !p.queued[key] {
		p.queued[key] = true
		// Cap pending LIFO queue so fast scrolling drops stale off-screen requests.
		if len(p.queue) >= p.maxCount {
			dropped := p.queue[0]
			copy(p.queue, p.queue[1:])
			p.queue = p.queue[:len(p.queue)-1]
			delete(p.queued, dropped.key)
			if stale := p.entries[dropped.key]; stale != nil {
				p.order.Remove(stale)
				delete(p.entries, dropped.key)
			}
		}
		job.gen = p.gen
		p.queue = append(p.queue, job)
		p.cond.Signal()
	}
	p.mu.Unlock()
	return sig
}

// Seed populates a video's thumbnail directly (e.g. from an already-decoded first frame).
func (p *thumbPool) Seed(path string, pixels *image.RGBA) {
	if path == "" || pixels == nil {
		return
	}
	p.mu.Lock()
	elem, ok := p.entries[path]
	if !ok && filepath.IsAbs(path) {
		for key, candidate := range p.entries {
			if strings.HasPrefix(key, path+"\x00") {
				elem, ok = candidate, true
				break
			}
		}
	}
	if ok {
		entry := elem.Value.(*thumbEntry)
		if !entry.loaded {
			entry.loaded = true
			sig := entry.signal
			p.mu.Unlock()
			sig.Set(core.ImageSource{Pixels: pixels})
			return
		}
	}
	p.mu.Unlock()
}

func (p *thumbPool) worker() {
	for {
		p.mu.Lock()
		for !p.closed && len(p.queue) == 0 {
			p.cond.Wait()
		}
		if p.closed {
			p.mu.Unlock()
			return
		}
		// LIFO pop: decode the most recently requested (currently visible) row first!
		last := len(p.queue) - 1
		job := p.queue[last]
		p.queue = p.queue[:last]
		delete(p.queued, job.key)
		curGen := p.gen
		p.mu.Unlock()

		if job.gen != curGen {
			continue
		}
		var pixels *image.RGBA
		if job.render != nil {
			pixels = job.render()
		} else if job.read != nil {
			pixels = decodeRemoteThumb(job.read)
		} else if filepath.IsAbs(job.path) {
			pixels = p.loadLocal(job)
		}
		if pixels == nil {
			p.mu.Lock()
			if elem := p.entries[job.key]; job.gen == p.gen && elem != nil && !elem.Value.(*thumbEntry).loaded {
				delete(p.entries, job.key)
				p.order.Remove(elem)
			}
			p.mu.Unlock()
			continue
		}
		p.cx.Post(func() {
			p.mu.Lock()
			if p.closed || job.gen != p.gen {
				p.mu.Unlock()
				return
			}
			elem, ok := p.entries[job.key]
			if !ok {
				p.mu.Unlock()
				return
			}
			entry := elem.Value.(*thumbEntry)
			entry.loaded = true
			sig := entry.signal
			p.mu.Unlock()
			if p.onAspect != nil {
				name := job.key
				if job.path != "" {
					name = job.path
				}
				p.onAspect(name, pixels.Bounds().Dx(), pixels.Bounds().Dy())
			}
			sig.Set(core.ImageSource{Pixels: pixels})
		})
	}
}

func decodeRemoteThumb(read func(context.Context) ([]byte, error)) *image.RGBA {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	data, err := read(ctx)
	if err != nil || len(data) == 0 {
		return nil
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Height < 1 || config.Width < 1 || config.Width > 60000000/config.Height {
		return nil
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	b := decoded.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	const maxThumb = 420
	scale := min(1.0, float64(maxThumb)/float64(max(w, h)))
	dstW := max(1, int(math.Round(float64(w)*scale)))
	dstH := max(1, int(math.Round(float64(h)*scale)))
	out := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	if scale == 1 {
		draw.Draw(out, out.Bounds(), decoded, b.Min, draw.Src)
	} else {
		xdraw.ApproxBiLinear.Scale(out, out.Bounds(), decoded, b, draw.Src, nil)
	}
	if orientation := parseEXIF(data).Orientation; orientation > 1 {
		return applyOrientation(out, orientation)
	}
	return out
}
