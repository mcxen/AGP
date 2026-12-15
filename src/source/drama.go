package source

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type Episode struct {
	ID    json.RawMessage `json:"id,omitempty"`
	Title string          `json:"title"`
	URL   string          `json:"url"`
}
type Series struct {
	ID       json.RawMessage `json:"id,omitempty"`
	Title    string          `json:"title"`
	Episodes []Episode       `json:"episodes"`
}
type Catalog struct {
	Version int      `json:"version"`
	Name    string   `json:"name"`
	Series  []Series `json:"series"`
}

func ReadLimit(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if int64(len(data)) > limit {
		return nil, errors.New("文件超过大小限制")
	}
	return data, err
}

func webAddress(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	return scheme == "https" || scheme == "http"
}

func Subscribe(ctx context.Context, address string) (*Collection, error) {
	if !webAddress(address) {
		return nil, errors.New("请输入有效的 HTTP(S) 目录地址")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(request *http.Request, via []*http.Request) error {
		if len(via) > 10 || !webAddress(request.URL.String()) {
			return errors.New("目录重定向无效")
		}
		return nil
	}}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, errors.New(response.Status)
	}
	return Import(response.Body, address)
}

func catalogIdentity(id json.RawMessage, fallback string) string {
	if len(id) != 0 && string(id) != "null" && string(id) != `""` {
		return "id:" + string(id)
	}
	return "value:" + strings.TrimSpace(fallback)
}

func catalogKey(identity string, occurrences map[string]int) string {
	occurrences[identity]++
	if occurrences[identity] > 1 {
		identity = fmt.Sprintf("%s\x00%d", identity, occurrences[identity])
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
}

func Import(reader io.Reader, key string) (*Collection, error) {
	data, err := ReadLimit(reader, 16<<20)
	if err != nil {
		return nil, err
	}
	var catalog Catalog
	if err = json.Unmarshal(data, &catalog); err != nil {
		return nil, err
	}
	if catalog.Version != 1 || strings.TrimSpace(catalog.Name) == "" || len(catalog.Series) == 0 {
		return nil, errors.New("需要 v1 短剧目录和剧集列表")
	}
	store := &Collection{ID: fmt.Sprintf("drama:%x", sha256.Sum256([]byte(key))), Name: catalog.Name, Entries: map[string][]Item{}}
	counts := make(map[string]int)
	for _, series := range catalog.Series {
		counts[catalogIdentity(series.ID, series.Title)]++
	}
	directories := make(map[string]int)
	for _, series := range catalog.Series {
		if len(series.Episodes) == 0 || series.Title == "" {
			return nil, errors.New("剧集不能为空")
		}
		identity := catalogIdentity(series.ID, series.Title)
		if counts[identity] > 1 {
			episodes := make([]string, 0, len(series.Episodes))
			for _, episode := range series.Episodes {
				episodes = append(episodes, catalogIdentity(episode.ID, episode.URL))
			}
			slices.Sort(episodes)
			identity += "\x00" + strings.Join(episodes, "\x00")
		}
		dir := "show-" + catalogKey(identity, directories)
		store.Entries["."] = append(store.Entries["."], Item{ID: dir, Name: series.Title, Kind: Folder})
		seen := make(map[string]int)
		for number, episode := range series.Episodes {
			if !webAddress(episode.URL) {
				return nil, fmt.Errorf("第 %d 集需要 HTTPS 播放地址", number+1)
			}
			id := dir + "/" + catalogKey(catalogIdentity(episode.ID, episode.URL), seen)
			store.Entries[dir] = append(store.Entries[dir], Item{ID: id, Kind: Video, Name: fmt.Sprintf("%02d  %s", number+1, episode.Title), URI: episode.URL})
		}
	}
	return store, nil
}
