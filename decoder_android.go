package main

import (
	"github.com/nsgo-dev/nsgo/core"
	"image"
	"time"
)

func poster(string) *image.RGBA { return nil }

type decoder struct {
	uri                     *core.Signal[string]
	paused, muted, finished *core.Signal[bool]
	rate                    *core.Signal[float32]
	at, length              *core.Signal[time.Duration]
	ref                     core.Ref
	ready, loop             bool
	err                     error
}

func newDecoder(cx *core.Scope) *decoder {
	return &decoder{uri: core.NewSignal(cx, ""), paused: core.NewSignal(cx, true), muted: core.NewSignal(cx, true), finished: core.NewSignal(cx, false), rate: core.NewSignal(cx, float32(1)), at: core.NewSignal(cx, time.Duration(0)), length: core.NewSignal(cx, time.Duration(0))}
}
func (decoder *decoder) open(uri string) {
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
	decoder.paused.Set(true)
	decoder.uri.Set("")
	decoder.finished.Set(false)
}
func (decoder *decoder) pause() { decoder.paused.Set(true) }
func (decoder *decoder) configure(paused, muted, loop bool, rate float64) {
	decoder.loop = loop
	decoder.muted.Set(muted)
	decoder.rate.Set(float32(rate))
	if decoder.finished.GetUntracked() && !paused {
		decoder.seek(0)
		decoder.finished.Set(false)
	}
	decoder.paused.Set(paused)
}
func (decoder *decoder) firstFrame() (bool, error) { return decoder.ready, decoder.err }
func (decoder *decoder) seek(at time.Duration)     { decoder.ref.Seek(at) }
func (decoder *decoder) position() time.Duration   { return decoder.at.Get() }
func (decoder *decoder) duration() time.Duration   { return decoder.length.Get() }
func (decoder *decoder) ended() bool               { return decoder.finished.Get() }
func (decoder *decoder) view() core.Node {
	return core.Dynamic(func(*core.Scope) core.Node {
		uri := decoder.uri.Get()
		if uri == "" {
			return nil
		}
		return core.Video{Source: uri, Ref: &decoder.ref, Style: layer(), ResizeMode: core.Contain, ProgressInterval: 40 * time.Millisecond, MutedFunc: decoder.muted.Get, PausedFunc: decoder.paused.Get, RateFunc: decoder.rate.Get,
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
			}, OnError: func(err error) {
				if decoder.uri.GetUntracked() == uri {
					decoder.err = err
				}
			},
			OnEnd: func() {
				if decoder.loop {
					decoder.seek(0)
				} else {
					decoder.finished.Set(true)
				}
			}}
	})
}
