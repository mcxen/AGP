//go:build darwin && !ios

package app

import (
	"strings"

	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/core"
)

type macSlider struct {
	cx   *core.NativeContext
	view objc.ID
}

type macSegmented struct {
	cx      *core.NativeContext
	view    objc.ID
	labels  string
	equal   bool
	sel     int
	setSize func(core.Size)
}

type macSpinner struct {
	view objc.ID
}

var (
	macSliders       = map[objc.ID]*macSlider{}
	macSliderTarget  objc.ID
	macSegments      = map[objc.ID]*macSegmented{}
	macSegmentTarget objc.ID
)

func init() {
	nativeFactory[sliderComponent] = newMacSlider
	nativeFactory[segmentedComponent] = newMacSegmented
	nativeFactory[spinnerComponent] = newMacSpinner
}

func newMacSlider(cx *core.NativeContext) core.NativeComponent {
	if macSliderTarget == 0 {
		c, err := objc.RegisterClass("AcayMacSliderTarget", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{
			{Cmd: sel("changed:"), Fn: func(_ objc.ID, _ objc.SEL, sender objc.ID) {
				if s := macSliders[sender]; s != nil {
					s.cx.Emit("change", objc.Send[float64](sender, sel("doubleValue")))
				}
			}},
		})
		if err != nil {
			panic(err)
		}
		macSliderTarget = objc.ID(c).Send(sel("new"))
	}
	v := objc.ID(objc.GetClass("NSSlider")).Send(sel("new"))
	v.Send(sel("setMinValue:"), 0.0)
	v.Send(sel("setMaxValue:"), 1.0)
	v.Send(sel("setContinuous:"), true)
	v.Send(sel("setTarget:"), macSliderTarget)
	v.Send(sel("setAction:"), sel("changed:"))
	s := &macSlider{cx: cx, view: v}
	macSliders[v] = s
	s.measure()
	return s
}

func syncMacViewFrame(v objc.ID) {
	if superview := v.Send(sel("superview")); superview != 0 {
		v.Send(sel("setFrame:"), objc.Send[cgRect](superview, sel("bounds")))
	}
}

func (s *macSlider) measure() {
	syncMacViewFrame(s.view)
	fit := objc.Send[cgSize](s.view, sel("intrinsicContentSize"))
	if fit.Height <= 0 {
		fit = objc.Send[cgSize](s.view, sel("fittingSize"))
	}
	h := max(20.0, fit.Height)
	s.cx.SetSize(core.Size{Width: core.Points(max(80.0, fit.Width)), Height: core.Points(h)})
}

func (s *macSlider) View() any { return s.view }

func (s *macSlider) SetProp(name string, value any) {
	s.view.Send(sel("setAutoresizingMask:"), uint(2))
	switch name {
	case "min":
		if v, ok := value.(float64); ok {
			s.view.Send(sel("setMinValue:"), v)
		}
	case "max":
		if v, ok := value.(float64); ok {
			s.view.Send(sel("setMaxValue:"), max(0.01, v))
		}
	case "value":
		if v, ok := value.(float64); ok {
			cell := s.view.Send(sel("cell"))
			if cell == 0 || !objc.Send[bool](cell, sel("isHighlighted")) {
				s.view.Send(sel("setDoubleValue:"), v)
			}
		}
	case "size":
		if sz, ok := value.(string); ok {
			if sz == "small" {
				s.view.Send(sel("setControlSize:"), uint(1))
			} else {
				s.view.Send(sel("setControlSize:"), uint(0))
			}
			s.measure()
		}
	}
}

func (s *macSlider) Command(string, any) {}

func (s *macSlider) Close() {
	delete(macSliders, s.view)
	s.view.Send(sel("setTarget:"), objc.ID(0))
	s.view.Send(sel("release"))
}

func newMacSegmented(cx *core.NativeContext) core.NativeComponent {
	var setSize func(core.Size)
	if cx != nil {
		setSize = cx.SetSize
	}
	return newMacSegmentedWithSizer(cx, setSize)
}

func newMacSegmentedWithSizer(cx *core.NativeContext, setSize func(core.Size)) *macSegmented {
	if macSegmentTarget == 0 {
		c, err := objc.RegisterClass("AcayMacSegmentedTarget", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{
			{Cmd: sel("changed:"), Fn: func(_ objc.ID, _ objc.SEL, sender objc.ID) {
				if seg := macSegments[sender]; seg != nil && seg.cx != nil {
					seg.cx.Emit("change", objc.Send[int](sender, sel("selectedSegment")))
				}
			}},
		})
		if err != nil {
			panic(err)
		}
		macSegmentTarget = objc.ID(c).Send(sel("new"))
	}
	v := objc.ID(objc.GetClass("NSSegmentedControl")).Send(sel("alloc")).Send(sel("init"))
	v.Send(sel("setTrackingMode:"), uint(0)) // NSSegmentSwitchTrackingSelectOne
	v.Send(sel("setTarget:"), macSegmentTarget)
	v.Send(sel("setAction:"), sel("changed:"))
	seg := &macSegmented{cx: cx, view: v, sel: -1, setSize: setSize}
	macSegments[v] = seg
	seg.measure()
	return seg
}

