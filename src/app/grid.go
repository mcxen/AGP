package app

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	gridInitialLimit = 80
	gridPageStep     = 80
)

// probeImageAspect reads only the image header and EXIF orientation (<0.05ms)
// to compute a clamped height/width aspect ratio for masonry waterfall layout.
func probeImageAspect(path string) (float64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	cfg, _, err := image.DecodeConfig(f)
	_ = f.Close()
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, false
	}
	w, h := cfg.Width, cfg.Height
	if meta := readEXIFFile(path); meta.Orientation >= 5 && meta.Orientation <= 8 {
		w, h = h, w
	}
	return clampAspect(float64(h) / float64(w)), true
}

func clampAspect(ratio float64) float64 {
	if ratio < 0.65 {
		return 0.65
	}
	if ratio > 1.55 {
		return 1.55
	}
	return ratio
}

// masonryColumns distributes count items across cols columns using greedy shortest-column placement.
func masonryColumns(count, cols int, ratioAt func(int) float64) [][]int {
	if cols < 1 {
		cols = 1
	}
	buckets := make([][]int, cols)
	heights := make([]float64, cols)
	for i := 0; i < count; i++ {
		best := 0
		for c := 1; c < cols; c++ {
			if heights[c] < heights[best] {
				best = c
			}
		}
		buckets[best] = append(buckets[best], i)
		heights[best] += ratioAt(i) + 0.08
	}
	return buckets
}

// probeGridAspects asynchronously probes aspect ratios for visible masonry items
// in parallel and triggers a single batched UI refresh.
func (client *app) probeGridAspects(limit int) {
	if client.queueCount() == 0 {
		return
	}
	end := min(client.queueCount(), limit)
	type job struct {
		key  string
		path string
	}
	var todo []job
	client.aspectMu.RLock()
	for i := 0; i < end; i++ {
		cover := client.queueGroup(i)[0]
		if cover.Kind != source.Image || !filepath.IsAbs(cover.URI) {
			continue
		}
		if _, ok := client.aspectCache[cover.URI]; !ok {
			todo = append(todo, job{key: cover.URI, path: cover.URI})
		}
	}
	client.aspectMu.RUnlock()
	if len(todo) == 0 {
		return
	}

	gen := client.generation
	go func() {
		workers := min(4, len(todo))
		ch := make(chan job, len(todo))
		for _, j := range todo {
			ch <- j
		}
		close(ch)
		var mu sync.Mutex
		found := make(map[string]float64, len(todo))
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := range ch {
					if r, ok := probeImageAspect(j.path); ok {
						mu.Lock()
						found[j.key] = r
						mu.Unlock()
					}
				}
			}()
		}
		wg.Wait()
		if len(found) == 0 {
			return
		}
		client.aspectMu.Lock()
		for k, v := range found {
			client.aspectCache[k] = v
		}
		client.aspectMu.Unlock()
		client.cx.Post(func() {
			if client.generation == gen && client.gridMode.GetUntracked() {
				client.gridRev.Update(func(v int) int { return v + 1 })
			}
		})
	}()
}

func (client *app) itemAspect(cover source.Item) float64 {
	if cover.URI != "" {
		client.aspectMu.RLock()
		r, ok := client.aspectCache[cover.URI]
		client.aspectMu.RUnlock()
		if ok {
			return r
		}
	}
	if cover.Kind == source.Video {
		return 1.32 // Classic vertical video card ratio until video poster dimensions arrive.
	}
	return 1.0
}

func gridColumnCount(width core.Points) int {
	switch {
	case width < 520:
		return 2
	case width < 820:
		return 3
	case width < 1140:
		return 4
	default:
		return 5
	}
}

