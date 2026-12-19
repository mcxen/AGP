package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"runtime"
	"time"

	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const slotCount = 3

type slot struct {
	video    *decoder
	key      string
	uri      string
	kind     source.Kind
	aspect   float64
	frame    *core.Signal[*image.RGBA]
	ambient  *image.RGBA
	cancel   context.CancelFunc
	epoch    uint64
	lastUsed uint64
	ready    bool
	err      error
}

type engine struct {
	cx          *core.Scope
	slots       [slotCount]slot
	active      *core.Signal[int]
	mediaAspect *core.Signal[float64]
	ambient     *core.Signal[*image.RGBA]
	loading     *core.Signal[bool]
	paused      *core.Signal[bool]
	muted       *core.Signal[bool]
	loop        *core.Signal[bool]
	rate        *core.Signal[float64]
	volume      *core.Signal[float64]
	fitCover    *core.Signal[bool]
	enhance     *core.Signal[int]

	imgCache   *imageLRU
	target     string
	prevKey    string
	serial     uint64
	clock      uint64
	lastSwitch time.Time

	onShow   func()
	onFail   func(error)
	onPoster func(uri string, preview *image.RGBA)
}

func newEngine(cx *core.Scope, volume, rate float64, loop, fitCover bool, enhance int) *engine {
	if volume <= 0 || volume > 1 {
		volume = 1
	}
	if rate < 0.25 || rate > 4 {
		rate = 1
	}
	eng := &engine{
		cx:          cx,
		active:      core.NewSignal(cx, -1),
		mediaAspect: core.NewSignal(cx, 0.0),
		ambient:     core.NewSignalFunc(cx, (*image.RGBA)(nil), nil),
		loading:     core.NewSignal(cx, false),
		paused:      core.NewSignal(cx, false),
		muted:       core.NewSignal(cx, false),
		loop:        core.NewSignal(cx, loop),
		rate:        core.NewSignal(cx, rate),
		volume:      core.NewSignal(cx, volume),
		fitCover:    core.NewSignal(cx, fitCover),
		enhance:     core.NewSignal(cx, enhance),
		imgCache:    newImageLRU(16, 72<<20),
	}
	for index := range eng.slots {
		eng.slots[index] = slot{
			video: newDecoder(cx),
			frame: core.NewSignalFunc(cx, (*image.RGBA)(nil), nil),
		}
	}
	cx.Cleanup(func() {
		for index := range eng.slots {
			eng.slots[index].stop()
		}
		eng.imgCache.Clear()
	})
	return eng
}

func (buffer *slot) stop() {
	buffer.epoch++
	if buffer.cancel != nil {
		buffer.cancel()
		buffer.cancel = nil
	}
	buffer.video.close()
	buffer.key = ""
	buffer.uri = ""
	buffer.kind = ""
	buffer.aspect = 0
	buffer.ready = false
	buffer.err = nil
	buffer.ambient = nil
	buffer.frame.Set(nil)
}

var imageWorkers = make(chan struct{}, max(2, min(4, runtime.NumCPU())))

