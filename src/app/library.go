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

type preferences struct {
	Folders         map[string]rule
	Favorites       map[string]bool
	History         []string
	Local           []string
	Resume          map[string]float64
	Volume          float64
	Rate            float64
	Loop            *bool
	AutoHide        *bool
	Enhance         int
	FitCover        bool
	GridMode        bool
	HideLibrary     bool
	HideQueue       bool
	HomeInitialized bool                         `json:"home_initialized,omitempty"`
	HomePins        []HomePin                    `json:"home_pins,omitempty"`
	PluginParams    map[string]map[string]string `json:"plugin_params,omitempty"`
	MarketSources   []plugin.MarketSource        `json:"market_sources,omitempty"`
	ActiveMarket    string                       `json:"active_market,omitempty"`
	MCP             mcpSettings                  `json:"mcp,omitempty"`
}

func boolPtr(v bool) *bool { return &v }

func (prefs preferences) loopEnabled() bool {
	if prefs.Loop == nil {
		return true
	}
	return *prefs.Loop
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

func (prefs preferences) save(file string) error {
	if file == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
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
	hasExplicitGroup := false
	for _, it := range items {
		if it.Group != "" {
			hasExplicitGroup = true
			break
		}
	}

	entries := make([]sortEntry, len(items))
	for i, it := range items {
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
		entries[i] = e
	}
	// Preserve native creator feed order for explicit plugin media groups unless user picks a sort mode.
	if !(hasExplicitGroup && pref.Order == 0 && !pref.Descending) {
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
	backing := make([]source.Item, len(entries))
	for i, entry := range entries {
		backing[i] = entry.item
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
