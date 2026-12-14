package main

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
	"time"

	"github.com/mcxen/AGP/source"
	"github.com/nsgo-dev/nsgo/core"
	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

type slot struct {
	video  *decoder
	key    string
	frame  *core.Signal[*image.RGBA]
	cancel context.CancelFunc
	epoch  uint64
	ready  bool
	err    error
}
type engine struct {
	cx                  *core.Scope
	slots               [2]slot
	active              *core.Signal[int]
	target              string
	serial              uint64
	paused, muted, loop bool
	rate                float64
	onShow              func()
	onFail              func(error)
}

func newEngine(cx *core.Scope) *engine {
	engine := &engine{cx: cx, active: core.NewSignal(cx, -1), loop: true, rate: 1}
	for index := range engine.slots {
		engine.slots[index] = slot{video: newDecoder(cx), frame: core.NewSignal(cx, (*image.RGBA)(nil))}
	}
	cx.Cleanup(func() {
		for index := range engine.slots {
			engine.slots[index].stop()
		}
	})
	return engine
}
func (buffer *slot) stop() {
	buffer.epoch++
	if buffer.cancel != nil {
		buffer.cancel()
		buffer.cancel = nil
	}
	buffer.video.close()
	buffer.key = ""
	buffer.ready = false
	buffer.err = nil
	buffer.frame.Set(nil)
}

var imageWorkers = make(chan struct{}, 2)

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
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if config.Height < 1 || config.Width < 1 || config.Width > 50000000/config.Height {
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
	scale := min(1, 2400/float64(max(config.Width, config.Height)))
	result := image.NewRGBA(image.Rect(0, 0, max(1, int(math.Round(float64(config.Width)*scale))), max(1, int(math.Round(float64(config.Height)*scale)))))
	if scale == 1 {
		draw.Draw(result, result.Bounds(), decoded, decoded.Bounds().Min, draw.Src)
	} else {
		xdraw.ApproxBiLinear.Scale(result, result.Bounds(), decoded, decoded.Bounds(), draw.Src, nil)
	}
	return result, nil
}
func (engine *engine) shown() *slot {
	index := engine.active.Get()
	if index < 0 {
		return nil
	}
	return &engine.slots[index]
}
func (engine *engine) switchTo(key string, item source.Item) {
	engine.serial++
	serial := engine.serial
	engine.target = key
	engine.paused = false
	if current := engine.shown(); current != nil {
		current.video.pause()
		if current.key == key {
			engine.apply()
			engine.onShow()
			return
		}
	}
	for index := range engine.slots {
		if engine.slots[index].key == key && engine.slots[index].err == nil {
			engine.present(index)
			return
		}
	}
	engine.cx.AfterFunc(32*time.Millisecond, func() {
		if serial == engine.serial {
			engine.load(key, item)
		}
	})
}
func (engine *engine) load(key string, item source.Item) {
	if item.ID == "" || key == "" {
		return
	}
	index := 0
	if engine.active.GetUntracked() == 0 {
		index = 1
	}
	buffer := &engine.slots[index]
	if buffer.key == key && buffer.err == nil {
		engine.present(index)
		return
	}
	buffer.stop()
	buffer.key = key
	epoch := buffer.epoch
	finish := func(err error) {
		if buffer.epoch != epoch {
			return
		}
		buffer.ready = err == nil
		buffer.err = err
		engine.present(index)
	}
	if item.Kind == source.Image {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		buffer.cancel = cancel
		go func() {
			pixels, err := picture(ctx, item)
			engine.cx.Post(func() {
				if epoch != buffer.epoch {
					return
				}
				if err == nil {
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
	wait = func(at time.Time) {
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
		engine.cx.RequestAnimationFrame(wait)
	}
	engine.cx.RequestAnimationFrame(wait)
}
func (engine *engine) present(index int) {
	buffer := &engine.slots[index]
	if engine.target != buffer.key || engine.active.GetUntracked() == index {
		return
	}
	if buffer.err != nil {
		engine.onFail(buffer.err)
		return
	}
	if !buffer.ready {
		return
	}
	if current := engine.shown(); current != nil {
		current.video.pause()
	}
	engine.active.Set(index)
	engine.apply()
	engine.onShow()
}
func (engine *engine) apply() {
	current := engine.shown()
	if current == nil || current.key != engine.target || current.frame.GetUntracked() != nil {
		return
	}
	current.video.configure(engine.paused, engine.muted, engine.loop, engine.rate)
}

func layer() core.Style {
	return core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Width: core.Pct(100), Height: core.Pct(100)}
}
func (engine *engine) surfaces() []core.Node {
	var layers []core.Node
	for index := range engine.slots {
		buffer := &engine.slots[index]
		layers = append(layers, core.View{StyleFunc: func() core.Style {
			style := layer()
			if engine.active.Get() != index {
				style.Opacity = core.Alpha(0)
			}
			return style
		}, Children: []core.Node{buffer.video.view(), core.Image{Style: layer(), ResizeMode: core.Contain, SourceFunc: func() core.ImageSource { return core.ImageSource{Pixels: buffer.frame.Get()} }}}})
	}
	return layers
}
