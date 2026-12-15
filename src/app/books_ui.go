package app

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"path/filepath"
	"sync"

	"github.com/mcxen/AGP/src/source"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
)

var shelfWood = sync.OnceValue(func() *image.RGBA {
	wood := image.NewRGBA(image.Rect(0, 0, 1024, 48))
	for row := 0; row < 48; row++ {
		for column := 0; column < 1024; column++ {
			across := float64(column) / 1024
			grain := float64(row) + 1.9*math.Sin(across*8+float64(row)*.11) + math.Sin(across*35)*.3
			shade := int(6*math.Sin(grain*3)+4*math.Cos(grain*5+across*3)) + (column*37+row*13)%7
			switch {
			case row < 2:
				shade += 44
			case row < 13:
				shade += 28 - row*2
			case row == 13:
				shade -= 32
			case row < 17:
				shade += 45
			case row > 43:
				shade -= 38
			default:
				shade -= row / 3
			}
			wood.SetRGBA(column, row, color.RGBA{uint8(164 + shade), uint8(107 + shade), uint8(61 + shade), 255})
		}
	}
	return wood
})

func (client *app) bookCard(book shelfBook, width core.Points, index int) core.Node {
	selected := client.expandedBook == book.id
	cover := client.bookArt[book.id]
	ink := core.RGB(0xfff4df)
	label := book.kind
	if selected {
		label += " · 收起"
	}
	palette := []uint32{0x2c6665, 0x864434, 0x344d70, 0x71516c, 0x795b2e}
	base := core.RGB(palette[index%len(palette)])
	icon := lucide.FolderOpen
	if book.kind == "短剧" {
		icon = lucide.Clapperboard
	} else if book.kind == "订阅" {
		icon = lucide.Radio
	}
	art := []core.Node{glyph(icon(), 34, core.RGBA(0xffe4b7, .78))}
	var signal *core.Signal[core.ImageSource]
	if filepath.IsAbs(cover.File.Path) {
		signal = client.thumbs.localThumbnail(cover.File.Path, cover.File.Size, cover.File.Modified, cover.Fallback)
	} else if cover.Remote != "" {
		if selected && len(client.preview.items) > 0 && client.preview.items[0].Read != nil {
			signal = client.thumbs.webThumbnail(cover.Remote, client.preview.items[0].Read)
		} else {
			signal = client.thumbs.webThumbnail(cover.Remote, nil)
		}
	}
	if signal != nil {
		art = append(art, core.Image{Style: layer(), ResizeMode: core.Cover, SourceFunc: signal.Get})
	}
	art = append(art,
		box(layer().Merge(core.Style{Gradients: []core.Gradient{core.LinearGradient(180, core.RGBA(0x140b06, .12), core.RGBA(0x140b06, .02), core.RGBA(0x120905, .93))}})),
		box(core.Style{Position: core.Absolute, Top: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Width: core.Pt(12), Gradients: []core.Gradient{core.LinearGradient(90, core.RGBA(0x100703, .48), core.RGBA(0xffffff, .21), core.RGBA(0x0b0603, .32), core.RGBA(0x0b0603, 0))}}),
		box(core.Style{Position: core.Absolute, Top: core.Pt(10), Left: core.Pt(15), Padding: core.Symmetric(3, 7), Background: core.RGBA(0x1d1009, .61), CornerRadius: 5},
			ui.Text(label, 11, ui.Medium, func() core.Color { return ink })),
	)
	text := []core.Node{core.Text{Content: book.name, MaxLines: 2, EllipsizeMode: core.EllipsizeTail, Style: core.Style{Color: ink, FontWeight: ui.Semibold, FontSize: 16, LineHeight: 21}}}
	if book.last.Name != "" {
		text = append(text, core.Text{Content: progressSummary(book.last), MaxLines: 2, EllipsizeMode: core.EllipsizeMiddle, Style: core.Style{Color: core.RGB(0xeee2cb), FontSize: 11, LineHeight: 15, FontVariant: core.FontTabularNums}})
		if book.last.Duration > 0 {
			text = append(text, client.homeProgressBar(book.last))
		}
	}
	art = append(art, box(core.Style{Position: core.Absolute, Left: core.Pt(16), Right: core.Pt(10), Bottom: core.Pt(13), Gap: 5}, text...))
	border := core.RGBA(0xffffff, .18)
	if selected {
		border = core.RGB(0xffcd83)
	}
	return core.View{
		TestID: fmt.Sprintf("home-book-%d", index), Role: core.RoleButton, Label: book.name + " · " + label,
		Style:    core.Style{Width: core.Pt(width), Height: core.Pt(width * 1.36), CornerRadius: 8, ShadowColor: core.RGBA(0x100703, .55), ShadowOffset: core.Point{X: 3, Y: 4}, ShadowRadius: 6, Background: base, Hover: &core.Style{Opacity: core.Alpha(.9)}, FocusVisible: ui.FocusRing(client.cx, 2)},
		OnPress:  func(core.PressEvent) { client.expandBook(book) },
		Children: []core.Node{box(fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Overflow: core.Hidden, BorderWidth: 1, BorderColor: border, CornerRadius: 8}), art...)},
	}
}