func picture(ctx context.Context, item source.Item) (*image.RGBA, error) {
	select {
	case imageWorkers <- struct{}{}:
		defer func() { <-imageWorkers }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if item.Read == nil {
		return nil, errors.New("图片源未提供读取接口")
	}
	data, err := item.Read(ctx)
	if err != nil {
		return nil, err
	}
	meta := parseEXIF(data)
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if config.Height < 1 || config.Width < 1 || config.Width > 60000000/config.Height {
		return nil, errors.New("图片尺寸超出限制")
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	const maxDim = 2200
	scale := min(1.0, float64(maxDim)/float64(max(config.Width, config.Height)))
	dstW := max(1, int(math.Round(float64(config.Width)*scale)))
	dstH := max(1, int(math.Round(float64(config.Height)*scale)))
	result := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	if scale == 1 {
		draw.Draw(result, result.Bounds(), decoded, decoded.Bounds().Min, draw.Src)
	} else {
		xdraw.ApproxBiLinear.Scale(result, result.Bounds(), decoded, decoded.Bounds(), draw.Src, nil)
	}
	if meta.Orientation > 1 {
		result = applyOrientation(result, meta.Orientation)
	}
	return result, nil
}

func (eng *engine) shown() *slot {
	index := eng.active.Get()
	if index < 0 || index >= slotCount {
		return nil
	}
	return &eng.slots[index]
}

func (eng *engine) shownUntracked() *slot {
	index := eng.active.GetUntracked()
	if index < 0 || index >= slotCount {
		return nil
	}
	return &eng.slots[index]
}

func (eng *engine) clear() {
	eng.serial++
	eng.target = ""
	eng.prevKey = ""
	eng.loading.Set(false)
	eng.active.Set(-1)
	eng.mediaAspect.Set(0)
	eng.ambient.Set(nil)
	for index := range eng.slots {
		eng.slots[index].stop()
	}
}

func (eng *engine) dropInactiveVideos() {
	for index := range eng.slots {
		buffer := &eng.slots[index]
		if index != eng.active.GetUntracked() && buffer.kind == source.Video && buffer.key != eng.target {
			buffer.stop()
		}
	}
}

func (eng *engine) pickSlot(protectKeys ...string) int {
	active := eng.active.GetUntracked()
	// First prefer an empty non-active slot.
	for i := range eng.slots {
		if i != active && eng.slots[i].key == "" {
			return i
		}
	}
	// Next prefer the least-recently-used non-active slot that isn't protectKey.
	best := -1
	for i := range eng.slots {
		if i == active {
			continue
		}
		protected := false
		for _, protectKey := range protectKeys {
			if protectKey != "" && eng.slots[i].key == protectKey {
				protected = true
				break
			}
		}
		if protected {
			continue
		}
		if best < 0 || eng.slots[i].lastUsed < eng.slots[best].lastUsed {
			best = i
		}
	}
	if best >= 0 {
		return best
	}
	for i := range eng.slots {
		if i != active {
			return i
		}
	}
	return 0
}

func (eng *engine) switchTo(key string, item source.Item) {
	eng.serial++
	serial := eng.serial
	now := time.Now()
	rapid := now.Sub(eng.lastSwitch) < 55*time.Millisecond
	eng.lastSwitch = now

	if current := eng.shownUntracked(); current != nil {
		if current.key != "" && current.key != key {
			eng.prevKey = current.key
		}
		current.video.pause()
	}

	eng.target = key
	eng.paused.Set(false)

	// Fast path 1: already active.
	if current := eng.shownUntracked(); current != nil && current.key == key && current.err == nil {
		eng.loading.Set(false)
		eng.apply()
		if eng.onShow != nil {
			eng.onShow()
		}
		return
	}

	// Fast path 2: already warm or loading in one of the 3 ring slots.
	for index := range eng.slots {
		if eng.slots[index].key == key && eng.slots[index].err == nil {
			eng.clock++
			eng.slots[index].lastUsed = eng.clock
			if eng.slots[index].ready {
				eng.present(index)
			} else {
				eng.loading.Set(true)
			}
			return
		}
	}

	// Fast path 3: decoded image in LRU cache -> instant 0ms switch!
	if item.Kind == source.Image {
		if hit, ok := eng.imgCache.Get(key); ok {
			index := eng.pickSlot(eng.prevKey, key)
			buf := &eng.slots[index]
			buf.stop()
			eng.clock++
			buf.lastUsed = eng.clock
			buf.key = key
			buf.uri = item.URI
			buf.kind = item.Kind
			if hit.pixels != nil {
				b := hit.pixels.Bounds()
				if b.Dx() > 0 && b.Dy() > 0 {
					buf.aspect = float64(b.Dx()) / float64(b.Dy())
				}
			}
			buf.ambient = hit.ambient
			buf.frame.Set(hit.pixels)
			buf.ready = true
			eng.present(index)
			return
		}
	}

	// Normal path: start immediately when idle, or coalesce 20ms during rapid scroll bursts.
	if !rapid {
		eng.load(key, item, eng.prevKey)
		return
	}
	eng.cx.Post(func() {
		if serial != eng.serial {
			return
		}
		after(eng.cx, 20*time.Millisecond, func() {
			if serial == eng.serial {
				eng.load(key, item, eng.prevKey)
			}
		})
	})
}

func (eng *engine) preload(key string, item source.Item, protectKeys ...string) {
	if item.ID == "" || key == "" {
		return
	}
	// Already loaded in a slot?
	for index := range eng.slots {
		if eng.slots[index].key == key && eng.slots[index].err == nil {
			return
		}
	}
	// Already cached image?
	if item.Kind == source.Image {
		if _, ok := eng.imgCache.Get(key); ok {
			return
		}
	}
	eng.load(key, item, append([]string{eng.prevKey}, protectKeys...)...)
}

func (eng *engine) preloadContext(previousKey string, previous source.Item, nextKey string, next source.Item) {
	current := eng.target
	if previous.ID != "" {
		eng.preload(previousKey, previous, current, nextKey)
	}
	if next.ID != "" {
		eng.preload(nextKey, next, current, previousKey)
	}
}

func (eng *engine) load(key string, item source.Item, protectKeys ...string) {
	if item.ID == "" || key == "" {
		return
	}
	for index := range eng.slots {
		if eng.slots[index].key == key && eng.slots[index].err == nil {
			if eng.slots[index].ready {
				eng.present(index)
			}
			return
		}
	}
	index := eng.pickSlot(protectKeys...)
	buffer := &eng.slots[index]
	buffer.stop()
	eng.clock++
	buffer.lastUsed = eng.clock
	buffer.key = key
	buffer.uri = item.URI
	buffer.kind = item.Kind
	epoch := buffer.epoch

	if key == eng.target {
		eng.loading.Set(true)
	}

	finish := func(err error) {
		if buffer.epoch != epoch {
			return
		}
		buffer.ready = err == nil
		buffer.err = err
		if err == nil && item.Kind == source.Video {
			if vw, vh := buffer.video.resolution(); vw > 0 && vh > 0 {
				buffer.aspect = float64(vw) / float64(vh)
			} else if buffer.video.preview != nil {
				b := buffer.video.preview.Bounds()
				if b.Dx() > 0 && b.Dy() > 0 {
					buffer.aspect = float64(b.Dx()) / float64(b.Dy())
				}
			}
		}
		if err == nil && item.Kind == source.Video && buffer.video.preview != nil {
			preview := buffer.video.preview
			if eng.onPoster != nil && item.URI != "" {
				eng.onPoster(item.URI, preview)
			}
			// Extract ultra-fast 16x16 ambient glow asynchronously.
			go func() {
				amb := diffuse(preview)
				eng.cx.Post(func() {
					if buffer.epoch != epoch {
						return
					}
					buffer.ambient = amb
					if eng.active.GetUntracked() == index {
						eng.ambient.Set(amb)
					}
				})
			}()
		}
		eng.present(index)
	}

	if item.Kind == source.Image {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		buffer.cancel = cancel
		go func() {
			pixels, err := picture(ctx, item)
			var amb *image.RGBA
			if err == nil && pixels != nil {
				amb = diffuse(pixels)
				eng.imgCache.Put(key, pixels, amb)
			}
			eng.cx.Post(func() {
				if epoch != buffer.epoch {
					return
				}
				if err == nil {
					if pixels != nil {
						b := pixels.Bounds()
						if b.Dx() > 0 && b.Dy() > 0 {
							buffer.aspect = float64(b.Dx()) / float64(b.Dy())
						}
					}
					buffer.ambient = amb
					buffer.frame.Set(pixels)
				}
				finish(err)
			})
		}()
		return
	}

	buffer.video.open(item.URI)
	start := time.Now()
	var wait func(time.Time)
	wait = func(time.Time) {
		if epoch != buffer.epoch {
			return
		}
		ready, err := buffer.video.firstFrame()
		if err != nil || ready {
			finish(err)
			return
		}
		if time.Since(start) > 20*time.Second {
			finish(errors.New("首帧加载超时"))
			return
		}
		eng.cx.RequestAnimationFrame(wait)
	}
	eng.cx.Run(func() { eng.cx.RequestAnimationFrame(wait) })
}

func (eng *engine) present(index int) {
	buffer := &eng.slots[index]
	if eng.target != buffer.key {
		// Preload completed in background: ensure it stays paused & muted!
		buffer.video.pause()
		return
	}
	if eng.active.GetUntracked() == index {
		eng.loading.Set(false)
		return
	}
	if buffer.err != nil {
		eng.loading.Set(false)
		if eng.onFail != nil {
			eng.onFail(buffer.err)
		}
		return
	}
	if !buffer.ready {
		return
	}
	// Pause every other slot to guarantee zero audio overlap.
	for i := range eng.slots {
		if i != index {
			eng.slots[i].video.pause()
		}
	}
	eng.clock++
	buffer.lastUsed = eng.clock
	eng.loading.Set(false)
	eng.active.Set(index)
	eng.mediaAspect.Set(buffer.aspect)
	if buffer.ambient != nil {
		eng.ambient.Set(buffer.ambient)
	}
	eng.apply()
	if eng.onShow != nil {
		eng.onShow()
	}
}

func (eng *engine) isLandscape() bool {
	return eng.mediaAspect.Get() > 1.08
}

func (eng *engine) apply() {
	current := eng.shownUntracked()
	if current == nil || current.key != eng.target || current.kind == source.Image {
		return
	}
	current.video.configure(
		eng.paused.GetUntracked(),
		eng.muted.GetUntracked(),
		eng.loop.GetUntracked(),
		eng.rate.GetUntracked(),
		eng.volume.GetUntracked(),
	)
}

func layer() core.Style {
	return core.Style{
		Position: core.Absolute,
		Top:      core.Pt(0),
		Left:     core.Pt(0),
		Width:    core.Pct(100),
		Height:   core.Pct(100),
	}
}

func fitRect(box core.Size, imgW, imgH int, cover bool) core.Style {
	if box.Width <= 0 || box.Height <= 0 || imgW <= 0 || imgH <= 0 {
		return core.Style{Position: core.Absolute, Width: core.Pt(0), Height: core.Pt(0)}
	}
	bw, bh := float64(box.Width), float64(box.Height)
	iw, ih := float64(imgW), float64(imgH)
	scale := min(bw/iw, bh/ih)
	if cover {
		scale = max(bw/iw, bh/ih)
	}
	w := iw * scale
	h := ih * scale
	return core.Style{
		Position: core.Absolute,
		Left:     core.Pt(core.Points((bw - w) / 2)),
		Top:      core.Pt(core.Points((bh - h) / 2)),
		Width:    core.Pt(core.Points(w)),
		Height:   core.Pt(core.Points(h)),
	}
}

func (eng *engine) surfaces(stageSize *core.Signal[core.Size]) []core.Node {
	layers := make([]core.Node, 0, slotCount)
	fit := eng.fitCover.Get
	for index := range eng.slots {
		idx := index
		buffer := &eng.slots[idx]
		layers = append(layers, core.View{
			PointerEvents: core.PointerEventsNone,
			StyleFunc: func() core.Style {
				style := layer()
				if eng.active.Get() != idx {
					style.Opacity = core.Alpha(0)
				} else {
					switch eng.enhance.Get() {
					case 1:
						style.Filters = []core.Filter{core.Contrast(1.06), core.Saturate(1.10)}
					case 2:
						style.Filters = []core.Filter{core.Contrast(1.14), core.Saturate(1.22), core.Brightness(1.03)}
					}
				}
				return style
			},
			Children: []core.Node{
				buffer.video.view(fit),
				core.Image{
					ResizeMode: core.Stretch,
					StyleFunc: func() core.Style {
						img := buffer.frame.Get()
						if img == nil {
							return core.Style{Position: core.Absolute, Width: core.Pt(0), Height: core.Pt(0)}
						}
						b := img.Bounds()
						return fitRect(stageSize.Get(), b.Dx(), b.Dy(), fit())
					},
					SourceFunc: func() core.ImageSource {
						return core.ImageSource{Pixels: buffer.frame.Get()}
					},
				},
			},
		})
	}
	return layers
}
