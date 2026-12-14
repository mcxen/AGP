package app

import (
	"image"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

type mediaTrack struct {
	ID       int
	Label    string
	External bool
}

func poster(string) *image.RGBA { return nil }

type decoder struct {
	preview                 *image.RGBA
	uri                     *core.Signal[string]
	paused, muted, finished *core.Signal[bool]
	rate, volume            *core.Signal[float32]
	at, length              *core.Signal[time.Duration]
	ref                     core.Ref
	ready, loop             bool
	err                     error
}

func newDecoder(cx *core.Scope) *decoder {
	return &decoder{
		uri:      core.NewSignal(cx, ""),
		paused:   core.NewSignal(cx, true),
		muted:    core.NewSignal(cx, true),
		finished: core.NewSignal(cx, false),
		rate:     core.NewSignal(cx, float32(1)),
		volume:   core.NewSignal(cx, float32(1)),
		at:       core.NewSignal(cx, time.Duration(0)),
		length:   core.NewSignal(cx, time.Duration(0)),
	}
}

func (decoder *decoder) open(uri string) {
	decoder.preview = nil
	decoder.err = nil
	decoder.ready = false
	decoder.finished.Set(false)
	decoder.at.Set(0)
	decoder.length.Set(0)
	decoder.muted.Set(true)
	decoder.paused.Set(false)
	decoder.uri.Set(uri)
}

func (decoder *decoder) close() {
	decoder.preview = nil
	decoder.paused.Set(true)
	decoder.uri.Set("")
	decoder.finished.Set(false)
}

func (decoder *decoder) pause() { decoder.paused.Set(true) }

func (decoder *decoder) configure(paused, muted, loop bool, rate, volume float64) {
	decoder.loop = loop
	decoder.muted.Set(muted)
	decoder.rate.Set(float32(rate))
	decoder.volume.Set(float32(volume))
	if decoder.finished.GetUntracked() && !paused {
		decoder.seek(0, false)
		decoder.finished.Set(false)
	}
	decoder.paused.Set(paused)
}

func (decoder *decoder) firstFrame() (bool, error) { return decoder.ready, decoder.err }
func (decoder *decoder) seek(at time.Duration, _ bool) {
	decoder.ref.Seek(at)
}
func (decoder *decoder) step(delta int) {
	step := time.Duration(delta) * 40 * time.Millisecond
	decoder.ref.Seek(max(0, min(decoder.duration(), decoder.position()+step)))
}
func (decoder *decoder) position() time.Duration              { return decoder.at.Get() }
func (decoder *decoder) duration() time.Duration              { return decoder.length.Get() }
func (decoder *decoder) buffered() time.Duration              { return decoder.at.Get() }
func (decoder *decoder) ended() bool                          { return decoder.finished.Get() }
func (decoder *decoder) hardware() string                     { return "" }
func (decoder *decoder) resolution() (int, int)               { return 0, 0 }
func (decoder *decoder) audioTrack() int                      { return -1 }
func (decoder *decoder) subtitleTrack() int                   { return -1 }
func (decoder *decoder) selectAudio(int) error                { return nil }
func (decoder *decoder) selectSubtitle(int) error             { return nil }
func (decoder *decoder) addSubtitle(string) error             { return nil }
func (decoder *decoder) tracks() ([]mediaTrack, []mediaTrack) { return nil, nil }
func (decoder *decoder) cues() []string                       { return nil }

func (decoder *decoder) view(cover func() bool) core.Node {
	return core.Dynamic(func(*core.Scope) core.Node {
		uri := decoder.uri.Get()
		if uri == "" {
			return nil
		}
		return core.Video{
			Source:           uri,
			Ref:              &decoder.ref,
			Style:            layer(),
			ProgressInterval: 40 * time.Millisecond,
			ResizeModeFunc: func() core.ResizeMode {
				if cover() {
					return core.Cover
				}
				return core.Contain
			},
			MutedFunc:  decoder.muted.Get,
			PausedFunc: decoder.paused.Get,
			RateFunc:   decoder.rate.Get,
			VolumeFunc: decoder.volume.Get,
			OnProgress: func(position, duration time.Duration) {
				if decoder.uri.GetUntracked() != uri {
					return
				}
				decoder.at.Set(position)
				decoder.length.Set(duration)
				if !decoder.ready && position > 0 {
					decoder.ready = true
					decoder.pause()
				}
			},
			OnError: func(err error) {
				if decoder.uri.GetUntracked() == uri {
					decoder.err = err
				}
			},
			OnEnd: func() {
				if decoder.loop {
					decoder.seek(0, false)
				} else {
					decoder.finished.Set(true)
				}
			},
		}
	})
}
