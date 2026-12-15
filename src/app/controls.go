package app

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

func colorRGB24(c core.Color) uint32 {
	r, g, b, _ := c.Components()
	return uint32(r*255+0.5)<<16 | uint32(g*255+0.5)<<8 | uint32(b*255+0.5)
}

func appSlider(cx *core.Scope, label string, value, minVal, maxVal func() float64, onChange func(float64), small bool, style core.Style) core.Node {
	if hasNativeComponent(sliderComponent) && !cx.Env().Simulated() {
		colors := ui.ColorsOf(cx)
		sz := ""
		if small {
			sz = "small"
		}
		st := core.Style{Width: core.Pct(100), MinHeight: core.Pt(24)}.Merge(style)
		return core.Native{
			Component: sliderComponent,
			Label:     label,
			Style:     st,
			PropsFunc: func() map[string]any {
				lo, hi := 0.0, 1.0
				if minVal != nil {
					lo = minVal()
				}
				if maxVal != nil {
					hi = max(lo+0.01, maxVal())
				}
				val := lo
				if value != nil {
					val = value()
				}
				return map[string]any{
					"min":   lo,
					"max":   hi,
					"value": val,
					"size":  sz,
					"tint":  colorRGB24(colors.Accent()),
				}
			},
			OnEvent: func(name string, data any) {
				if name == "change" && onChange != nil {
					if v, ok := data.(float64); ok {
						onChange(v)
					}
				}
			},
		}
	}
	return ui.Slider{
		Label:    label,
		Value:    value,
		MinFunc:  minVal,
		MaxFunc:  maxVal,
		OnChange: onChange,
		Style:    style,
	}
}

func appSegmented[T comparable](cx *core.Scope, label string, options []ui.Option[T], value func() T, onChange func(T), equal bool, small bool, style ...core.Style) core.Node {
	var extra core.Style
	for _, s := range style {
		extra = extra.Merge(s)
	}
	if hasNativeComponent(segmentedComponent) && !cx.Env().Simulated() {
		labels := make([]string, len(options))
		for i, o := range options {
			labels[i] = o.Label
		}
		joined := strings.Join(labels, "\x00")
		sz := ""
		if small {
			sz = "small"
		}
		var st core.Style
		if equal && extra.FlexGrow == 0 && extra.Width == (core.Length{}) {
			st.Width = core.Pct(100)
		}
		st = st.Merge(extra)
		return core.Native{
			Component: segmentedComponent,
			Label:     label,
			Style:     st,
			PropsFunc: func() map[string]any {
				idx := -1
				if value != nil {
					cur := value()
					for i, o := range options {
						if o.Value == cur {
							idx = i
							break
						}
					}
				}
				return map[string]any{
					"labels":   joined,
					"selected": idx,
					"equal":    equal,
					"size":     sz,
				}
			},
			OnEvent: func(name string, data any) {
				if name != "change" || onChange == nil {
					return
				}
				idx := -1
				switch v := data.(type) {
				case int:
					idx = v
				case float64:
					idx = int(v)
				}
				if idx >= 0 && idx < len(options) {
					onChange(options[idx].Value)
				}
			},
		}
	}
	size := ui.SizeDefault
	if small {
		size = ui.SizeSmall
	}
	return ui.Tabs[T]{
		Variant:  ui.TabsSegmented,
		Equal:    equal,
		Size:     size,
		Label:    label,
		Value:    value,
		OnChange: onChange,
		Options:  options,
		Style:    extra,
	}
}

func appSpinner(cx *core.Scope, label string, large bool) core.Node {
	if hasNativeComponent(spinnerComponent) && !cx.Env().Simulated() {
		sz := ""
		if large {
			sz = "large"
		}
		return core.Native{
			Component: spinnerComponent,
			Label:     label,
			PropsFunc: func() map[string]any {
				return map[string]any{"size": sz}
			},
		}
	}
	size := core.Points(22)
	if large {
		size = 30
	}
	return ui.Spinner{Variant: ui.SpinnerSpokes, Size: size, Label: label}
}
