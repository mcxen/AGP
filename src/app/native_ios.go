//go:build ios

package app

import (
	"strings"

	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/core"
)

type iosSlider struct {
	cx   *core.NativeContext
	view objc.ID
	tint uint32
}

type iosSegmented struct {
	cx     *core.NativeContext
	view   objc.ID
	labels string
	equal  bool
	sel    int
}

type iosSpinner struct {
	view objc.ID
}

var (
	iosSliders       = map[objc.ID]*iosSlider{}
	iosSliderTarget  objc.ID
	iosSegments      = map[objc.ID]*iosSegmented{}
	iosSegmentTarget objc.ID
)

func init() {
	nativeFactory[sliderComponent] = newIOSSlider
	nativeFactory[segmentedComponent] = newIOSSegmented
	nativeFactory[spinnerComponent] = newIOSSpinner
}

func uiColorFromRGB(rgb uint32) objc.ID {
	r := float64((rgb>>16)&0xff) / 255.0
	g := float64((rgb>>8)&0xff) / 255.0
	b := float64(rgb&0xff) / 255.0
	return objc.ID(objc.GetClass("UIColor")).Send(sel("colorWithRed:green:blue:alpha:"), r, g, b, 1.0)
}

func newIOSSlider(cx *core.NativeContext) core.NativeComponent {
	if iosSliderTarget == 0 {
		c, err := objc.RegisterClass("AcayIOSSliderTarget", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{
			{Cmd: sel("changed:"), Fn: func(_ objc.ID, _ objc.SEL, sender objc.ID) {
				if s := iosSliders[sender]; s != nil {
					s.cx.Emit("change", float64(objc.Send[float32](sender, sel("value"))))
				}
			}},
		})
		if err != nil {
			panic(err)
		}
		iosSliderTarget = objc.ID(c).Send(sel("new"))
	}
	v := objc.ID(objc.GetClass("UISlider")).Send(sel("new"))
	v.Send(sel("setMinimumValue:"), float32(0))
	v.Send(sel("setMaximumValue:"), float32(1))
	v.Send(sel("setContinuous:"), true)
	const valueChanged = uint(1 << 12)
	v.Send(sel("addTarget:action:forControlEvents:"), iosSliderTarget, sel("changed:"), valueChanged)
	s := &iosSlider{cx: cx, view: v}
	iosSliders[v] = s
	fit := objc.Send[cgSize](v, sel("intrinsicContentSize"))
	if fit.Height <= 0 {
		fit.Height = 34
	}
	cx.SetSize(core.Size{Width: core.Points(max(120.0, fit.Width)), Height: core.Points(fit.Height)})
	return s
}

func (s *iosSlider) View() any { return s.view }

func (s *iosSlider) SetProp(name string, value any) {
	switch name {
	case "min":
		if v, ok := value.(float64); ok {
			s.view.Send(sel("setMinimumValue:"), float32(v))
		}
	case "max":
		if v, ok := value.(float64); ok {
			s.view.Send(sel("setMaximumValue:"), float32(max(0.01, v)))
		}
	case "value":
		if v, ok := value.(float64); ok {
			if !objc.Send[bool](s.view, sel("isTracking")) {
				s.view.Send(sel("setValue:animated:"), float32(v), false)
			}
		}
	case "tint":
		if rgb, ok := value.(uint32); ok && rgb != s.tint && rgb != 0 {
			s.tint = rgb
			s.view.Send(sel("setMinimumTrackTintColor:"), uiColorFromRGB(rgb))
		}
	}
}

func (s *iosSlider) Command(string, any) {}

func (s *iosSlider) Close() {
	delete(iosSliders, s.view)
	s.view.Send(sel("removeTarget:action:forControlEvents:"), iosSliderTarget, sel("changed:"), uint(1<<12))
	s.view.Send(sel("release"))
}

