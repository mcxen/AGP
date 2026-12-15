package app

import (
	"image"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
	xdraw "golang.org/x/image/draw"
)

var fill = core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}

func roseColor(cx *core.Scope) core.Color {
	if cx.Dark() {
		return core.RGB(0xff3b5c)
	}
	return core.RGB(0xfe2c55)
}

func tiktokCyan(cx *core.Scope) core.Color {
	if cx.Dark() {
		return core.RGB(0x25f4ee)
	}
	return core.RGB(0x00a8a0)
}

func stageBackdropColor(cx *core.Scope) core.Color {
	return ui.ColorsOf(cx).Background()
}

// diffuse extracts a 16x16 ultra-smooth ambient color field in <0.03ms.
// Rendered with ResizeMode: core.Stretch, the GPU performs hardware bilinear
// upscaling across the entire window at zero CPU cost.
func diffuse(frame *image.RGBA) *image.RGBA {
	if frame == nil || frame.Bounds().Empty() {
		return nil
	}
	const size = 16
	small := image.NewRGBA(image.Rect(0, 0, size, size))
	xdraw.ApproxBiLinear.Scale(small, small.Bounds(), frame, frame.Bounds(), xdraw.Src, nil)

	var bufA, bufB [size * size * 3]int
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			so := y*small.Stride + x*4
			di := (y*size + x) * 3
			bufA[di] = int(small.Pix[so])
			bufA[di+1] = int(small.Pix[so+1])
			bufA[di+2] = int(small.Pix[so+2])
		}
	}

	// 3 passes of separable [1, 2, 1]/4 Gaussian approximation.
	for pass := 0; pass < 3; pass++ {
		for y := 0; y < size; y++ {
			row := y * size
			for x := 0; x < size; x++ {
				xm := max(0, x-1)
				xp := min(size-1, x+1)
				i0, i1, i2 := (row+xm)*3, (row+x)*3, (row+xp)*3
				bufB[i1] = (bufA[i0] + 2*bufA[i1] + bufA[i2] + 2) >> 2
				bufB[i1+1] = (bufA[i0+1] + 2*bufA[i1+1] + bufA[i2+1] + 2) >> 2
				bufB[i1+2] = (bufA[i0+2] + 2*bufA[i1+2] + bufA[i2+2] + 2) >> 2
			}
		}
		for y := 0; y < size; y++ {
			ym := max(0, y-1) * size
			yc := y * size
			yp := min(size-1, y+1) * size
			for x := 0; x < size; x++ {
				i0, i1, i2 := (ym+x)*3, (yc+x)*3, (yp+x)*3
				bufA[i1] = (bufB[i0] + 2*bufB[i1] + bufB[i2] + 2) >> 2
				bufA[i1+1] = (bufB[i0+1] + 2*bufB[i1+1] + bufB[i2+1] + 2) >> 2
				bufA[i1+2] = (bufB[i0+2] + 2*bufB[i1+2] + bufB[i2+2] + 2) >> 2
			}
		}
	}

	out := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			si := (y*size + x) * 3
			r, g, b := bufA[si], bufA[si+1], bufA[si+2]
			luma := (r*77 + g*150 + b*29) >> 8
			r = clampByte(10 + (luma+((r-luma)*13)/10)*54/100)
			g = clampByte(13 + (luma+((g-luma)*13)/10)*56/100)
			b = clampByte(19 + (luma+((b-luma)*13)/10)*62/100)
			do := y*out.Stride + x*4
			out.Pix[do] = uint8(r)
			out.Pix[do+1] = uint8(g)
			out.Pix[do+2] = uint8(b)
			out.Pix[do+3] = 255
		}
	}
	return out
}

