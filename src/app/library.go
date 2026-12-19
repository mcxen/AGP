package app

import (
	"cmp"
	"encoding/json"
	"hash/maphash"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mcxen/AGP/src/plugin"
	"github.com/mcxen/AGP/src/source"
)

var orders = []string{"文件名", "文件类型", "修改时间", "拍摄时间", "文件大小", "随机"}

type rule struct {
	Order                           int
	Descending, Separate, Recursive bool
	Last                            string
}

type mcpSettings struct {
	Enabled   bool   `json:"enabled"`
	Port      int    `json:"port,omitempty"`
	LAN       bool   `json:"lan,omitempty"`
	ReadOnly  bool   `json:"read_only,omitempty"`
	Key       string `json:"key,omitempty"`
	PublicURL string `json:"public_url,omitempty"`
}

func (m mcpSettings) portOrDefault() int {
	if m.Port >= 1024 && m.Port <= 65535 {
		return m.Port
	}
	return 19830
}

// HomePin stores a user-pinned subscription, plugin preset, or folder on the Home screen.
type HomePin struct {
	ID     string            `json:"id"`
	Kind   string            `json:"kind"` // "plugin" or "local"
	Title  string            `json:"title"`
	Sub    string            `json:"sub,omitempty"`
	Target string            `json:"target"` // pluginID or local folder path
	Params map[string]string `json:"params,omitempty"`
}

// MediaProgress is the last viewed media for a source. It is intentionally
// compact so the SQLite history cache can restore the Home screen quickly.
type MediaProgress struct {
	Key       string    `json:"key"`
	SourceKey string    `json:"source_key"`
	ItemID    string    `json:"item_id"`
	Name      string    `json:"name"`
	URI       string    `json:"uri,omitempty"`
	Kind      string    `json:"kind,omitempty"`
	Position  float64   `json:"position,omitempty"`
	Duration  float64   `json:"duration,omitempty"`
	Updated   time.Time `json:"updated,omitempty"`
}

type preferences struct {
	Folders         map[string]rule
	Favorites       map[string]bool
	History         []string
	Local           []string
	SeriesRoots     []string `json:"series_roots,omitempty"`
	Resume          map[string]float64
	Progress        map[string]MediaProgress `json:"progress,omitempty"`
	Volume          float64
	Rate            float64
	Loop            *bool
	SeriesAutoNext  *bool `json:"series_auto_next,omitempty"`
	AutoHide        *bool
	Enhance         int
	FitCover        bool
	FeedMode        bool `json:"feed_mode,omitempty"`
	GridMode        bool
	HideLibrary     bool
	HideQueue       bool
	SidebarExpanded bool                         `json:"sidebar_expanded,omitempty"`
	HomeInitialized bool                         `json:"home_initialized,omitempty"`
	HomePins        []HomePin                    `json:"home_pins,omitempty"`
	PluginParams    map[string]map[string]string `json:"plugin_params,omitempty"`
	MarketSources   []plugin.MarketSource        `json:"market_sources,omitempty"`
	ActiveMarket     string                       `json:"active_market,omitempty"`
	MCP              mcpSettings                  `json:"mcp,omitempty"`
	AutoCheckUpdates *bool                        `json:"auto_check_updates,omitempty"`
	UpdateLastCheck  int64                        `json:"update_last_check,omitempty"`
}

func boolPtr(v bool) *bool { return &v }

func (prefs preferences) autoCheckUpdatesEnabled() bool {
	if prefs.AutoCheckUpdates == nil {
		return true
	}
	return *prefs.AutoCheckUpdates
}

func (prefs preferences) loopEnabled() bool {
	if prefs.Loop == nil {
		return true
	}
	return *prefs.Loop
}

func (prefs preferences) seriesAutoNextEnabled() bool {
	if prefs.SeriesAutoNext == nil {
		return true
	}
	return *prefs.SeriesAutoNext
}

func (prefs preferences) autoHideEnabled() bool {
	if prefs.AutoHide == nil {
		return true
	}
	return *prefs.AutoHide
}

func readPreferences(file string) preferences {
	var prefs preferences
	data, _ := os.ReadFile(file)
	if json.Unmarshal(data, &prefs) != nil {
		prefs = preferences{}
	}
	if prefs.Folders == nil {
		prefs.Folders = map[string]rule{}
	}
	if prefs.Favorites == nil {
		prefs.Favorites = map[string]bool{}
	}
	if prefs.Resume == nil {
		prefs.Resume = map[string]float64{}
	}
	if prefs.Progress == nil {
		prefs.Progress = map[string]MediaProgress{}
	}
	if prefs.PluginParams == nil {
		prefs.PluginParams = map[string]map[string]string{}
	}
	if !prefs.HomeInitialized {
		prefs.HomeInitialized = true
		prefs.HomePins = []HomePin{{
			ID:     "pin-cum-default",
			Kind:   "plugin",
			Title:  "cum.st · Patreon 6255090",
			Sub:    plugin.DefaultCumCreatorURL,
			Target: plugin.BuiltinCumPluginID,
			Params: map[string]string{
				"creator_url": plugin.DefaultCumCreatorURL,
			},
		}}
	}
	if prefs.Volume <= 0 || prefs.Volume > 1 {
		prefs.Volume = 1
	}
	if prefs.Rate < 0.25 || prefs.Rate > 4 {
		prefs.Rate = 1
	}
	if prefs.Enhance < 0 || prefs.Enhance > 2 {
		prefs.Enhance = 0
	}
	for key, value := range prefs.Folders {
		if value.Order < 0 || value.Order >= len(orders) {
			value.Order = 0
			prefs.Folders[key] = value
		}
	}
	return prefs
}