func newIOSSegmented(cx *core.NativeContext) core.NativeComponent {
	if iosSegmentTarget == 0 {
		c, err := objc.RegisterClass("AcayIOSSegmentedTarget", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{
			{Cmd: sel("changed:"), Fn: func(_ objc.ID, _ objc.SEL, sender objc.ID) {
				if seg := iosSegments[sender]; seg != nil {
					seg.cx.Emit("change", objc.Send[int](sender, sel("selectedSegmentIndex")))
				}
			}},
		})
		if err != nil {
			panic(err)
		}
		iosSegmentTarget = objc.ID(c).Send(sel("new"))
	}
	empty := objc.ID(objc.GetClass("NSArray")).Send(sel("array"))
	v := objc.ID(objc.GetClass("UISegmentedControl")).Send(sel("alloc")).Send(sel("initWithItems:"), empty)
	const valueChanged = uint(1 << 12)
	v.Send(sel("addTarget:action:forControlEvents:"), iosSegmentTarget, sel("changed:"), valueChanged)
	seg := &iosSegmented{cx: cx, view: v, sel: -1}
	iosSegments[v] = seg
	seg.measure()
	return seg
}

func (s *iosSegmented) measure() {
	fit := objc.Send[cgSize](s.view, sel("intrinsicContentSize"))
	if fit.Height <= 0 {
		fit.Height = 32
	}
	if fit.Width <= 0 {
		fit.Width = 160
	}
	w := fit.Width
	if s.equal {
		w = 0
	}
	s.cx.SetSize(core.Size{Width: core.Points(w), Height: core.Points(fit.Height)})
}

func (s *iosSegmented) View() any { return s.view }

func (s *iosSegmented) SetProp(name string, value any) {
	switch name {
	case "labels":
		if joined, ok := value.(string); ok && joined != s.labels {
			s.labels = joined
			s.view.Send(sel("removeAllSegments"))
			parts := strings.Split(joined, "\x00")
			for i, p := range parts {
				ns := allocNSString(p)
				s.view.Send(sel("insertSegmentWithTitle:atIndex:animated:"), ns, uint(i), false)
				ns.Send(sel("release"))
			}
			if s.sel >= 0 && s.sel < len(parts) {
				s.view.Send(sel("setSelectedSegmentIndex:"), s.sel)
			}
			s.measure()
		}
	case "selected":
		if idx, ok := value.(int); ok {
			s.sel = idx
			count := objc.Send[int](s.view, sel("numberOfSegments"))
			if idx < count && objc.Send[int](s.view, sel("selectedSegmentIndex")) != idx {
				s.view.Send(sel("setSelectedSegmentIndex:"), idx)
			}
		}
	case "equal":
		if eq, ok := value.(bool); ok {
			s.equal = eq
			s.view.Send(sel("setApportionsSegmentWidthsByContent:"), !eq)
			s.measure()
		}
	}
}

func (s *iosSegmented) Command(string, any) {}

func (s *iosSegmented) Close() {
	delete(iosSegments, s.view)
	s.view.Send(sel("removeTarget:action:forControlEvents:"), iosSegmentTarget, sel("changed:"), uint(1<<12))
	s.view.Send(sel("release"))
}

func newIOSSpinner(cx *core.NativeContext) core.NativeComponent {
	const uiActivityIndicatorStyleMedium = 100
	v := objc.ID(objc.GetClass("UIActivityIndicatorView")).Send(sel("alloc")).Send(sel("initWithActivityIndicatorStyle:"), uiActivityIndicatorStyleMedium)
	v.Send(sel("setHidesWhenStopped:"), false)
	v.Send(sel("startAnimating"))
	fit := objc.Send[cgSize](v, sel("intrinsicContentSize"))
	if fit.Width <= 0 || fit.Height <= 0 {
		fit = cgSize{Width: 20, Height: 20}
	}
	cx.SetSize(core.Size{Width: core.Points(fit.Width), Height: core.Points(fit.Height)})
	return &iosSpinner{view: v}
}

func (s *iosSpinner) View() any { return s.view }
func (s *iosSpinner) SetProp(name string, value any) {
	if name == "size" {
		if sz, ok := value.(string); ok {
			if sz == "large" {
				s.view.Send(sel("setActivityIndicatorViewStyle:"), 101)
			} else {
				s.view.Send(sel("setActivityIndicatorViewStyle:"), 100)
			}
		}
	}
}
func (s *iosSpinner) Command(string, any) {}
func (s *iosSpinner) Close() {
	s.view.Send(sel("stopAnimating"))
	s.view.Send(sel("release"))
}