func clampByte(v int) int {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

// stageAmbient draws a soft ambient glow from the active media item behind the theater stage.
func (client *app) backdrop() core.Node {
	cx := client.cx
	return core.View{
		PointerEvents: core.PointerEventsNone,
		StyleFunc: func() core.Style {
			return layer().Merge(core.Style{
				Background: stageBackdropColor(cx),
			})
		},
		Children: []core.Node{
			core.Image{
				ResizeMode: core.Stretch,
				StyleFunc: func() core.Style {
					alpha := float32(0.12)
					if cx.Dark() {
						alpha = 0.42
					}
					return layer().Merge(core.Style{Opacity: core.Alpha(alpha)})
				},
				SourceFunc: func() core.ImageSource {
					amb := client.engine.ambient.Get()
					if amb == nil {
						return core.ImageSource{}
					}
					return core.ImageSource{Pixels: amb}
				},
			},
			core.View{
				StyleFunc: func() core.Style {
					s := layer()
					if cx.Dark() {
						s.Background = core.RGBA(0x070709, .54)
					} else {
						s.Background = core.RGBA(0xf7f7f8, .66)
					}
					return s
				},
			},
		},
	}
}

func (client *app) frostedPillStyle(radius core.Points) core.Style {
	cx := client.cx
	colors := ui.ColorsOf(cx)
	if mobile.IsAvailable(cx) {
		return core.Style{
			Background:   ui.Alpha(colors.Surface(), 0.92),
			CornerRadius: radius,
			BorderCurve:  core.BorderCurveContinuous,
			BorderWidth:  1,
			BorderColor:  colors.Border(),
		}
	}
	bg := ui.Alpha(colors.Surface(), 0.84)
	if cx.Env().IncreaseContrast() {
		return core.Style{
			Background:   colors.Surface(),
			CornerRadius: radius,
			BorderCurve:  core.BorderCurveContinuous,
			BorderWidth:  1,
			BorderColor:  colors.Border(),
		}
	}
	return core.Style{
		Background:      bg,
		CornerRadius:    radius,
		BorderCurve:     core.BorderCurveContinuous,
		BorderWidth:     1,
		BorderColor:     colors.Border(),
		BackdropFilters: []core.Filter{core.Blur(20), core.Saturate(1.25)},
		ShadowColor:     core.RGBA(0x000000, .10),
		ShadowOffset:    core.Point{Y: 4},
		ShadowRadius:    12,
	}
}

func (client *app) modalSurfaceStyle(radius core.Points) core.Style {
	colors := ui.ColorsOf(client.cx)
	return core.Style{
		Background:   colors.Surface(),
		CornerRadius: radius,
		BorderCurve:  core.BorderCurveContinuous,
		BorderWidth:  1,
		BorderColor:  colors.Border(),
		ShadowColor:  core.RGBA(0x000000, .20),
		ShadowOffset: core.Point{Y: 12},
		ShadowRadius: 32,
	}
}

func mediaPlateStyle(radius core.Points, active bool, accent core.Color) core.Style {
	bg := core.RGBA(0x111116, .48)
	border := core.RGBA(0xffffff, .16)
	if active {
		bg = accent
		border = ui.Alpha(core.RGB(0xffffff), .28)
	}
	return core.Style{
		Background:   bg,
		CornerRadius: radius,
		BorderCurve:  core.BorderCurveContinuous,
		BorderWidth:  1,
		BorderColor:  border,
		Hover:        &core.Style{Background: core.RGBA(0x18181f, .68)},
		Active:       &core.Style{Opacity: core.Alpha(0.84)},
		Transition:   core.Transition{Duration: 120 * time.Millisecond, Easing: core.EaseOut},
	}
}

func hoverStyle(cx *core.Scope) core.Style {
	colors := ui.ColorsOf(cx)
	return core.Style{
		Hover:        &core.Style{Background: colors.Hover()},
		Active:       &core.Style{Background: colors.Pressed()},
		FocusVisible: ui.FocusRing(cx, -2),
		Transition:   core.Transition{Duration: 110 * time.Millisecond, Easing: core.EaseOut},
	}
}

func hairline(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{
			Height: core.Pt(1),
			Margin: core.Symmetric(6, 12),
		},
		StyleFunc: ui.Filled(colors.Line),
	}
}

func sectionLabel(cx *core.Scope, label string) core.Text {
	colors := ui.ColorsOf(cx)
	text := ui.Text(label, 11.5, ui.Semibold, colors.Faint)
	text.Style.Margin = core.Edges{Left: 12, Top: 4, Bottom: 2}
	return text
}