// masonryView renders the responsive waterfall/masonry wall of all videos & photo groups.
func (client *app) masonryView(cx *core.Scope, stageSize *core.Signal[core.Size], scrollRef *core.Ref) core.Node {
	colors := ui.ColorsOf(cx)
	onMobile := mobile.IsAvailable(cx)
	return core.Dynamic(func(*core.Scope) core.Node {
		_ = client.listRev.Get()
		_ = client.gridRev.Get()
		limit := client.gridLimit.Get()
		width := stageSize.Get().Width
		if width <= 0 {
			if w := cx.Env().Window().Width; w > 0 {
				width = w
			} else {
				width = 960
			}
		}

		total := client.queueCount()
		if total == 0 {
			return box(fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}),
				ui.Text("没有匹配项目", 14, ui.Medium, colors.Muted))
		}

		shown := min(total, limit)
		client.probeGridAspects(shown)

		cols := gridColumnCount(width)
		padX := core.Points(16)
		colGap := core.Points(12)
		if onMobile {
			padX = 12
			colGap = 10
		}
		availW := max(core.Points(240), width-2*padX-colGap*core.Points(cols-1))
		colW := availW / core.Points(cols)

		buckets := masonryColumns(shown, cols, func(i int) float64 {
			return client.itemAspect(client.queueGroup(i)[0])
		})

		columns := make([]core.Node, cols)
		for c := 0; c < cols; c++ {
			cards := make([]core.Node, 0, len(buckets[c]))
			for _, idx := range buckets[c] {
				cards = append(cards, client.masonryCard(idx, colW))
			}
			columns[c] = core.View{
				Style: core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					FlexBasis:  core.Pt(0),
					MinWidth:   core.Pt(0),
					Gap:        colGap,
				},
				Children: cards,
			}
		}

		var footer []core.Node
		if shown < total {
			remaining := total - shown
			footer = append(footer, core.View{
				Style: core.Style{
					AlignItems: core.AlignCenter,
					Padding:    core.Edges{Top: 18, Bottom: 8},
				},
				Children: []core.Node{
					core.View{
						Role:  core.RoleButton,
						Label: fmt.Sprintf("继续加载（剩余 %d 项）", remaining),
						Style: core.Style{
							Padding:      core.Symmetric(8, 18),
							FocusVisible: ui.FocusRing(cx, 2),
						},
						StyleFunc: func() core.Style {
							return client.frostedPillStyle(18)
						},
						OnPress: func(core.PressEvent) {
							client.gridLimit.Set(shown + gridPageStep)
						},
						Children: []core.Node{
							core.Text{Content: fmt.Sprintf("继续加载（剩余 %d 项）", remaining), Style: core.Style{FontSize: 13, FontWeight: ui.Medium, FontVariant: core.FontTabularNums}, StyleFunc: ui.Colored(colors.Text)},
						},
					},
				},
			})
		}

		content := make([]core.Node, 0, 2)
		content = append(content, box(core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignStart,
			Gap:        colGap,
		}, columns...))
		content = append(content, footer...)

		return core.Scroll{
			Ref:   scrollRef,
			Style: fill,
			OnScroll: func(ev core.ScrollEvent) {
				if shown < total && ev.ContentSize.Height > 0 &&
					ev.Offset.Y+ev.Size.Height >= ev.ContentSize.Height-320 {
					client.gridLimit.Set(shown + gridPageStep)
				}
			},
			Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						top := core.Points(58)
						bottom := core.Points(24)
						if onMobile {
							top = 8
							bottom = 24 + mobileBottomClearance(cx)
						}
						return core.Style{
							Padding: core.Edges{Top: top, Left: padX, Right: padX, Bottom: bottom},
						}
					},
					Children: content,
				},
			},
		}
	})
}

