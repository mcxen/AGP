//go:build !darwin

package app

import "github.com/nsgo-dev/nsgo"

const (
	sliderComponent    = "acay.slider"
	segmentedComponent = "acay.segmented"
	spinnerComponent   = "acay.spinner"
)

func nativeOptions() []nsgo.Option    { return nil }
func hasNativeComponent(string) bool { return false }