func localSourceKey(path string) string {
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	return "local:" + path
}

func (prefs preferences) latestProgress(sourceKey string) (MediaProgress, bool) {
	var latest MediaProgress
	prefix := sourceKey + "\x00"
	for key, progress := range prefs.Progress {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if latest.Key == "" || progress.Updated.After(latest.Updated) {
			latest = progress
		}
	}
	return latest, latest.Key != ""
}

func (prefs *preferences) migrateCatalog(catalog *source.Collection) {
	prefix := catalog.Key() + "\x00"
	byURI := make(map[string]string)
	for _, items := range catalog.Entries {
		for _, item := range items {
			if item.URI == "" {
				continue
			}
			if _, exists := byURI[item.URI]; exists {
				byURI[item.URI] = ""
			} else {
				byURI[item.URI] = item.ID
			}
		}
	}
	for oldKey, progress := range prefs.Progress {
		if !strings.HasPrefix(oldKey, prefix+"series-") {
			continue
		}
		id := byURI[progress.URI]
		if id == "" {
			continue
		}
		key := prefix + id
		if prefs.Favorites[oldKey] {
			prefs.Favorites[key] = true
			delete(prefs.Favorites, oldKey)
		}
		for index, entry := range prefs.History {
			if entry == oldKey {
				prefs.History[index] = key
			}
		}
		oldDir := prefix + path.Dir(progress.ItemID)
		newDir := prefix + path.Dir(id)
		if prior, exists := prefs.Folders[oldDir]; exists && prior.Last == progress.ItemID {
			if _, saved := prefs.Folders[newDir]; !saved {
				prior.Last = id
				prefs.Folders[newDir] = prior
			}
		}
		if current, exists := prefs.Progress[key]; !exists || current.Updated.Before(progress.Updated) {
			progress.Key, progress.ItemID = key, id
			prefs.Progress[key] = progress
			if seconds := prefs.Resume[oldKey]; seconds > 0 {
				prefs.Resume[key] = seconds
			}
		}
		delete(prefs.Resume, oldKey)
		delete(prefs.Progress, oldKey)
	}
}

func (prefs preferences) save(file string) error {
	if file == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	if len(prefs.Progress) > 0 {
		latest := make(map[string]MediaProgress)
		for _, progress := range prefs.Progress {
			if old, exists := latest[progress.SourceKey]; !exists || progress.Updated.After(old.Updated) {
				latest[progress.SourceKey] = progress
			}
		}
		prefs.Progress = make(map[string]MediaProgress, len(latest))
		for _, progress := range latest {
			prefs.Progress[progress.Key] = progress
		}
	}
	data, err := json.Marshal(prefs)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(file), "acay-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), file)
}

type group []source.Item
type cursor struct{ Row, Column int }

func (pos cursor) item(groups []group) source.Item {
	if pos.Row < 0 || pos.Row >= len(groups) || pos.Column < 0 || pos.Column >= len(groups[pos.Row]) {
		return source.Item{}
	}
	return groups[pos.Row][pos.Column]
}

func (pos cursor) step(groups []group, vertical, horizontal int) cursor {
	if len(groups) == 0 {
		return cursor{}
	}
	if vertical != 0 {
		next := pos.Row + vertical
		if next >= 0 && next < len(groups) {
			return cursor{Row: next}
		}
		return pos
	}
	pos.Column = max(0, min(len(groups[pos.Row])-1, pos.Column+horizontal))
	return pos
}

func (pos cursor) neighbor(groups []group, direction int) cursor {
	if len(groups) == 0 || direction == 0 {
		return pos
	}
	if direction > 0 {
		if pos.Row >= 0 && pos.Row < len(groups) && pos.Column+1 < len(groups[pos.Row]) {
			return cursor{Row: pos.Row, Column: pos.Column + 1}
		}
		if pos.Row+1 < len(groups) && len(groups[pos.Row+1]) > 0 {
			return cursor{Row: pos.Row + 1}
		}
		return pos
	}
	if pos.Row >= 0 && pos.Row < len(groups) && pos.Column > 0 {
		return cursor{Row: pos.Row, Column: pos.Column - 1}
	}
	if pos.Row > 0 && len(groups[pos.Row-1]) > 0 {
		return cursor{Row: pos.Row - 1, Column: len(groups[pos.Row-1]) - 1}
	}
	return pos
}

