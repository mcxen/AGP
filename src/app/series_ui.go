package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
)

func (client *app) seriesView(cx *core.Scope, shelf *seriesShelf, inFlow bool) core.Node {
	colors := ui.ColorsOf(cx)
	onMobile := mobile.IsAvailable(cx)
	width := core.NewSignal(cx, core.Points(0))
	status := fmt.Sprintf("%d 部短剧", len(shelf.shows))
	if shelf.loading {
		if len(shelf.shows) == 0 {
			status = "正在读取目录…"
		} else {
			status += " · 正在检查更新"
		}
	} else if shelf.message != "" {
		status = shelf.message
	}
	titleSize := core.Points(22)
	if onMobile {
		titleSize = 18
	}
	header := box(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
		pillIcon(cx, "返回首页", lucide.House, nil, colors.Muted, client.goHome),
		box(fill.Merge(core.Style{MinWidth: core.Pt(0), Gap: 2}),
			title(cx, shelf.root.Name, titleSize, colors.Text),
			title(cx, status, 12, colors.Muted)),
		pillIcon(cx, "刷新剧库", lucide.RefreshCw, nil, colors.Muted, func() { client.showShelf(shelf) }),
		ui.Button{Text: "选择目录", Icon: lucide.FolderOpen, Variant: ui.ButtonSecondary, Style: core.Style{FlexShrink: core.NoShrink}, OnPress: client.pickSeriesRoot},
	)
	grid := core.Dynamic(func(*core.Scope) core.Node {
		available := width.Get()
		if available == 0 {
			return nil
		}
		if len(shelf.shows) == 0 {
			if shelf.loading {
				return nil
			}
			return box(fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 12}),
				ui.Icon(lucide.Clapperboard, 32, colors.Muted),
				ui.Text("这里还没有短剧", 17, ui.Semibold, colors.Text),
				core.Text{Content: "选择包含多个剧名文件夹的目录，每个文件夹放入对应的视频分集。", Style: core.Style{TextAlign: core.TextAlignCenter, FontSize: 13}, StyleFunc: ui.Colored(colors.Muted)},
				ui.Button{Text: "选择短剧根目录", Variant: ui.ButtonPrimary, OnPress: client.pickSeriesRoot})
		}
		columns := max(2, int(available/174))
		colGap := core.Points(14)
		if onMobile {
			colGap = 12
		}
		cardWidth := (available - colGap*core.Points(columns-1)) / core.Points(columns)
		shows := shelf.shows
		return core.List{
			Style: fill, NumColumns: columns, ColumnGap: colGap, Gap: 18, MaxCells: 36,
			EstimatedSize: cardWidth*1.42 + 50,
			Count:         func() int { return len(shows) },
			Key:           func(index int) any { return shows[index].Dir },
			Row: func(cx *core.Scope, row core.ListRow) core.Node {
				return core.Dynamic(func(*core.Scope) core.Node {
					index := row.Index()
					if index < 0 || index >= len(shows) {
						return nil
					}
					return client.seriesCard(shelf, shows[index], cardWidth)
				})
			},
		}
	})
	baseStyle := core.Style{Position: core.Absolute, Top: core.Pt(58), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Gap: 18}
	if onMobile {
		if inFlow {
			baseStyle = fill.Merge(core.Style{Gap: 14})
		} else {
			baseStyle = layer().Merge(core.Style{Gap: 14})
		}
	}
	return core.View{
		TestID: "series-shelf",
		Style:  baseStyle,
		StyleFunc: func() core.Style {
			if !onMobile {
				return core.Style{Padding: core.Edges{Left: 20, Right: 20, Top: 8, Bottom: 16}, Background: colors.Background()}
			}
			top := ui.NavInset(cx) + 8
			if !inFlow {
				top = mobileTopBarClearance(cx) + 8
			}
			return core.Style{
				Padding: core.Edges{
					Left:   16,
					Right:  16,
					Top:    top,
					Bottom: 16 + mobileBottomClearance(cx),
				},
				Background: colors.Background(),
			}
		},
		Children: []core.Node{header, core.View{
			Style: fill, OnLayout: func(bounds core.Bounds) { width.Set(bounds.Size.Width) },
			Children: []core.Node{grid},
		}},
	}
}

func (client *app) seriesCard(shelf *seriesShelf, show localSeries, width core.Points) core.Node {
	colors := ui.ColorsOf(client.cx)
	name := show.title(shelf.root.Name)
	count := fmt.Sprintf("%d 集", len(show.Episodes))
	status := client.seriesStatus(shelf, show)
	preview := client.thumbs.seriesPoster(shelf.root, show)
	art := core.View{
		Style:     core.Style{Height: core.Pt(width * 1.42), CornerRadius: 12, Overflow: core.Hidden, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		StyleFunc: ui.Filled(colors.Raised),
		Children: []core.Node{
			ui.Icon(lucide.Clapperboard, 30, colors.Muted),
			core.Image{Style: layer(), ResizeMode: core.Cover, SourceFunc: preview.Get},
			box(core.Style{Position: core.Absolute, Bottom: core.Pt(9), Right: core.Pt(9), Padding: core.Symmetric(4, 8), CornerRadius: 7, Background: core.RGBA(0x09090b, .72)},
				core.Text{Content: count, Style: core.Style{FontSize: 11.5, FontWeight: ui.Semibold, Color: core.RGB(0xffffff), FontVariant: core.FontTabularNums}}),
		},
	}
	statusText := title(client.cx, status, 12, colors.Muted)
	statusText.Style.FontVariant = core.FontTabularNums
	return core.View{
		Role:      core.RoleButton,
		Label:     name + " · " + count + " · " + status,
		Style:     core.Style{Gap: 6, CornerRadius: 12},
		StyleFunc: func() core.Style { return hoverStyle(client.cx) },
		OnPress:   func(core.PressEvent) { client.playSeries(shelf, show) },
		Children:  []core.Node{art, title(client.cx, name, 14, colors.Text), statusText},
	}
}

func (client *app) seriesRootRows() []core.Node {
	colors := ui.ColorsOf(client.cx)
	var rows []core.Node
	for _, target := range client.prefs.SeriesRoots {
		name := filepath.Base(target)
		detail := filepath.Dir(target)
		prefix := "series:" + localSourceKey(target) + "/"
		for _, card := range client.homeCards {
			if card.Kind == "series" && strings.HasPrefix(card.SourceKey, prefix) && !strings.Contains(strings.TrimPrefix(card.SourceKey, prefix), "/") {
				detail = card.Title + " · " + progressSummary(card.Last)
				break
			}
		}
		detailText := title(client.cx, detail, 11.5, colors.Muted)
		detailText.Style.FontVariant = core.FontTabularNums
		rows = append(rows, core.View{
			Role:      core.RoleButton,
			Label:     name,
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(9, 10), CornerRadius: 10},
			StyleFunc: func() core.Style { return hoverStyle(client.cx) },
			OnPress:   func(core.PressEvent) { client.openSeriesRoot(target) },
			Children: []core.Node{ui.Icon(lucide.Clapperboard, 17, colors.Accent),
				box(fill.Merge(core.Style{MinWidth: core.Pt(0), Gap: 3}), title(client.cx, name, 14, colors.Text), detailText),
				ui.Icon(lucide.ChevronRight, 15, colors.Muted)},
		})
	}
	return rows
}
