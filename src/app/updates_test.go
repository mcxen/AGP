package app

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/project"
	"github.com/nsgo-dev/nsgo/updater/updatekey"
)

func TestSemverComparison(t *testing.T) {
	cases := []struct {
		remote  string
		current string
		want    bool
	}{
		{"0.5.3", "0.5.2", true},
		{"v0.5.3", "0.5.2", true},
		{"v1.0.0", "0.9.9", true},
		{"0.5.2", "0.5.2", false},
		{"v0.5.2", "0.5.2", false},
		{"0.5.1", "0.5.2", false},
		{"0.5.2", "0.5.2-beta.1", true},
		{"0.5.2-beta.1", "0.5.2", false},
		{"0.5.2-beta.2", "0.5.2-beta.1", true},
		{"0.5.2-beta.10", "0.5.2-beta.2", true},
		{"invalid", "0.5.2", false},
		{"0.5.3", "invalid", false},
	}
	for _, tc := range cases {
		if got := isNewerVersion(tc.remote, tc.current); got != tc.want {
			t.Errorf("isNewerVersion(%q, %q) = %v, want %v", tc.remote, tc.current, got, tc.want)
		}
	}
}

func TestParseGitHubReleaseAndTrollStoreURL(t *testing.T) {
	payload := `{
		"tag_name": "v0.6.0",
		"name": "AcayFlower v0.6.0",
		"body": "新增全平台自动更新支持。",
		"html_url": "https://github.com/mcxen/AGP/releases/tag/v0.6.0",
		"assets": [
			{"name": "acayflower-0.6.0-macos-arm64.dmg", "browser_download_url": "https://example.com/mac.dmg", "size": 100},
			{"name": "acayflower-0.6.0-ios.ipa", "browser_download_url": "https://github.com/mcxen/AGP/releases/download/v0.6.0/acayflower-0.6.0-ios.ipa", "size": 12345678}
		]
	}`
	res, err := parseGitHubRelease([]byte(payload))
	if err != nil {
		t.Fatalf("parseGitHubRelease: %v", err)
	}
	if res.Version != "0.6.0" {
		t.Fatalf("Version = %q, want 0.6.0", res.Version)
	}
	if res.IPAURL != "https://github.com/mcxen/AGP/releases/download/v0.6.0/acayflower-0.6.0-ios.ipa" {
		t.Fatalf("IPAURL = %q", res.IPAURL)
	}
	troll := trollStoreInstallURL(res.IPAURL)
	if !strings.HasPrefix(troll, "apple-magnifier://install?url=") || !strings.Contains(troll, "acayflower-0.6.0-ios.ipa") {
		t.Fatalf("unexpected TrollStore URL: %q", troll)
	}
}

func TestNSGoManifestUpdatesConfig(t *testing.T) {
	cfg, err := project.Load(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("project.Load failed: %v", err)
	}
	if cfg.Releases.GitHub != githubRepoSlug {
		t.Fatalf("release.github = %q, want %q", cfg.Releases.GitHub, githubRepoSlug)
	}
	if cfg.Updates.Key == "" {
		t.Fatal("updates.key is empty")
	}
	if _, err := updatekey.DecodePublic(cfg.Updates.Key); err != nil {
		t.Fatalf("updates.key is invalid Ed25519 public key: %v", err)
	}
	if !cfg.UpdatesAutomatic() {
		t.Fatal("expected updates.automatic=true")
	}
	if cfg.Channel() != project.ChannelDirect {
		t.Fatalf("updates channel = %q, want %q", cfg.Channel(), project.ChannelDirect)
	}
}