func (s *macSegmented) measure() {
	syncMacViewFrame(s.view)
	fit := objc.Send[cgSize](s.view, sel("fittingSize"))
	if fit.Width <= 0 || fit.Height <= 0 {
		intr := objc.Send[cgSize](s.view, sel("intrinsicContentSize"))
		if fit.Width <= 0 {
			fit.Width = intr.Width
		}
		if fit.Height <= 0 {
			fit.Height = intr.Height
		}
	}
	if fit.Height <= 0 {
		fit.Height = 24
	}
	if fit.Width <= 0 {
		fit.Width = 140
	}
	w := fit.Width
	if s.equal {
		w = 0
	}
	if s.setSize != nil {
		s.setSize(core.Size{Width: core.Points(w), Height: core.Points(fit.Height)})
	}
}

func (s *macSegmented) View() any { return s.view }

func (s *macSegmented) SetProp(name string, value any) {
	s.view.Send(sel("setAutoresizingMask:"), uint(2))
	switch name {
	case "labels":
		if joined, ok := value.(string); ok && joined != s.labels {
			s.labels = joined
			parts := strings.Split(joined, "\x00")
			s.view.Send(sel("setSegmentCount:"), len(parts))
			for i, p := range parts {
				ns := allocNSString(p)
				s.view.Send(sel("setLabel:forSegment:"), ns, i)
				ns.Send(sel("release"))
			}
			if s.sel >= 0 && s.sel < len(parts) {
				s.view.Send(sel("setSelectedSegment:"), s.sel)
			}
			s.measure()
		}
	case "selected":
		if idx, ok := value.(int); ok {
			s.sel = idx
			count := objc.Send[int](s.view, sel("segmentCount"))
			if idx < count && objc.Send[int](s.view, sel("selectedSegment")) != idx {
				s.view.Send(sel("setSelectedSegment:"), idx)
			}
		}
	case "equal":
		if eq, ok := value.(bool); ok {
			s.equal = eq
			if objc.Send[bool](s.view, sel("respondsToSelector:"), sel("setSegmentDistribution:")) {
				dist := 0 // NSSegmentDistributionFit
				if eq {
					dist = 2 // NSSegmentDistributionFillEqually
				}
				s.view.Send(sel("setSegmentDistribution:"), dist)
			}
			s.measure()
		}
	case "size":
		if sz, ok := value.(string); ok {
			if sz == "small" {
				s.view.Send(sel("setControlSize:"), uint(1))
			} else {
				s.view.Send(sel("setControlSize:"), uint(0))
			}
			s.measure()
		}
	}
}

func (s *macSegmented) Command(string, any) {}

func (s *macSegmented) Close() {
	delete(macSegments, s.view)
	s.view.Send(sel("setTarget:"), objc.ID(0))
	s.view.Send(sel("release"))
}

func newMacSpinner(cx *core.NativeContext) core.NativeComponent {
	v := objc.ID(objc.GetClass("NSProgressIndicator")).Send(sel("new"))
	v.Send(sel("setStyle:"), uint(1))       // NSProgressIndicatorStyleSpinning
	v.Send(sel("setControlSize:"), uint(1)) // NSControlSizeSmall
	v.Send(sel("setDisplayedWhenStopped:"), true)
	v.Send(sel("startAnimation:"), objc.ID(0))
	v.Send(sel("sizeToFit"))
	fit := objc.Send[cgSize](v, sel("intrinsicContentSize"))
	if fit.Width <= 0 || fit.Height <= 0 {
		fit = cgSize{Width: 18, Height: 18}
	}
	cx.SetSize(core.Size{Width: core.Points(fit.Width), Height: core.Points(fit.Height)})
	return &macSpinner{view: v}
}

func (s *macSpinner) View() any { return s.view }
func (s *macSpinner) SetProp(name string, value any) {
	if name == "size" {
		if sz, ok := value.(string); ok {
			if sz == "large" {
				s.view.Send(sel("setControlSize:"), uint(0)) // Regular (32pt)
			} else {
				s.view.Send(sel("setControlSize:"), uint(1))
			}
		}
	}
}
func (s *macSpinner) Command(string, any) {}
func (s *macSpinner) Close() {
	s.view.Send(sel("stopAnimation:"), objc.ID(0))
	s.view.Send(sel("release"))
}
