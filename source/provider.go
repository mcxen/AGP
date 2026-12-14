package source

import (
	"context"
	"slices"
	"strings"
	"sync"
)

type Provider struct {
	Name   string
	Prompt string
	Open   func(context.Context, string) (Source, error)
}

var registry struct {
	sync.Mutex
	providers []Provider
}

func Register(provider Provider) {
	registry.Lock()
	defer registry.Unlock()
	if strings.TrimSpace(provider.Name) == "" || provider.Open == nil {
		panic("source: missing provider name or Open")
	}
	for _, existing := range registry.providers {
		if existing.Name == provider.Name {
			panic("source: duplicate provider " + provider.Name)
		}
	}
	registry.providers = append(registry.providers, provider)
}

func Providers() []Provider {
	registry.Lock()
	defer registry.Unlock()
	return slices.Clone(registry.providers)
}

func init() {
	Register(Provider{Name: "短剧目录 v1", Prompt: "HTTPS 剧集目录地址", Open: func(ctx context.Context, input string) (Source, error) {
		return Subscribe(ctx, input)
	}})
}
