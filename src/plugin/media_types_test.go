package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMediaTypeAllowsOnlyVisualMedia(t *testing.T) {
	allowed := map[string]string{
		"video": "video", "shortdrama": "video", "drama": "video",
		"comic": "image", "manga": "image", "photo": "image", "": "feed",
	}
	for kind, want := range allowed {
		if got := MediaType(kind, ""); got != want {
			t.Fatalf("MediaType(%q) = %q, want %q", kind, got, want)
		}
	}
	for _, kind := range []string{"music", "novel", "audio", "book", "lyrics"} {
		if MediaType(kind, "") != "" {
			t.Fatalf("MediaType(%q) should reject non-visual media", kind)
		}
	}
}

func TestParseIndexFiltersCommunityNonMedia(t *testing.T) {
	path := filepath.Join("..", "..", "plugins", "idj-afp1", "index.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := ParseIndex(data, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 68 {
		t.Fatalf("visual media entries = %d, want 68", len(entries))
	}
	for _, entry := range entries {
		if MediaType(entry.Type, "") == "" {
			t.Fatalf("unsupported entry slipped through: %s (%s)", entry.ID, entry.Type)
		}
	}
}

func TestPrimaryStreamRejectsAudioOnly(t *testing.T) {
	result := AFPPlayResult{Streams: []AFPStream{
		{URL: "https://example.com/audio.mp3", Format: "mp3"},
		{URL: "https://example.com/video.m3u8", Format: "hls"},
	}}
	stream, ok := result.PrimaryStream()
	if !ok || stream.URL != "https://example.com/video.m3u8" {
		t.Fatalf("unexpected stream: %+v, %v", stream, ok)
	}
	if _, ok := (AFPPlayResult{URL: "https://example.com/audio.flac"}).PrimaryStream(); ok {
		t.Fatal("audio-only stream was accepted")
	}
}

func TestMarketIndexJSONShapeKeepsMediaFields(t *testing.T) {
	data := []byte(`{"widgets":[{"id":"movie","name":"Movie","type":"video","cover":"a.jpg","screenshots":["b.jpg"],"file":"movie.afplugin"},{"id":"song","name":"Song","type":"music","file":"song.afplugin"}]}`)
	index, err := decodeMarketIndex(data, "https://example.test/index.json", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(index.Widgets) != 1 || index.Widgets[0].Cover == "" || len(index.Widgets[0].Screenshots) != 1 {
		t.Fatalf("unexpected filtered market index: %+v", index.Widgets)
	}
	var roundtrip MarketIndex
	if json.Unmarshal(data, &roundtrip) != nil || roundtrip.Widgets[0].Cover == "" {
		t.Fatal("market cover fields are not round-trippable")
	}
}
