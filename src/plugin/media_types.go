package plugin

import (
	"errors"
	"net/url"
	"path"
	"strings"

	"github.com/mcxen/AGP/src/source"
)

var errMediaType = errors.New("仅支持视频、短剧、图片和图文媒体订阅")

// MediaType maps a plugin category to the two media families AcayFlower can render.
func MediaType(kind, category string) string {
	if strings.TrimSpace(kind) == "" {
		kind = category
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "shortdrama", "drama", "movie", "video", "tv", "live":
		return "video"
	case "image", "images", "photo", "photos", "gallery", "album", "comic", "manga", "picture":
		return "image"
	case "", "media", "feed", "mixed", "creator":
		return "feed"
	}
	return ""
}

func (index *MarketIndex) FilterMedia() {
	kept := index.Widgets[:0]
	for _, widget := range index.Widgets {
		if MediaType(widget.Type, widget.Category) != "" {
			kept = append(kept, widget)
		}
	}
	index.Widgets = kept
}

func audioOnly(raw, format string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return true
	}
	isAudio := func(value string) bool {
		value = strings.ToLower(strings.TrimSpace(value))
		switch value {
		case "audio", ".mp3", ".aac", ".flac", ".m4a", ".wav", ".opus", ".ogg", ".wma", ".aiff":
			return true
		}
		return strings.HasPrefix(value, "audio/")
	}
	return isAudio(format) || isAudio(path.Ext(parsed.Path))
}

func mediaKind(kind, raw string) source.Kind {
	raw = strings.TrimSpace(raw)
	if raw == "" || audioOnly(raw, kind) {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "video":
		return source.Video
	case "image", "photo", "picture":
		return source.Image
	case "":
		parsed, _ := url.Parse(raw)
		if source.Type(parsed.Path) == source.Video {
			return source.Video
		}
		return source.Image
	}
	return ""
}
