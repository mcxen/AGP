//go:build !android

package app

import (
	"fmt"
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-media/mediafile"
	"github.com/nsgo-dev/nsgo-media/player"
	"github.com/nsgo-dev/nsgo/core"
	xdraw "golang.org/x/image/draw"
)

type mediaTrack struct {
	ID       int
	Label    string
	External bool
}

type decoder struct {
	media   *player.Player
	preview *image.RGBA
}

func newDecoder(cx *core.Scope) *decoder { return &decoder{media: player.New(cx)} }

func (decoder *decoder) open(uri string) {
	decoder.preview = nil
	decoder.media.SetMuted(true)
	decoder.media.Open(uri)
	// Auto-load matching sidecar subtitle files (.srt, .vtt, .ass) for local videos.
	if filepath.IsAbs(uri) {
		stem := strings.TrimSuffix(uri, filepath.Ext(uri))
		for _, ext := range []string{".srt", ".vtt", ".ass", ".SRT", ".VTT", ".ASS"} {
			candidate := stem + ext
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				_ = decoder.media.AddSubtitles(candidate)
				break
			}
		}
	}
}

func (decoder *decoder) close() {
	decoder.preview = nil
	decoder.media.Close()
}

func (decoder *decoder) pause() { decoder.media.Pause() }

func (decoder *decoder) configure(paused, muted, loop bool, rate, volume float64) {
	media := decoder.media
	media.SetRate(rate)
	media.SetVolume(volume)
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
		if decoder.preview != nil {
			return true, nil
		}
		frame, err := decoder.media.Snapshot(96, 96)
		if err == nil && frame != nil {
			decoder.preview = frame
			return true, nil
		}
	}
	return false, nil
}

func (decoder *decoder) view(cover func() bool) core.Node {
	return player.View{
		Player: decoder.media,
		Style:  layer(),
		FitFunc: func() player.Fit {
			if cover() {
				return player.Cover
			}
			return player.Contain
		},
	}
}

func (decoder *decoder) seek(at time.Duration, exact bool) {
	mode := player.Fast
	if exact {
		mode = player.Exact
	}
	decoder.media.Seek(at, mode)
}

func (decoder *decoder) step(delta int) {
	if delta > 0 {
		decoder.media.StepForward()
	} else if delta < 0 {
		decoder.media.StepBackward()
	}
}

func (decoder *decoder) position() time.Duration { return decoder.media.Position() }
func (decoder *decoder) duration() time.Duration { return decoder.media.Duration() }
func (decoder *decoder) buffered() time.Duration { return decoder.media.Buffered() }
func (decoder *decoder) ended() bool             { return decoder.media.State() == player.Ended }
func (decoder *decoder) hardware() string        { return decoder.media.HardwareDevice() }
func (decoder *decoder) resolution() (int, int)  { return decoder.media.VideoSize() }

func (decoder *decoder) audioTrack() int    { return decoder.media.AudioTrack() }
func (decoder *decoder) subtitleTrack() int { return decoder.media.SubtitleTrack() }

func (decoder *decoder) selectAudio(id int) error      { return decoder.media.SelectAudio(id) }
func (decoder *decoder) selectSubtitle(id int) error   { return decoder.media.SelectSubtitle(id) }
func (decoder *decoder) addSubtitle(path string) error { return decoder.media.AddSubtitles(path) }

func (decoder *decoder) tracks() (audio, subs []mediaTrack) {
	info := decoder.media.Info()
	if info == nil {
		return nil, nil
	}
	for _, tr := range info.Tracks {
		label := formatTrackLabel(tr)
		switch tr.Kind {
		case player.Audio:
			audio = append(audio, mediaTrack{ID: tr.ID, Label: label, External: tr.External})
		case player.Subtitle:
			subs = append(subs, mediaTrack{ID: tr.ID, Label: label, External: tr.External})
		}
	}
	return audio, subs
}

func formatTrackLabel(tr player.Track) string {
	var parts []string
	if t := strings.TrimSpace(tr.Title); t != "" {
		parts = append(parts, t)
	}
	if l := strings.TrimSpace(tr.Language); l != "" && !strings.EqualFold(l, "und") {
		parts = append(parts, strings.ToUpper(l))
	}
	if tr.External {
		parts = append(parts, "外挂")
	} else if tr.Codec != "" {
		parts = append(parts, strings.ToUpper(tr.Codec))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("轨道 #%d", tr.ID)
	}
	return strings.Join(parts, " · ")
}

func (decoder *decoder) cues() []string {
	raw := decoder.media.Cues()
	if len(raw) == 0 {
		return nil
	}
	var out []string
	for _, c := range raw {
		if text := strings.TrimSpace(c.Text); text != "" {
			out = append(out, text)
		}
	}
	return out
}

func poster(name string) *image.RGBA {
	reader, err := mediafile.OpenVideo(name, mediafile.ReadConfig{MaxWidth: 360})
	if err != nil {
		return nil
	}
	defer reader.Close()
	frame, _, err := reader.Frame(min(3*time.Second, reader.Info().Duration/8))
	if err != nil {
		frame, _, err = reader.Frame(0)
	}
	if err != nil {
		return nil
	}
	if frame.Bounds().Dy() > 480 {
		preview := image.NewRGBA(image.Rect(0, 0, max(1, frame.Bounds().Dx()*480/frame.Bounds().Dy()), 480))
		xdraw.ApproxBiLinear.Scale(preview, preview.Bounds(), frame, frame.Bounds(), draw.Src, nil)
		return preview
	}
	preview := image.NewRGBA(frame.Bounds())
	draw.Draw(preview, preview.Bounds(), frame, frame.Bounds().Min, draw.Src)
	return preview
}
