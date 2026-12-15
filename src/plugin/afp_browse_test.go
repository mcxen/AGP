package plugin

import (
	"context"
	"strings"
	"testing"
)

func TestAFPMediaSourceCategorySearchAndCancellation(t *testing.T) {
	pkg := &AFPPackage{
		Protocol: ProtocolAFP1,
		Manifest: AFPManifest{Protocol: ProtocolAFP1, ID: "browse-demo", Name: "Browse Demo", Type: "video"},
		Code: `
export default {
  home() {
    return {
      categories: [{ id: "home", name: "首页", isHome: true }, { id: "hot", name: "热门" }],
      items: [{ id: "root", title: "Root" }]
    };
  },
  category(args) {
    return {
      items: [
        { id: args.id + "-p" + args.page + "-a", title: "Category " + args.page },
        { id: args.id + "-p" + args.page + "-b", title: "Category " + args.page }
      ],
      hasMore: args.page < 2
    };
  },
  search(args) {
    return { items: [{ id: "search-" + args.keyword, title: "Search " + args.keyword }], hasMore: false };
  }
};
`,
	}
	feed, err := OpenAFPMediaSource(context.Background(), pkg, "")
	if err != nil {
		t.Fatal(err)
	}
	defer feed.Close()

	caps := feed.SourceCapabilities()
	if !caps.FeedHome || !caps.Categories || !caps.RemoteSearch || !caps.PluginParams {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
	categories := feed.Categories()
	if len(categories) != 2 || categories[1].ID != "hot" {
		t.Fatalf("unexpected categories: %+v", categories)
	}
	first, err := feed.LoadCategory(context.Background(), "hot", 1)
	if err != nil || len(first.Items) != 2 || !first.HasMore {
		t.Fatalf("first category page: items=%d more=%v err=%v", len(first.Items), first.HasMore, err)
	}
	second, err := feed.LoadCategory(context.Background(), "hot", 2)
	if err != nil || len(second.Items) != 4 || second.HasMore {
		t.Fatalf("second category page: items=%d more=%v err=%v", len(second.Items), second.HasMore, err)
	}
	found, err := feed.Search(context.Background(), "abc", 1)
	if err != nil || len(found.Items) != 1 || found.Items[0].Group != "search-abc" {
		t.Fatalf("search result: %+v err=%v", found.Items, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := feed.Search(ctx, "cancelled", 1); err == nil || !strings.Contains(err.Error(), "cancel") {
		t.Fatalf("expected cancellation error, got %v", err)
	}
}