// naturalCompare compares two strings in case-insensitive natural order
// (e.g. "img2.jpg" < "img10.jpg") with zero heap allocations.
func naturalCompare(a, b string) int {
	ia, ib := 0, 0
	na, nb := len(a), len(b)
	for ia < na && ib < nb {
		ca, cb := a[ia], b[ib]
		// Numeric segment comparison.
		if isASCIIDigit(ca) && isASCIIDigit(cb) {
			sa, sb := ia, ib
			for ia < na && isASCIIDigit(a[ia]) {
				ia++
			}
			for ib < nb && isASCIIDigit(b[ib]) {
				ib++
			}
			// Strip leading zeros for numeric magnitude compare.
			za, zb := sa, sb
			for za < ia && a[za] == '0' {
				za++
			}
			for zb < ib && b[zb] == '0' {
				zb++
			}
			lenA, lenB := ia-za, ib-zb
			if lenA != lenB {
				return cmp.Compare(lenA, lenB)
			}
			for k := 0; k < lenA; k++ {
				if a[za+k] != b[zb+k] {
					return cmp.Compare(a[za+k], b[zb+k])
				}
			}
			// Equal numeric value: shorter leading-zero count first.
			if (ia - sa) != (ib - sb) {
				return cmp.Compare(ia-sa, ib-sb)
			}
			continue
		}
		// Fast ASCII path.
		if ca < utf8.RuneSelf && cb < utf8.RuneSelf {
			la, lb := toLowerASCII(ca), toLowerASCII(cb)
			if la != lb {
				return cmp.Compare(la, lb)
			}
			ia++
			ib++
			continue
		}
		// Full UTF-8 rune path.
		ra, wa := utf8.DecodeRuneInString(a[ia:])
		rb, wb := utf8.DecodeRuneInString(b[ib:])
		la, lb := unicode.ToLower(ra), unicode.ToLower(rb)
		if la != lb {
			return cmp.Compare(la, lb)
		}
		ia += wa
		ib += wb
	}
	return cmp.Compare(na-ia, nb-ib)
}

func isASCIIDigit(c byte) bool { return c >= '0' && c <= '9' }
func toLowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

type sortEntry struct {
	item  source.Item
	ext   string
	taken int64
	hash  uint64
}

func arrange(items []source.Item, pref rule, seed maphash.Seed) ([]group, cursor) {
	if len(items) == 0 {
		return nil, cursor{}
	}
	var members map[string]group
	entries := make([]sortEntry, 0, len(items))
	for _, it := range items {
		if it.Group != "" {
			if members == nil {
				members = make(map[string]group)
			}
			members[it.Group] = append(members[it.Group], it)
			if len(members[it.Group]) > 1 {
				continue
			}
		}
		e := sortEntry{item: it}
		switch pref.Order {
		case 1:
			e.ext = strings.ToLower(path.Ext(it.Name))
		case 3:
			if !it.Taken.IsZero() {
				e.taken = it.Taken.UnixNano()
			} else {
				e.taken = it.Modified.UnixNano()
			}
		case 5:
			e.hash = maphash.String(seed, it.ID)
		}
		entries = append(entries, e)
	}
	// Preserve native creator feed order for explicit plugin media groups unless user picks a sort mode.
	if members == nil || pref.Order != 0 || pref.Descending {
		slices.SortStableFunc(entries, func(left, right sortEntry) int {
			var diff int
			switch pref.Order {
			case 1:
				diff = cmp.Compare(left.ext, right.ext)
			case 2:
				diff = left.item.Modified.Compare(right.item.Modified)
			case 3:
				diff = cmp.Compare(left.taken, right.taken)
			case 4:
				diff = cmp.Compare(left.item.Size, right.item.Size)
			case 5:
				diff = cmp.Compare(left.hash, right.hash)
			}
			if diff == 0 {
				diff = naturalCompare(left.item.Name, right.item.Name)
			}
			if diff == 0 {
				diff = cmp.Compare(left.item.ID, right.item.ID)
			}
			if pref.Descending {
				return -diff
			}
			return diff
		})
	}
	groups := make([]group, 0, len(entries))
	backing := make([]source.Item, 0, len(items))
	for _, entry := range entries {
		if entry.item.Group != "" {
			backing = append(backing, members[entry.item.Group]...)
		} else {
			backing = append(backing, entry.item)
		}
	}
	var pos cursor
	for i := 0; i < len(backing); {
		start := i
		i++
		if backing[start].Group != "" {
			gid := backing[start].Group
			for i < len(backing) && backing[i].Group == gid {
				i++
			}
		} else if !pref.Separate && backing[start].Kind == source.Image {
			for i < len(backing) && backing[i].Group == "" && backing[i].Kind == source.Image {
				i++
			}
		}
		grp := group(backing[start:i:i])
		row := len(groups)
		groups = append(groups, grp)
		if pref.Last != "" {
			for col := range grp {
				if grp[col].ID == pref.Last {
					pos = cursor{row, col}
					break
				}
			}
		}
	}
	return groups, pos
}
