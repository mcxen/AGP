package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/updater"
)

const (
	// fallbackAppVersion is used only when core.App().Version is empty (e.g. go test / nsgo dev).
	// Release builds produced by `nsgo build` always stamp core.App().Version via -ldflags.
	fallbackAppVersion = "0.5.2"

	githubRepoSlug = "mcxen/AGP"

	iosUpdateInterval      = 24 * time.Hour
	iosUpdateRetryInterval = time.Hour
	iosUpdateHTTPTimeout   = 12 * time.Second
	maxReleaseNotesRunes   = 600
)

var (
	githubLatestReleaseURL = "https://api.github.com/repos/" + githubRepoSlug + "/releases/latest"
	updateHTTPClient       = &http.Client{Timeout: iosUpdateHTTPTimeout}
)

type githubRelease struct {
	TagName string               `json:"tag_name"`
	Name    string               `json:"name"`
	Body    string               `json:"body"`
	HTMLURL string               `json:"html_url"`
	Assets  []githubReleaseAsset `json:"assets"`
}

type githubReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

type iosUpdateResult struct {
	Version    string
	Notes      string
	HTMLURL    string
	IPAURL     string
	AssetBytes int64
}

func currentAppVersion() string {
	if v := strings.TrimSpace(core.App().Version); v != "" {
		return strings.TrimPrefix(v, "v")
	}
	return fallbackAppVersion
}

func formatVersionLabel(v string) string {
	v = strings.TrimSpace(strings.TrimPrefix(v, "v"))
	if v == "" {
		return "未知版本"
	}
	return "v" + v
}

// isNewerVersion compares two semver-like strings (e.g. "v0.5.3" vs "0.5.2").
// Returns true iff remote is strictly greater than current.
func isNewerVersion(remote, current string) bool {
	rMain, rPre, rOK := parseSemver(remote)
	cMain, cPre, cOK := parseSemver(current)
	if !rOK || !cOK {
		return false
	}
	for i := 0; i < 3; i++ {
		if rMain[i] != cMain[i] {
			return rMain[i] > cMain[i]
		}
	}
	// Release beats prerelease for identical major.minor.patch.
	if rPre == "" && cPre != "" {
		return true
	}
	if rPre != "" && cPre == "" {
		return false
	}
	if rPre == cPre {
		return false
	}
	return comparePrerelease(rPre, cPre) > 0
}

func parseSemver(raw string) (nums [3]int, prerelease string, ok bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		prerelease = s[idx+1:]
		s = s[:idx]
	}
	if s == "" {
		return nums, "", false
	}
	parts := strings.Split(s, ".")
	if len(parts) > 3 {
		parts = parts[:3]
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return nums, "", false
		}
		nums[i] = n
	}
	return nums, prerelease, true
}

func comparePrerelease(a, b string) int {
	ap := strings.Split(a, ".")
	bp := strings.Split(b, ".")
	n := len(ap)
	if len(bp) < n {
		n = len(bp)
	}
	for i := 0; i < n; i++ {
		if ap[i] == bp[i] {
			continue
		}
		ai, aErr := strconv.Atoi(ap[i])
		bi, bErr := strconv.Atoi(bp[i])
		switch {
		case aErr == nil && bErr == nil:
			if ai < bi {
				return -1
			}
			return 1
		case aErr == nil:
			return -1
		case bErr == nil:
			return 1
		case ap[i] < bp[i]:
			return -1
		default:
			return 1
		}
	}
	switch {
	case len(ap) < len(bp):
		return -1
	case len(ap) > len(bp):
		return 1
	default:
		return 0
	}
}

