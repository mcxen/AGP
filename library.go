package main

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

	"github.com/mcxen/AGP/source"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

var orders = []string{"文件名", "文件类型", "修改时间", "拍摄时间", "文件大小", "随机"}

type rule struct {
	Order                           int
	Descending, Separate, Recursive bool
	Last                            string
}

type preferences struct {
	Folders   map[string]rule
	Favorites map[string]bool
	History   []string
	Local     []string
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

func arrange(items []source.Item, pref rule, seed maphash.Seed) ([]group, cursor) {
	ordered := slices.Clone(items)
	natural := collate.New(language.Chinese, collate.Numeric, collate.IgnoreCase)
	taken := func(item source.Item) time.Time {
		if !item.Taken.IsZero() {
			return item.Taken
		}
		return item.Modified
	}
	slices.SortStableFunc(ordered, func(left, right source.Item) int {
		var diff int
		switch pref.Order {
		case 1:
			diff = cmp.Compare(strings.ToLower(path.Ext(left.Name)), strings.ToLower(path.Ext(right.Name)))
		case 2:
			diff = left.Modified.Compare(right.Modified)
		case 3:
			diff = taken(left).Compare(taken(right))
		case 4:
			diff = cmp.Compare(left.Size, right.Size)
		case 5:
			diff = cmp.Compare(maphash.String(seed, left.ID), maphash.String(seed, right.ID))
		}
		if diff == 0 {
			diff = natural.CompareString(left.Name, right.Name)
		}
		if diff == 0 {
			diff = cmp.Compare(left.ID, right.ID)
		}
		if pref.Descending {
			return -diff
		}
		return diff
	})
	var groups []group
	var pos cursor
	for _, item := range ordered {
		last := len(groups) - 1
		if last < 0 || pref.Separate || item.Kind != source.Image || groups[last][0].Kind != source.Image {
			groups = append(groups, group{item})
		} else {
			groups[last] = append(groups[last], item)
		}
		if item.ID == pref.Last {
			pos = cursor{len(groups) - 1, len(groups[len(groups)-1]) - 1}
		}
	}
	return groups, pos
}
