//go:build darwin

package app

import (
	"runtime"
	"structs"
	"unsafe"

	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	sliderComponent    = "acay.slider"
	segmentedComponent = "acay.segmented"
	spinnerComponent   = "acay.spinner"
)

var (
	sel              = objc.RegisterName
	nativeFactory    = map[string]core.NativeFactory{}
	nativeRegistered bool
)

type cgSize struct {
	_      structs.HostLayout
	Width  float64
	Height float64
}

type cgRect struct {
	_      structs.HostLayout
	X      float64
	Y      float64
	Width  float64
	Height float64
}

func nativeOptions() []nsgo.Option {
	nativeRegistered = true
	opts := make([]nsgo.Option, 0, len(nativeFactory))
	for name, factory := range nativeFactory {
		opts = append(opts, nsgo.Component(name, factory))
	}
	return opts
}

func hasNativeComponent(name string) bool {
	if !nativeRegistered {
		return false
	}
	_, ok := nativeFactory[name]
	return ok
}

func allocNSString(s string) objc.ID {
	if len(s) == 0 {
		return objc.ID(objc.GetClass("NSString")).Send(sel("new"))
	}
	const nsUTF8StringEncoding = uint(4)
	id := objc.ID(objc.GetClass("NSString")).Send(sel("alloc")).Send(
		sel("initWithBytes:length:encoding:"),
		unsafe.Pointer(unsafe.StringData(s)),
		uint(len(s)),
		nsUTF8StringEncoding,
	)
	runtime.KeepAlive(s)
	return id
}