func parseGitHubRelease(data []byte) (iosUpdateResult, error) {
	var rel githubRelease
	if err := json.Unmarshal(data, &rel); err != nil {
		return iosUpdateResult{}, err
	}
	ver := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(rel.TagName, "v"), "V"))
	if ver == "" {
		return iosUpdateResult{}, fmt.Errorf("release missing tag_name")
	}
	out := iosUpdateResult{
		Version: ver,
		Notes:   strings.TrimSpace(rel.Body),
		HTMLURL: strings.TrimSpace(rel.HTMLURL),
	}
	if out.HTMLURL == "" {
		out.HTMLURL = "https://github.com/" + githubRepoSlug + "/releases/tag/" + url.PathEscape(rel.TagName)
	}
	for _, asset := range rel.Assets {
		if strings.HasSuffix(strings.ToLower(asset.Name), ".ipa") && asset.BrowserDownloadURL != "" {
			out.IPAURL = asset.BrowserDownloadURL
			out.AssetBytes = asset.Size
			break
		}
	}
	return out, nil
}

func trollStoreInstallURL(ipaURL string) string {
	if strings.TrimSpace(ipaURL) == "" {
		return ""
	}
	return "apple-magnifier://install?url=" + url.QueryEscape(ipaURL)
}

func trimReleaseNotes(notes string) string {
	notes = strings.TrimSpace(notes)
	if notes == "" {
		return ""
	}
	runes := []rune(notes)
	if len(runes) <= maxReleaseNotesRunes {
		return notes
	}
	return strings.TrimSpace(string(runes[:maxReleaseNotesRunes])) + "…"
}

func fetchLatestGitHubRelease(ctx context.Context, endpoint string) (iosUpdateResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return iosUpdateResult{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "AcayFlower/"+currentAppVersion())
	resp, err := updateHTTPClient.Do(req)
	if err != nil {
		return iosUpdateResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return iosUpdateResult{}, fmt.Errorf("GitHub API 返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return iosUpdateResult{}, err
	}
	return parseGitHubRelease(body)
}

func (client *app) isIOSReleaseChannel() bool {
	return client.cx.Env().OS() == core.OSIOS
}

func (client *app) startIOSUpdateScheduler() {
	if !client.isIOSReleaseChannel() || core.App().Development || client.cx.Env().Simulated() {
		return
	}
	checkIfDue := func() {
		if !client.autoCheckUpdates.GetUntracked() {
			return
		}
		last := time.Unix(client.prefs.UpdateLastCheck, 0)
		now := client.cx.WallTime()
		if client.prefs.UpdateLastCheck > 0 && now.Sub(last) >= 0 && now.Sub(last) < iosUpdateInterval {
			return
		}
		client.checkForUpdates(true)
	}
	after(client.cx, 2500*time.Millisecond, checkIfDue)
	wasActive := true
	client.cx.Effect(func() {
		active := client.cx.Env().Lifecycle() == core.LifecycleActive
		if active && !wasActive {
			client.cx.Post(checkIfDue)
		}
		wasActive = active
	})
}

func (client *app) checkForUpdates(background bool) {
	if !client.isIOSReleaseChannel() {
		if background {
			updater.CheckInBackground(client.cx)
		} else {
			updater.Check(client.cx)
		}
		return
	}
	if client.updateChecking.GetUntracked() {
		return
	}
	client.updateChecking.Set(true)
	client.updateError.Set("")
	endpoint := githubLatestReleaseURL
	current := currentAppVersion()
	checkedAt := client.cx.WallTime()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), iosUpdateHTTPTimeout)
		res, err := fetchLatestGitHubRelease(ctx, endpoint)
		cancel()

		client.cx.Post(func() {
			client.updateChecking.Set(false)
			if err != nil {
				client.updateError.Set(err.Error())
				if background {
					// Retry after an hour rather than waiting a full day.
					client.prefs.UpdateLastCheck = checkedAt.Add(iosUpdateRetryInterval - iosUpdateInterval).Unix()
					client.persist()
					return
				}
				client.cx.ShowAlert(core.AlertConfig{
					Title:   "检查更新失败",
					Message: "无法获取最新版本信息：" + err.Error(),
					Actions: []core.AlertAction{{Label: "好", Role: core.AlertDefault}},
					Cancelable: true,
				}, func(int) {})
				return
			}

			client.updateLastCheck.Set(checkedAt)
			client.prefs.UpdateLastCheck = checkedAt.Unix()
			client.persist()

			if !isNewerVersion(res.Version, current) {
				client.updateLatest.Set("")
				if !background {
					client.cx.ShowAlert(core.AlertConfig{
						Title:      "已是最新版本",
						Message:    fmt.Sprintf("AcayFlower %s 已是最新版本。", formatVersionLabel(current)),
						Actions:    []core.AlertAction{{Label: "好", Role: core.AlertDefault}},
						Cancelable: true,
					}, func(int) {})
				}
				return
			}

			client.updateLatest.Set(res.Version)
			client.presentIOSUpdateAlert(current, res)
		})
	}()
}