func (client *app) bookDetails(book shelfBook) core.Node {
	colors := ui.ColorsOf(client.cx)
	preview := client.preview
	header := []core.Node{title(client.cx, book.name, 15, colors.Text), box(fill)}
	if book.pin.ID != "" {
		header = append(header, pillIcon(client.cx, "移除置顶", lucide.PinOff, nil, colors.Muted, func() { client.collapseBook(); client.removeHomePin(book.pin.ID) }))
	}
	if !preview.busy {
		label := "打开全部"
		if book.kind == "文件夹" && book.last.ItemID != "" {
			label = "继续观看"
		}
		header = append(header, ui.Button{Text: label, Icon: lucide.ArrowRight, Variant: ui.ButtonSecondary, Style: core.Style{FlexShrink: core.NoShrink}, OnPress: func() { client.openBook(book, source.Item{}) }})
	}
	header = append(header, pillIcon(client.cx, "收起预览", lucide.ChevronUp, nil, colors.Muted, client.collapseBook))
	var tiles []core.Node
	addTile := func(name string, sig *core.Signal[core.ImageSource], open func()) {
		art := []core.Node{ui.Icon(lucide.Folder, 20, colors.Muted)}
		if sig != nil {
			art = append(art, core.Image{Style: layer(), ResizeMode: core.Cover, SourceFunc: sig.Get})
		}
		tiles = append(tiles, core.View{
			Role: core.RoleButton, Label: name, Style: core.Style{Width: core.Pt(122), Gap: 6, CornerRadius: 8, FocusVisible: ui.FocusRing(client.cx, 2)}, OnPress: func(core.PressEvent) { open() },
			Children: []core.Node{box(core.Style{Height: core.Pt(85), CornerRadius: 8, Overflow: core.Hidden, Background: colors.Inset(), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, art...), title(client.cx, name, 12, colors.Text)},
		})
	}
	if preview.shelf != nil {
		for _, show := range preview.shelf.shows[:min(len(preview.shelf.shows), 6)] {
			addTile(show.title(book.name), client.thumbs.seriesPoster(preview.shelf.root, show), func() { client.playSeries(preview.shelf, show) })
		}
	}
	for _, item := range preview.items {
		var sig *core.Signal[core.ImageSource]
		if filepath.IsAbs(item.URI) {
			sig = client.thumbs.localThumbnail(item.URI, item.Size, item.Modified.UnixNano(), "")
		} else if item.Read != nil && item.URI != "" {
			sig = client.thumbs.webThumbnail(remoteThumbKey(book.id, item.URI), item.Read)
		}
		addTile(item.Name, sig, func() { client.openBook(book, item) })
	}
	var body core.Node
	switch {
	case preview.busy:
		body = box(core.Style{Height: core.Pt(116), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8}, appSpinner(client.cx, "正在加载预览", false), ui.Text("正在加载预览…", 12, ui.Regular, colors.Muted))
	case preview.err != "":
		body = box(core.Style{MinHeight: core.Pt(116), JustifyContent: core.JustifyCenter}, core.Text{Content: preview.err, MaxLines: 2, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(colors.Muted)})
	case len(tiles) == 0:
		body = box(core.Style{Height: core.Pt(116), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, ui.Text("暂无可预览的内容", 13, ui.Regular, colors.Muted))
	default:
		body = core.Scroll{Horizontal: true, Style: core.Style{Height: core.Pt(116)}, Children: []core.Node{box(core.Style{Direction: core.Row, Gap: 12}, tiles...)}}
	}
	return core.View{TestID: "book-preview", Style: core.Style{Padding: core.All(14), CornerRadius: 14, Gap: 12, Margin: core.Edges{Top: 16}}, StyleFunc: ui.Filled(colors.Surface), Children: []core.Node{box(core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter}, header...), body}}
}

func (client *app) homeWelcomeView(cx *core.Scope, underNav bool, scrollRef *core.Ref) core.Node {
	colors := ui.ColorsOf(cx)
	onMobile := mobile.IsAvailable(cx)
	available := core.NewSignal(cx, core.Points(0))
	albumLabel := "系统相册"
	if onMobile {
		albumLabel = "添加相册"
	}
	var header core.Node
	if onMobile {
		var headerRows []core.Node
		if !underNav {
			headerRows = append(headerRows, core.View{
				Style: core.Style{Gap: 3},
				Children: []core.Node{
					title(cx, "我的书架", 22, colors.Text),
					core.Text{
						Content:   "打开媒体源，或从下方书架继续观看",
						MaxLines:  1,
						Style:     core.Style{FontSize: 12.5},
						StyleFunc: ui.Colored(colors.Muted),
					},
				},
			})
		}
		headerRows = append(headerRows,
			box(
				core.Style{Direction: core.Row, Gap: 8},
				ui.Button{Text: albumLabel, Icon: lucide.Images, Variant: ui.ButtonPrimary, Flex: 1, OnPress: client.album},
				ui.Button{Text: "本地短剧", Icon: lucide.Clapperboard, Variant: ui.ButtonSecondary, Flex: 1, OnPress: client.pickSeriesRoot},
			),
			box(
				core.Style{Direction: core.Row, Gap: 8},
				ui.Button{Text: "打开文件夹", Icon: lucide.FolderOpen, Variant: ui.ButtonSecondary, Flex: 1, OnPress: client.pickDirectory},
				ui.Button{Text: "媒体源", Icon: lucide.FolderKanban, Variant: ui.ButtonSecondary, Flex: 1, OnPress: func() { client.show("sources") }},
			),
		)
		header = core.View{TestID: "home-header", Style: core.Style{Gap: 8}, Children: headerRows}
	} else {
		header = box(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap},
			title(cx, "AcayFlower", 24, colors.Text), box(fill),
			ui.Button{Text: albumLabel, Icon: lucide.Images, Variant: ui.ButtonSecondary, OnPress: client.album},
			ui.Button{Text: "本地短剧", Icon: lucide.Clapperboard, Variant: ui.ButtonPrimary, OnPress: client.pickSeriesRoot},
			ui.Button{Text: "打开文件夹", Icon: lucide.FolderOpen, Variant: ui.ButtonSecondary, OnPress: client.pickDirectory},
			pillIcon(cx, "切换与管理媒体源", lucide.FolderKanban, nil, colors.Muted, func() { client.show("sources") }),
			pillIcon(cx, "设置", lucide.Settings, nil, colors.Muted, func() { client.show("sort") }))
	}
	rows := core.Dynamic(func(*core.Scope) core.Node {
		_ = client.homeRev.Get()
		books := client.homeBooks()
		width := available.Get()
		if width <= 0 {
			return nil
		}
		gap := core.Points(24)
		sidePad := core.Points(12)
		if onMobile {
			gap = 14
			sidePad = 8
		}
		columns := max(2, int(width/174))
		cardWidth := min(core.Points(166), (width-sidePad*2-gap*core.Points(columns-1))/core.Points(columns))
		if cardWidth < 80 {
			cardWidth = 80
		}
		var content []core.Node
		for start := 0; start < len(books) || start == 0; start += columns {
			var cards []core.Node
			var expanded shelfBook
			for index := start; index < min(start+columns, len(books)); index++ {
				book := books[index]
				cards = append(cards, client.bookCard(book, cardWidth, index))
				if book.id == client.expandedBook {
					expanded = book
				}
			}
			if len(cards) == 0 {
				cards = append(cards, ui.Text("添加目录或短剧开始观看", 14, ui.Medium, colors.Muted))
			}
			content = append(content,
				box(core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: gap, Padding: core.Edges{Top: 22, Left: sidePad, Right: sidePad}, MinHeight: core.Pt(138)}, cards...),
				core.View{Style: core.Style{Height: core.Pt(17), CornerRadius: 3, ShadowColor: core.RGBA(0x281408, .40), ShadowOffset: core.Point{Y: 5}, ShadowRadius: 7}, Children: []core.Node{core.Image{Style: layer(), ResizeMode: core.Stretch, Source: core.ImageSource{Pixels: shelfWood()}}}},
			)
			if expanded.id != "" {
				content = append(content, client.bookDetails(expanded))
			}
		}
		return box(core.Style{}, content...)
	})
	scrollStyle := layer()
	if underNav {
		scrollStyle = fill
	}
	return core.Scroll{
		Ref:    scrollRef,
		TestID: "home-scroll",
		Style:  scrollStyle,
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Background()}
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					if !onMobile {
						return core.Style{Padding: core.Edges{Top: 62, Left: 22, Right: 22, Bottom: 36}}
					}
					top := core.Points(12)
					if !underNav {
						top = mobileTopBarClearance(cx) + 8
					}
					return core.Style{
						Padding: core.Edges{
							Top:    top,
							Left:   16,
							Right:  16,
							Bottom: 28 + mobileBottomClearance(cx),
						},
					}
				},
				Children: []core.Node{
					header,
					core.View{
						OnLayout: func(bounds core.Bounds) { available.Set(bounds.Size.Width) },
						Children: []core.Node{rows},
					},
				},
			},
		},
	}
}