func (client *app) masonryCard(rowIndex int, colWidth core.Points) core.Node {
	colors := ui.ColorsOf(client.cx)
	batch := client.queueGroup(rowIndex)
	cover := batch[0]
	ratio := client.itemAspect(cover)
	cardH := max(core.Points(110), colWidth*core.Points(ratio))
	isVideo := cover.Kind == source.Video
	stageWhite := core.RGB(0xffffff)

	var mediaNode core.Node
	if filepath.IsAbs(cover.URI) {
		sig := client.thumbs.localThumbnail(cover.URI, cover.Size, cover.Modified.UnixNano(), "")
		mediaNode = core.Image{
			Style:      layer(),
			ResizeMode: core.Cover,
			SourceFunc: sig.Get,
		}
	} else if !isVideo && cover.Read != nil && cover.URI != "" {
		sig := client.thumbs.webThumbnail(remoteThumbKey(client.store.Key(), cover.URI), cover.Read)
		mediaNode = core.Image{
			Style:      layer(),
			ResizeMode: core.Cover,
			SourceFunc: sig.Get,
		}
	} else {
		icon := lucide.Image
		if isVideo {
			icon = lucide.Film
		}
		mediaNode = core.View{
			Style: layer().Merge(core.Style{
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			}),
			StyleFunc: ui.Filled(colors.Raised),
			Children:  []core.Node{ui.Icon(icon, 28, colors.Muted)},
		}
	}

	// Subtle bottom legibility gradient inside card.
	scrim := core.View{
		PointerEvents: core.PointerEventsNone,
		Style: core.Style{
			Position: core.Absolute,
			Left:     core.Pt(0),
			Right:    core.Pt(0),
			Bottom:   core.Pt(0),
			Height:   core.Pt(68),
			Gradients: []core.Gradient{
				core.LinearGradient(180, core.RGBA(0x04070d, 0), core.RGBA(0x04070d, .32), core.RGBA(0x04070d, .78)),
			},
		},
	}

	// Top-right media kind badge (pure icon only: video play or multi-photo stack).
	var topBadge core.Node
	if isVideo {
		topBadge = box(
			core.Style{
				Position:       core.Absolute,
				Top:            core.Pt(8),
				Right:          core.Pt(8),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Width:          core.Pt(26),
				Height:         core.Pt(26),
				CornerRadius:   13,
				Background:     core.RGBA(0x070b12, .56),
				BorderWidth:    1,
				BorderColor:    core.RGBA(0xffffff, .16),
			},
			glyph(lucide.Play(), 10, stageWhite),
		)
	} else if len(batch) > 1 {
		topBadge = box(
			core.Style{
				Position:       core.Absolute,
				Top:            core.Pt(8),
				Right:          core.Pt(8),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Width:          core.Pt(26),
				Height:         core.Pt(26),
				CornerRadius:   13,
				Background:     core.RGBA(0x070b12, .56),
				BorderWidth:    1,
				BorderColor:    core.RGBA(0xffffff, .16),
			},
			glyph(lucide.Images(), 12, stageWhite),
		)
	}

	// Top-left interactive favorite button directly on the waterfall card.
	favBtn := core.View{
		Role:  core.RoleButton,
		Label: "收藏 " + cover.Name,
		Style: core.Style{
			Position:       core.Absolute,
			Top:            core.Pt(8),
			Left:           core.Pt(8),
			Width:          core.Pt(26),
			Height:         core.Pt(26),
			CornerRadius:   13,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Background:     core.RGBA(0x070b12, .52),
			Hover:          &core.Style{Background: core.RGBA(0x070b12, .72)},
			Active:         &core.Style{Background: core.RGBA(0x070b12, .85)},
			FocusVisible:   ui.FocusRing(client.cx, 1),
			Transition:     core.Transition{Duration: 120 * time.Millisecond, Easing: core.EaseOut},
		},
		OnPress: func(core.PressEvent) {
			client.toggleFavoriteFor(cover)
		},
		Children: []core.Node{
			ui.IconOf(lucide.Heart, 13, func() core.Color {
				_ = client.favRev.Get()
				if client.prefs.Favorites[client.key(cover)] {
					return roseColor(client.cx)
				}
				return core.RGBA(0xffffff, .76)
			}),
		},
	}

	// Multi-photo sets display N thin horizontal progress bars right above the title.
	var miniBars core.Node
	if !isVideo && len(batch) > 1 {
		barCount := min(len(batch), 12)
		segs := make([]core.Node, 0, barCount)
		for i := 0; i < barCount; i++ {
			bg := core.RGBA(0xffffff, .42)
			if i == 0 {
				bg = stageWhite
			}
			segs = append(segs, core.View{
				Style: core.Style{
					FlexGrow:     1,
					Height:       core.Pt(2),
					CornerRadius: 1,
					Background:   bg,
				},
			})
		}
		miniBars = box(
			core.Style{
				Position:  core.Absolute,
				Left:      core.Pt(10),
				Right:     core.Pt(10),
				Bottom:    core.Pt(27),
				Direction: core.Row,
				Gap:       3,
			},
			segs...,
		)
	}

	// Bottom caption stays intentionally quiet: the media badges carry type and count.
	caption := box(
		core.Style{
			Position: core.Absolute,
			Left:     core.Pt(10),
			Right:    core.Pt(10),
			Bottom:   core.Pt(8),
			Gap:      1,
		},
		core.Text{
			Content:       cover.Name,
			MaxLines:      1,
			EllipsizeMode: core.EllipsizeMiddle,
			Style:         core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, Color: stageWhite},
		},
	)

	children := []core.Node{mediaNode, scrim, favBtn}
	if topBadge != nil {
		children = append(children, topBadge)
	}
	if miniBars != nil {
		children = append(children, miniBars)
	}
	children = append(children, caption)

	return core.View{
		Role:  core.RoleButton,
		Label: cover.Name,
		Style: core.Style{
			Height:       core.Pt(cardH),
			CornerRadius: 12,
			BorderCurve:  core.BorderCurveContinuous,
			Overflow:     core.Hidden,
			FocusVisible: ui.FocusRing(client.cx, 1),
			Transition:   core.Transition{Duration: 120 * time.Millisecond, Easing: core.EaseOut},
		},
		StyleFunc: func() core.Style {
			s := core.Style{
				Background:  colors.Surface(),
				BorderWidth: 1,
				BorderColor: colors.Border(),
				Hover: &core.Style{
					BorderColor:  colors.Accent(),
					ShadowColor:  core.RGBA(0x000000, .24),
					ShadowRadius: 12,
				},
			}
			if client.queueActive(rowIndex) {
				s.BorderWidth = 2
				s.BorderColor = colors.Accent()
			}
			return s
		},
		OnPress: func(core.PressEvent) {
			client.openQueueItem(rowIndex)
		},
		OnContextMenu: func(event core.ContextMenuEvent) {
			client.openItemContextMenu(cover, rowIndex, event.PagePosition)
		},
		Children: children,
	}
}