func (client *app) presentIOSUpdateAlert(current string, res iosUpdateResult) {
	msg := fmt.Sprintf("检测到新版本 %s（当前 %s）。", formatVersionLabel(res.Version), formatVersionLabel(current))
	if notes := trimReleaseNotes(res.Notes); notes != "" {
		msg += "\n\n" + notes
	}

	var actions []core.AlertAction
	if res.IPAURL != "" {
		actions = append(actions,
			core.AlertAction{Label: "TrollStore 安装", Role: core.AlertDefault},
			core.AlertAction{Label: "下载 IPA"},
			core.AlertAction{Label: "稍后", Role: core.AlertCancel},
		)
	} else {
		actions = append(actions,
			core.AlertAction{Label: "打开发布页", Role: core.AlertDefault},
			core.AlertAction{Label: "稍后", Role: core.AlertCancel},
		)
	}

	client.cx.ShowAlert(core.AlertConfig{
		Title:      "发现新版本 " + formatVersionLabel(res.Version),
		Message:    msg,
		Actions:    actions,
		Cancelable: true,
	}, func(index int) {
		if res.IPAURL != "" {
			switch index {
			case 0:
				client.cx.OpenURL(trollStoreInstallURL(res.IPAURL), func(opened bool) {
					if !opened {
						client.toast(ui.ToastInfo, "未检测到 TrollStore", "正在打开 IPA 下载链接")
						client.cx.OpenURL(res.IPAURL, nil)
					}
				})
			case 1:
				client.cx.OpenURL(res.IPAURL, nil)
			}
			return
		}
		if index == 0 && res.HTMLURL != "" {
			client.cx.OpenURL(res.HTMLURL, nil)
		}
	})
}

