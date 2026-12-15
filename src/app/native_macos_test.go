//go:build darwin && !ios

package app

import (
	"testing"

	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/apple"
	"github.com/nsgo-dev/nsgo/core"
)

func TestMacSegmentedDistributionAndSizing(t *testing.T) {
	apple.OnMain(func() {
		var lastSize core.Size
		seg := newMacSegmentedWithSizer(nil, func(s core.Size) { lastSize = s })
		defer seg.Close()

		// Set selected before labels to verify map iteration order independence.
		seg.SetProp("selected", 1)
		seg.SetProp("equal", true)
		seg.SetProp("size", "small")
		seg.SetProp("labels", "列表\x00详情\x00首页")

		if got := objc.Send[int](seg.view, sel("segmentDistribution")); got != 2 {
			t.Fatalf("segmentDistribution = %d, want 2 (NSSegmentDistributionFillEqually)", got)
		}
		if got := objc.Send[int](seg.view, sel("selectedSegment")); got != 1 {
			t.Fatalf("selectedSegment = %d, want 1", got)
		}
		if got := objc.Send[uint](seg.view, sel("autoresizingMask")); got != 2 {
			t.Fatalf("autoresizingMask = %d, want 2 (NSViewWidthSizable)", got)
		}
		if lastSize.Width != 0 || lastSize.Height <= 0 || lastSize.Height > 26 {
			t.Fatalf("equal segmented size = %+v, want Width=0 and compact Height", lastSize)
		}

		// Attach inside a zero-sized parent and resize to target width/height, simulating nsgo mount+place.
		parent := objc.ID(objc.GetClass("NSView")).Send(sel("alloc")).Send(sel("init"))
		defer parent.Send(sel("release"))
		parent.Send(sel("setAutoresizesSubviews:"), true)
		seg.view.Send(sel("setFrame:"), cgRect{})
		parent.Send(sel("addSubview:"), seg.view)
		seg.SetProp("equal", false)

		if got := objc.Send[int](seg.view, sel("segmentDistribution")); got != 0 {
			t.Fatalf("segmentDistribution(fit) = %d, want 0 (NSSegmentDistributionFit)", got)
		}
		if lastSize.Width <= 0 || lastSize.Height <= 0 || lastSize.Height > 26 {
			t.Fatalf("fit segmented size = %+v, want natural non-zero Width and compact Height", lastSize)
		}

		wantH := float64(lastSize.Height)
		parent.Send(sel("setFrame:"), cgRect{Width: 247, Height: wantH})
		gotFrame := objc.Send[cgRect](seg.view, sel("frame"))
		if gotFrame.Width != 247 || gotFrame.Height != wantH {
			t.Fatalf("mounted segmented frame = %+v, want 247x%.1f", gotFrame, wantH)
		}
	})
}
