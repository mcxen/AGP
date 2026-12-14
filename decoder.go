//go:build !android

package main

import (
	"image"
	"image/draw"
	"time"

	"github.com/nsgo-dev/nsgo-media/mediafile"
	"github.com/nsgo-dev/nsgo-media/player"
	"github.com/nsgo-dev/nsgo/core"
)

type decoder struct{ media *player.Player }

func newDecoder(cx *core.Scope) *decoder { return &decoder{player.New(cx)} }
func (decoder *decoder) open(uri string) {
	decoder.media.SetMuted(true)
	decoder.media.Open(uri)
}
func (decoder *decoder) close() { decoder.media.Close() }
func (decoder *decoder) pause() { decoder.media.Pause() }
func (decoder *decoder) configure(paused, muted, loop bool, rate float64) {
	media := decoder.media
	media.SetRate(rate)
	media.SetMuted(muted)
	media.SetLoop(loop)
	if paused {
		media.Pause()
	} else {
		media.Play()
	}
}
func (decoder *decoder) firstFrame() (bool, error) {
	switch decoder.media.State() {
	case player.Failed:
		return false, decoder.media.Err()
	case player.Paused, player.Playing, player.Ended:
		frame, err := decoder.media.Snapshot(8, 8)
		return err == nil && frame != nil, nil
	}
	return false, nil
}
func (decoder *decoder) view() core.Node {
	return player.View{Player: decoder.media, Style: layer(), Fit: player.Contain}
}
func (decoder *decoder) seek(at time.Duration)   { decoder.media.Seek(at, player.Exact) }
func (decoder *decoder) position() time.Duration { return decoder.media.Position() }
func (decoder *decoder) duration() time.Duration { return decoder.media.Duration() }
func (decoder *decoder) ended() bool             { return decoder.media.State() == player.Ended }

func poster(name string) *image.RGBA {
	reader, err := mediafile.OpenVideo(name, mediafile.ReadConfig{MaxWidth: 152})
	if err != nil {
		return nil
	}
	defer reader.Close()
	frame, _, err := reader.Frame(0)
	if err != nil {
		return nil
	}
	preview := image.NewRGBA(frame.Bounds())
	draw.Draw(preview, preview.Bounds(), frame, frame.Bounds().Min, draw.Src)
	return preview
}