func (client *app) updateSettingsSection() core.Node {
	isIOS := client.isIOSReleaseChannel()
	version := formatVersionLabel(currentAppVersion())

	detailFunc := func() string {
		if isIOS {
			if client.updateChecking.Get() {
				return "正在检查 GitHub 最新发布…"
			}
			if latest := client.updateLatest.Get(); latest != "" {
				return fmt.Sprintf("发现新版本 %s（当前 %s）", formatVersionLabel(latest), version)
			}
			if errMsg := client.updateError.Get(); errMsg != "" {
				return fmt.Sprintf("当前 %s · 上次检查失败", version)
			}
			if last := client.updateLastCheck.Get(); !last.IsZero() {
				return fmt.Sprintf("当前 %s · 上次检查 %s", version, last.Local().Format("01-02 15:04"))
			}
			return fmt.Sprintf("当前 %s · 支持 IPA 下载与 TrollStore 安装", version)
		}

		st := updater.Status(client.cx)
		switch st.Phase {
		case updater.PhaseDownloading:
			if st.Total > 0 {
				return fmt.Sprintf("正在下载更新 %d%%…", int(st.Fraction()*100+0.5))
			}
			return "正在下载更新…"
		case updater.PhaseInstalling:
			return "正在验证并安装更新…"
		}
		if st.Available != "" {
			return fmt.Sprintf("发现新版本 %s（当前 %s）", formatVersionLabel(st.Available), version)
		}
		switch st.Capability.Managed {
		case updater.ManagedSelf:
			if !st.LastCheck.IsZero() {
				return fmt.Sprintf("当前 %s · 上次检查 %s", version, st.LastCheck.Local().Format("01-02 15:04"))
			}
			return fmt.Sprintf("当前 %s · 支持应用内签名自动更新", version)
		case updater.ManagedPage:
			return fmt.Sprintf("当前 %s · 检查并前往发布页更新", version)
		case updater.ManagedStore:
			if st.Capability.Store != "" {
				return fmt.Sprintf("当前 %s · 由 %s 管理更新", version, st.Capability.Store)
			}
			return fmt.Sprintf("当前 %s · 由应用商店管理更新", version)
		case updater.ManagedDevelopment:
			return fmt.Sprintf("当前 %s · 开发构建（发布版启用自动更新）", version)
		default:
			return fmt.Sprintf("当前 %s", version)
		}
	}

	valueFunc := func() string {
		if isIOS {
			if client.updateChecking.Get() {
				return "检查中…"
			}
			if latest := client.updateLatest.Get(); latest != "" {
				return formatVersionLabel(latest)
			}
			return version
		}
		st := updater.Status(client.cx)
		if st.Phase == updater.PhaseDownloading && st.Total > 0 {
			return fmt.Sprintf("%d%%", int(st.Fraction()*100+0.5))
		}
		if st.Available != "" {
			return formatVersionLabel(st.Available)
		}
		return version
	}

	progressBar := core.Show{
		When: func() bool {
			if isIOS {
				return false
			}
			phase := updater.Status(client.cx).Phase
			return phase == updater.PhaseDownloading || phase == updater.PhaseInstalling
		},
		Then: func(*core.Scope) core.Node {
			return ui.Progress{
				Label: "更新下载进度",
				Value: func() float32 {
					return float32(updater.Status(client.cx).Fraction() * 100)
				},
				Indeterminate: func() bool {
					st := updater.Status(client.cx)
					return st.Phase == updater.PhaseInstalling || st.Total <= 0
				},
				Style: core.Style{Margin: core.Edges{Top: 6}},
			}
		},
	}

	rows := []core.Node{
		ui.FormRow{
			TestID:     "settings-check-updates",
			Icon:       lucide.Download,
			Title:      "检查更新",
			DetailFunc: detailFunc,
			Value:      valueFunc,
			Below:      progressBar,
			Disabled: func() bool {
				if isIOS {
					return client.updateChecking.Get()
				}
				return updater.Status(client.cx).Phase != updater.PhaseIdle
			},
			OnPress: func() {
				client.checkForUpdates(false)
			},
		},
	}

	if isIOS {
		rows = append(rows, ui.FormRow{
			TestID: "settings-auto-updates",
			Title:  "自动检查更新",
			Detail: "每天启动时后台检测 GitHub 新版本",
			Control: ui.Switch{
				Label:   "自动检查更新",
				Checked: client.autoCheckUpdates.Get,
				OnChange: func(on bool) {
					client.autoCheckUpdates.Set(on)
					client.prefs.AutoCheckUpdates = boolPtr(on)
					client.persist()
				},
			},
		})
	} else {
		raw := core.UpdaterStatus(client.cx)
		canAutoCheck := raw.Managed == updater.ManagedSelf || raw.Managed == updater.ManagedPage
		if canAutoCheck {
			rows = append(rows, ui.FormRow{
				TestID: "settings-auto-updates",
				Title:  "自动检查更新",
				Detail: "定期在后台检查新版本",
				Control: ui.Switch{
					Label: "自动检查更新",
					Checked: func() bool {
						return updater.Status(client.cx).AutomaticChecks
					},
					OnChange: func(on bool) {
						updater.SetAutomaticChecks(client.cx, on)
					},
				},
			})
		}
		if client.cx.Env().OS() == core.OSMacOS && raw.NativePreferences {
			rows = append(rows, ui.FormRow{
				TestID: "settings-auto-download-updates",
				Title:  "自动下载更新",
				Detail: "在后台静默下载已验证的安装包",
				Control: ui.Switch{
					Label: "自动下载更新",
					Checked: func() bool {
						return updater.Status(client.cx).AutomaticDownloads
					},
					OnChange: func(on bool) {
						updater.SetAutomaticDownloads(client.cx, on)
					},
				},
			})
		}
	}

	return ui.FormSection{
		Title:    "软件更新",
		Children: rows,
	}
}