func TestIOSUpdateCheckFlowAndSettingsLayout(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	prevURL := githubLatestReleaseURL
	prevClient := updateHTTPClient
	githubLatestReleaseURL = srv.URL
	updateHTTPClient = srv.Client()
	t.Cleanup(func() {
		githubLatestReleaseURL = prevURL
		updateHTTPClient = prevClient
	})

	var client *app
	testApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		client = newApp(cx, filepath.Join(t.TempDir(), "library.json"))
		return client.layout()
	},
		nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}),
		nsgotest.Size(390, 844),
		nsgotest.PendingAlerts(),
	)

	// Switch to 设置 tab (tab index 3).
	testApp.Post(func() { client.mobileTab.Set(3) })
	testApp.Settle()

	if !testApp.Exists("id:settings-check-updates") {
		t.Fatal("expected settings-check-updates row in iOS Settings")
	}
	if !testApp.Exists("id:settings-auto-updates") {
		t.Fatal("expected settings-auto-updates toggle in iOS Settings")
	}
	rowNode := testApp.FindMounted("id:settings-check-updates")
	if rowNode == nil {
		t.Fatal("settings-check-updates not mounted in iOS Settings")
	}
	assertInsideX(t, "iOS settings-check-updates", rowNode.Bounds(), 390)

	// 1. Newer release available -> alert offers TrollStore 安装 and 下载 IPA.
	ipaURL := "https://github.com/mcxen/AGP/releases/download/v9.9.0/acayflower-9.9.0-ios.ipa"
	body = `{"tag_name":"v9.9.0","body":"修复若干问题并支持自动更新","html_url":"https://github.com/mcxen/AGP/releases/tag/v9.9.0","assets":[{"name":"acayflower-9.9.0-ios.ipa","browser_download_url":"` + ipaURL + `","size":1024}]}`

	testApp.Post(func() { client.checkForUpdates(false) })
	deadline := time.Now().Add(3 * time.Second)
	for len(testApp.Alerts()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		testApp.Settle()
	}
	alerts := testApp.Alerts()
	if len(alerts) != 1 {
		t.Fatalf("expected 1 update alert, got %+v", alerts)
	}
	if !strings.Contains(alerts[0].Title, "v9.9.0") {
		t.Fatalf("unexpected alert title: %q", alerts[0].Title)
	}
	if len(alerts[0].Actions) != 3 || alerts[0].Actions[0].Label != "TrollStore 安装" || alerts[0].Actions[1].Label != "下载 IPA" {
		t.Fatalf("unexpected alert actions: %+v", alerts[0].Actions)
	}
	testApp.Answer(0)
	testApp.Settle()
	if len(testApp.OpenedURLs) != 1 || testApp.OpenedURLs[0] != trollStoreInstallURL(ipaURL) {
		t.Fatalf("expected TrollStore install URL, got %v", testApp.OpenedURLs)
	}

	// 2. Same version -> up-to-date alert.
	body = `{"tag_name":"v` + currentAppVersion() + `","html_url":"https://github.com/mcxen/AGP/releases/tag/v` + currentAppVersion() + `","assets":[]}`
	testApp.Post(func() { client.checkForUpdates(false) })
	deadline = time.Now().Add(3 * time.Second)
	for len(testApp.Alerts()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		testApp.Settle()
	}
	alerts = testApp.Alerts()
	if len(alerts) != 1 || alerts[0].Title != "已是最新版本" {
		t.Fatalf("expected up-to-date alert, got %+v", alerts)
	}
	testApp.Answer(0)
}

func TestDesktopUpdateSettingsAndCheckAction(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h core.Points
	}{
		{"1320x840", 1320, 840},
		{"900x760", 900, 760},
	} {
		t.Run(size.name, func(t *testing.T) {
			var client *app
			testApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				client = newApp(cx, filepath.Join(t.TempDir(), "library.json"))
				return client.layout()
			},
				nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}),
				nsgotest.Size(size.w, size.h),
				nsgotest.PendingAlerts(),
			)
			testApp.Update = func(bool) core.UpdateCheck {
				return core.UpdateCheck{
					App:     "AcayFlower",
					Current: currentAppVersion(),
					Version: "9.9.0",
					URL:     "https://github.com/mcxen/AGP/releases/tag/v9.9.0",
				}
			}

			testApp.Post(func() { client.show("sort") })
			testApp.Settle()

			if !testApp.Exists("id:settings-check-updates") {
				t.Fatal("expected settings-check-updates row in desktop Settings")
			}
			rowNode := testApp.FindMounted("id:settings-check-updates")
			if rowNode == nil {
				t.Fatal("settings-check-updates not mounted in desktop Settings")
			}
			assertInsideX(t, "desktop settings-check-updates", rowNode.Bounds(), size.w)

			testApp.Post(func() { client.checkForUpdates(false) })
			testApp.Settle()
			if len(testApp.UpdateChecks) != 1 || testApp.UpdateChecks[0] {
				t.Fatalf("expected one manual updater check, got %v", testApp.UpdateChecks)
			}
			if alerts := testApp.Alerts(); len(alerts) != 1 {
				t.Fatalf("expected updater alert, got %+v", alerts)
			}
		})
	}
}
